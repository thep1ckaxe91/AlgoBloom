package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
)

const (
	defaultDedupDoneTTL     = 24 * time.Hour
	defaultDedupInflightTTL = 60 * time.Second
	defaultRenewInterval    = 20 * time.Second
	defaultReadBlock        = 1 * time.Second
	defaultReclaimInterval  = 5 * time.Second
	defaultReclaimMinIdle   = 60 * time.Second
	minLeaseRenewInterval   = 10 * time.Millisecond
	minRenewRPCTimeout      = 100 * time.Millisecond
)

var (
	renewInflightScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)
	releaseInflightScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)
)

// JobIdentifiable provides the correlation job_id (logs) and the key used for Redis-level dedup.
type JobIdentifiable interface {
	GetJobID() string
	// DedupKey is the idempotency key; it differs from GetJobID when one job_id is legitimately
	// executed more than once (verify re-runs after a revision carry attempt > 0).
	DedupKey() string
}

// LoopConfig controls consumer-loop polling, deduplication TTLs, lease heartbeat, and PEL reclaim cadence.
type LoopConfig struct {
	DoneTTL         time.Duration
	InflightTTL     time.Duration
	RenewInterval   time.Duration
	ReadBlock       time.Duration
	ReclaimInterval time.Duration
	ReclaimMinIdle  time.Duration
}

// DefaultLoopConfig returns production timings for Redis Stream consumption and job_id dedup leases.
func DefaultLoopConfig() LoopConfig {
	return LoopConfig{
		DoneTTL:         defaultDedupDoneTTL,
		InflightTTL:     defaultDedupInflightTTL,
		RenewInterval:   defaultRenewInterval,
		ReadBlock:       defaultReadBlock,
		ReclaimInterval: defaultReclaimInterval,
		ReclaimMinIdle:  defaultReclaimMinIdle,
	}
}

func normalizeLoopConfig(cfg LoopConfig) LoopConfig {
	if cfg.DoneTTL <= 0 {
		cfg.DoneTTL = defaultDedupDoneTTL
	}
	if cfg.InflightTTL <= 0 {
		cfg.InflightTTL = defaultDedupInflightTTL
	}
	if cfg.RenewInterval <= 0 || cfg.RenewInterval >= cfg.InflightTTL {
		cfg.RenewInterval = cfg.InflightTTL / 3
		if cfg.RenewInterval < minLeaseRenewInterval {
			cfg.RenewInterval = minLeaseRenewInterval
		}
	}
	if cfg.ReadBlock <= 0 {
		cfg.ReadBlock = defaultReadBlock
	}
	if cfg.ReclaimInterval <= 0 {
		cfg.ReclaimInterval = defaultReclaimInterval
	}
	if cfg.ReclaimMinIdle <= 0 {
		cfg.ReclaimMinIdle = defaultReclaimMinIdle
	}
	return cfg
}

// StreamWorker consumes job messages from a Redis Stream consumer group,
// invokes a typed processor, publishes the result to the output stream, and XACKs only after publish succeeds.
type StreamWorker struct {
	client *goredis.Client
}

// NewStreamWorker wraps a go-redis client for Redis Streams consumption & publishing.
func NewStreamWorker(client *goredis.Client) *StreamWorker {
	return &StreamWorker{client: client}
}

// EnsureConsumerGroup creates the consumer group (and stream via MKSTREAM) idempotently.
func (w *StreamWorker) EnsureConsumerGroup(ctx context.Context, stream, group string) error {
	err := w.client.XGroupCreateMkStream(ctx, stream, group, "0").Err()
	if err != nil && !isBusyGroupErr(err) {
		return fmt.Errorf("create consumer group %s on %s: %w", group, stream, err)
	}
	return nil
}

// RunLoop drains any pending PEL entries for this consumer, then blocks on XREADGROUP until ctx is cancelled.
// Publish to resultStream ALWAYS precedes XACK on jobStream to guarantee at-least-once result delivery.
func RunLoop[Req JobIdentifiable, Res any](
	ctx context.Context,
	client *goredis.Client,
	jobStream string,
	group string,
	consumer string,
	resultStream string,
	process func(context.Context, Req) Res,
) error {
	return RunLoopWithConfig(ctx, client, jobStream, group, consumer, resultStream, DefaultLoopConfig(), process)
}

// RunLoopWithConfig runs the stream consumer loop with caller-supplied lease, polling, and XAUTOCLAIM settings.
func RunLoopWithConfig[Req JobIdentifiable, Res any](
	ctx context.Context,
	client *goredis.Client,
	jobStream string,
	group string,
	consumer string,
	resultStream string,
	cfg LoopConfig,
	process func(context.Context, Req) Res,
) error {
	if client == nil {
		return fmt.Errorf("redis client is nil")
	}
	if strings.TrimSpace(consumer) == "" {
		consumer = "worker-1"
	}
	cfg = normalizeLoopConfig(cfg)

	if err := (&StreamWorker{client: client}).EnsureConsumerGroup(ctx, jobStream, group); err != nil {
		return err
	}

	runner := &loopRunner[Req, Res]{
		client:       client,
		jobStream:    jobStream,
		group:        group,
		consumer:     consumer,
		resultStream: resultStream,
		cfg:          cfg,
		process:      process,
	}
	return runner.run(ctx)
}

type claimDecision uint8

const (
	claimRun claimDecision = iota
	claimAlreadyDone
	claimInflightOther
)

type jobClaim struct {
	decision    claimDecision
	jobID       string
	doneKey     string
	inflightKey string
	leaseToken  string
	leased      bool
}

type loopRunner[Req JobIdentifiable, Res any] struct {
	client       *goredis.Client
	jobStream    string
	group        string
	consumer     string
	resultStream string
	cfg          LoopConfig
	process      func(context.Context, Req) Res
	execSeq      uint64
}

func (r *loopRunner[Req, Res]) run(ctx context.Context) error {
	// Drain own PEL and reclaim idle entries from dead consumers before blocking on new arrivals.
	r.drainPEL(ctx)
	r.reclaimIdlePEL(ctx)
	lastSweep := time.Now()

	readBlock := r.cfg.ReadBlock
	if readBlock > r.cfg.ReclaimInterval {
		readBlock = r.cfg.ReclaimInterval
	}

	for {
		if ctx.Err() != nil {
			return nil
		}

		streams, err := r.client.XReadGroup(ctx, &goredis.XReadGroupArgs{
			Group:    r.group,
			Consumer: r.consumer,
			Streams:  []string{r.jobStream, ">"},
			Count:    1, // One job at a time per worker so cptbox CPU timings stay deterministic.
			Block:    readBlock,
		}).Result()
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return nil
			}
			if !errors.Is(err, goredis.Nil) {
				log.Printf("[broker] xreadgroup %s error: %v", r.jobStream, err)
				sleepWithContext(ctx, 500*time.Millisecond)
			}
		} else {
			r.processBatches(ctx, streams)
		}

		if time.Since(lastSweep) >= r.cfg.ReclaimInterval {
			r.drainPEL(ctx)
			r.reclaimIdlePEL(ctx)
			lastSweep = time.Now()
		}
	}
}

func (r *loopRunner[Req, Res]) drainPEL(ctx context.Context) {
	cursor := "0-0"
	for {
		if ctx.Err() != nil {
			return
		}
		streams, err := r.client.XReadGroup(ctx, &goredis.XReadGroupArgs{
			Group:    r.group,
			Consumer: r.consumer,
			Streams:  []string{r.jobStream, cursor},
			Count:    1,
			Block:    -1,
		}).Result()
		if err != nil {
			if !errors.Is(err, goredis.Nil) && ctx.Err() == nil {
				log.Printf("[broker] drain PEL %s error: %v", r.jobStream, err)
			}
			return
		}
		if len(streams) == 0 || len(streams[0].Messages) == 0 {
			return
		}
		msgs := streams[0].Messages
		lastID := msgs[len(msgs)-1].ID
		r.processBatches(ctx, streams)
		if lastID == "" || lastID == cursor {
			return
		}
		cursor = lastID
	}
}

func (r *loopRunner[Req, Res]) reclaimIdlePEL(ctx context.Context) {
	start := "0-0"
	for {
		if ctx.Err() != nil {
			return
		}
		msgs, nextStart, err := r.client.XAutoClaim(ctx, &goredis.XAutoClaimArgs{
			Stream:   r.jobStream,
			Group:    r.group,
			Consumer: r.consumer,
			MinIdle:  r.cfg.ReclaimMinIdle,
			Start:    start,
			Count:    1,
		}).Result()
		if err != nil {
			if !errors.Is(err, goredis.Nil) && ctx.Err() == nil {
				log.Printf("[broker] xautoclaim %s error: %v", r.jobStream, err)
			}
			return
		}
		for _, entry := range msgs {
			if ctx.Err() != nil {
				return
			}
			r.handleEntry(ctx, entry)
		}
		if nextStart == "" || nextStart == "0-0" || nextStart == start {
			return
		}
		start = nextStart
	}
}

func (r *loopRunner[Req, Res]) processBatches(ctx context.Context, batches []goredis.XStream) {
	for _, batch := range batches {
		for _, entry := range batch.Messages {
			if ctx.Err() != nil {
				return
			}
			r.handleEntry(ctx, entry)
		}
	}
}

func (r *loopRunner[Req, Res]) handleEntry(ctx context.Context, entry goredis.XMessage) bool {
	raw, ok := entry.Values[contracts.PayloadField].(string)
	if !ok {
		log.Printf("[broker] stream %s entry %s missing string payload; ACKing poison entry", r.jobStream, entry.ID)
		_ = r.client.XAck(ctx, r.jobStream, r.group, entry.ID).Err()
		return true
	}

	var req Req
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		log.Printf("[broker] stream %s entry %s invalid JSON (%v); ACKing poison entry", r.jobStream, entry.ID, err)
		_ = r.client.XAck(ctx, r.jobStream, r.group, entry.ID).Err()
		return true
	}

	r.execSeq++
	leaseToken := fmt.Sprintf("%s:%s:%d", r.consumer, entry.ID, r.execSeq)
	jobID := strings.TrimSpace(req.GetJobID())
	claim := claimJobExecution(ctx, r.client, r.jobStream, strings.TrimSpace(req.DedupKey()), leaseToken, r.cfg.InflightTTL)

	switch claim.decision {
	case claimAlreadyDone:
		if ackErr := r.client.XAck(ctx, r.jobStream, r.group, entry.ID).Err(); ackErr != nil {
			log.Printf("[broker] xack completed duplicate %s entry %s failed: %v", r.jobStream, entry.ID, ackErr)
			return false
		}
		return true

	case claimInflightOther:
		log.Printf("[broker] deferring duplicate %s entry %s job_id=%s in PEL (another worker holds inflight lease)", r.jobStream, entry.ID, jobID)
		return false

	case claimRun:
		stopHeartbeat := func() {}
		if claim.leased && claim.inflightKey != "" {
			stopHeartbeat = startLeaseHeartbeat(r.client, claim.inflightKey, claim.leaseToken, r.cfg.InflightTTL, r.cfg.RenewInterval)
		}
		defer stopHeartbeat()

		res := r.process(ctx, req)
		encoded, err := json.Marshal(res)
		if err != nil {
			log.Printf("[broker] marshal result for %s entry %s failed: %v", r.jobStream, entry.ID, err)
			stopHeartbeat()
			if claim.leased {
				releaseInflightLease(r.client, claim.inflightKey, claim.leaseToken)
			}
			return false
		}

		pubCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pubErr := r.client.XAdd(pubCtx, &goredis.XAddArgs{
			Stream: r.resultStream,
			Values: map[string]any{contracts.PayloadField: string(encoded)},
		}).Err()
		if pubErr != nil {
			cancel()
			stopHeartbeat()
			if claim.leased {
				releaseInflightLease(r.client, claim.inflightKey, claim.leaseToken)
			}
			log.Printf("[broker] xadd %s failed for entry %s (leaving in PEL): %v", r.resultStream, entry.ID, pubErr)
			sleepWithContext(ctx, 250*time.Millisecond)
			return false
		}

		if claim.jobID != "" {
			if err := r.client.Set(pubCtx, claim.doneKey, "1", r.cfg.DoneTTL).Err(); err != nil {
				log.Printf("[broker] set dedup done key %s failed: %v", claim.doneKey, err)
			}
		}
		stopHeartbeat()
		if claim.leased {
			releaseInflightLease(r.client, claim.inflightKey, claim.leaseToken)
		}

		ackErr := r.client.XAck(pubCtx, r.jobStream, r.group, entry.ID).Err()
		cancel()
		if ackErr != nil {
			log.Printf("[broker] xack %s entry %s failed: %v", r.jobStream, entry.ID, ackErr)
			return false
		}
		return true

	default:
		return false
	}
}

func dedupDoneKey(stream, jobID string) string {
	return fmt.Sprintf("algobloom:worker:done:%s:%s", stream, jobID)
}

func dedupInflightKey(stream, jobID string) string {
	return fmt.Sprintf("algobloom:worker:inflight:%s:%s", stream, jobID)
}

// claimJobExecution enforces deduplication on the message's DedupKey (passed as jobID) using a done
// marker and an exclusive per-attempt inflight lease token. A held inflight lease is never stolen until renewed TTL expires or the owner releases it.
func claimJobExecution(
	ctx context.Context,
	client *goredis.Client,
	jobStream string,
	jobID string,
	leaseToken string,
	inflightTTL time.Duration,
) jobClaim {
	if jobID == "" {
		return jobClaim{decision: claimRun}
	}

	doneKey := dedupDoneKey(jobStream, jobID)
	inflightKey := dedupInflightKey(jobStream, jobID)

	if isDone, err := checkDoneKey(ctx, client, doneKey); err != nil {
		log.Printf("[broker] dedup done-check %s failed (continuing to inflight lock): %v", doneKey, err)
	} else if isDone {
		log.Printf("[broker] skipping duplicate job_id=%s on %s (already completed)", jobID, jobStream)
		return jobClaim{decision: claimAlreadyDone, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
	}

	acquired, err := client.SetNX(ctx, inflightKey, leaseToken, inflightTTL).Result()
	if err != nil {
		log.Printf("[broker] dedup inflight-setnx %s failed (proceeding fail-open): %v", inflightKey, err)
		return jobClaim{decision: claimRun, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
	}
	if acquired {
		return jobClaim{
			decision:    claimRun,
			jobID:       jobID,
			doneKey:     doneKey,
			inflightKey: inflightKey,
			leaseToken:  leaseToken,
			leased:      true,
		}
	}

	return resolveInflightContention(ctx, client, jobStream, jobID, doneKey, inflightKey, leaseToken, inflightTTL)
}

func resolveInflightContention(
	ctx context.Context,
	client *goredis.Client,
	jobStream string,
	jobID string,
	doneKey string,
	inflightKey string,
	leaseToken string,
	inflightTTL time.Duration,
) jobClaim {
	if isDone, err := checkDoneKey(ctx, client, doneKey); err == nil && isDone {
		return jobClaim{decision: claimAlreadyDone, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
	}

	owner, err := client.Get(ctx, inflightKey).Result()
	if err == nil && owner != "" {
		return jobClaim{decision: claimInflightOther, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
	}

	if errors.Is(err, goredis.Nil) {
		if isDone, derr := checkDoneKey(ctx, client, doneKey); derr == nil && isDone {
			return jobClaim{decision: claimAlreadyDone, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
		}
		acquired, serr := client.SetNX(ctx, inflightKey, leaseToken, inflightTTL).Result()
		if serr == nil && acquired {
			return jobClaim{
				decision:    claimRun,
				jobID:       jobID,
				doneKey:     doneKey,
				inflightKey: inflightKey,
				leaseToken:  leaseToken,
				leased:      true,
			}
		}
		if isDone, derr := checkDoneKey(ctx, client, doneKey); derr == nil && isDone {
			return jobClaim{decision: claimAlreadyDone, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
		}
		return jobClaim{decision: claimInflightOther, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
	}

	log.Printf("[broker] dedup inflight-get %s on %s failed (proceeding fail-open): %v", inflightKey, jobStream, err)
	return jobClaim{decision: claimRun, jobID: jobID, doneKey: doneKey, inflightKey: inflightKey}
}

func checkDoneKey(ctx context.Context, client *goredis.Client, doneKey string) (bool, error) {
	exists, err := client.Exists(ctx, doneKey).Result()
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

func startLeaseHeartbeat(
	client *goredis.Client,
	inflightKey string,
	leaseToken string,
	inflightTTL time.Duration,
	renewInterval time.Duration,
) func() {
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	var stopOnce sync.Once

	renewTimeout := 2 * time.Second
	if inflightTTL < renewTimeout {
		renewTimeout = inflightTTL
	}
	if renewTimeout < minRenewRPCTimeout {
		renewTimeout = minRenewRPCTimeout
	}

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(renewInterval)
		defer ticker.Stop()

		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				tickCtx, cancel := context.WithTimeout(context.Background(), renewTimeout)
				res, err := renewInflightScript.Run(tickCtx, client, []string{inflightKey}, leaseToken, inflightTTL.Milliseconds()).Int64()
				cancel()
				if err != nil {
					select {
					case <-stopCh:
						return
					default:
						log.Printf("[broker] renew inflight lease %s failed: %v", inflightKey, err)
						continue
					}
				}
				if res == 0 {
					log.Printf("[broker] inflight lease %s lost ownership; stopping heartbeat", inflightKey)
					return
				}
			}
		}
	}()

	return func() {
		stopOnce.Do(func() {
			close(stopCh)
			<-doneCh
		})
	}
}

func releaseInflightLease(client *goredis.Client, inflightKey, leaseToken string) {
	if inflightKey == "" || leaseToken == "" {
		return
	}
	relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := releaseInflightScript.Run(relCtx, client, []string{inflightKey}, leaseToken).Err(); err != nil && !errors.Is(err, goredis.Nil) {
		log.Printf("[broker] release inflight lease %s failed: %v", inflightKey, err)
	}
}

func isBusyGroupErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "BUSYGROUP")
}

func sleepWithContext(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
