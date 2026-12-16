package broker_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/broker"
	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
)

func testLoopConfig() broker.LoopConfig {
	return broker.LoopConfig{
		DoneTTL:         24 * time.Hour,
		InflightTTL:     2 * time.Second,
		RenewInterval:   200 * time.Millisecond,
		ReadBlock:       25 * time.Millisecond,
		ReclaimInterval: 25 * time.Millisecond,
		ReclaimMinIdle:  500 * time.Millisecond,
	}
}

func makeJudgeJobPayload(t *testing.T, jobID, subID string) string {
	t.Helper()
	b, err := json.Marshal(contracts.JudgeJobMessage{
		JobID:        jobID,
		SubmissionID: subID,
		ProblemID:    "33333333-3333-4333-8333-333333333301",
		Language:     "cpp20",
		SourceCode:   "int main(){}",
	})
	if err != nil {
		t.Fatalf("marshal JudgeJobMessage: %v", err)
	}
	return string(b)
}

func TestRunLoop_ConsumesPublishesAndAcks(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobPayload := makeJudgeJobPayload(t, "55555555-5555-4555-8555-555555555502", "44444444-4444-4444-8444-444444444401")

	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: jobPayload},
	}).Err(); err != nil {
		t.Fatalf("xadd judge_jobs: %v", err)
	}
	// Also inject a malformed poison entry to verify it gets ACKed instead of blocking the queue.
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: "{bad json"},
	}).Err(); err != nil {
		t.Fatalf("xadd poison: %v", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoop(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"test-judge-1",
			contracts.StreamJudgeResults,
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-03T01:10:00Z",
				}
			},
		)
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	var entries []goredis.XMessage
	for time.Now().Before(deadline) {
		var err error
		entries, err = client.XRange(ctx, contracts.StreamJudgeResults, "-", "+").Result()
		if err == nil && len(entries) == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	if len(entries) != 1 {
		t.Fatalf("expected 1 judge_results entry, got %d", len(entries))
	}
	var got contracts.JudgeResultMessage
	if err := json.Unmarshal([]byte(entries[0].Values[contracts.PayloadField].(string)), &got); err != nil {
		t.Fatalf("unmarshal judge_results: %v", err)
	}
	if got.Status != "AC" || got.Score != 100 || got.JobID != "55555555-5555-4555-8555-555555555502" {
		t.Fatalf("unexpected judge_results payload: %+v", got)
	}

	pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries in PEL after XACK, got pending=%+v err=%v", pending, err)
	}
}

func TestRunLoop_DeduplicatesCompletedJobID(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555510"
	jobPayload := makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444410")

	for i := 0; i < 2; i++ {
		if err := client.XAdd(ctx, &goredis.XAddArgs{
			Stream: contracts.StreamJudgeJobs,
			Values: map[string]any{contracts.PayloadField: jobPayload},
		}).Err(); err != nil {
			t.Fatalf("xadd #%d: %v", i+1, err)
		}
	}

	var calls atomic.Int32
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"dedup-worker-1",
			contracts.StreamJudgeResults,
			testLoopConfig(),
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				calls.Add(1)
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-15T12:00:00Z",
				}
			},
		)
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		resCount, rErr := client.XLen(ctx, contracts.StreamJudgeResults).Result()
		if pErr == nil && rErr == nil && resCount == 1 && pending.Count == 0 && calls.Load() == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done

	if calls.Load() != 1 {
		t.Fatalf("expected process callback once for duplicate job_id, got %d", calls.Load())
	}
	resCount, err := client.XLen(ctx, contracts.StreamJudgeResults).Result()
	if err != nil || resCount != 1 {
		t.Fatalf("expected 1 judge_results entry, got %d (err=%v)", resCount, err)
	}
	pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries in PEL, got %+v err=%v", pending, err)
	}
}

func TestRunLoop_DefersDuplicateWhileInflightThenAcksWhenDone(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555512"
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID
	doneKey := "algobloom:worker:done:" + contracts.StreamJudgeJobs + ":" + jobID

	if err := client.Set(ctx, inflightKey, "other-worker:entry-1:1", 5*time.Minute).Err(); err != nil {
		t.Fatalf("seed inflight key: %v", err)
	}
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444412")},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	var calls atomic.Int32
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"dedup-worker-2",
			contracts.StreamJudgeResults,
			testLoopConfig(),
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				calls.Add(1)
				return contracts.JudgeResultMessage{JobID: msg.JobID}
			},
		)
	}()

	// Wait until worker delivers E2 into PEL; it must NOT ACK early while inflightKey is active.
	deadline := time.Now().Add(1500 * time.Millisecond)
	delivered := false
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		if pErr == nil && pending.Count == 1 {
			delivered = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !delivered {
		cancel()
		<-done
		t.Fatalf("expected duplicate entry E2 to be delivered and stay pending in PEL")
	}

	// Allow multiple sweep ticks to verify E2 stays in PEL rather than getting ACKed prematurely.
	time.Sleep(90 * time.Millisecond)
	pendingBeforeDone, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pendingBeforeDone.Count != 1 {
		cancel()
		<-done
		t.Fatalf("expected duplicate entry to remain un-ACKed (pending=1) while inflight, got %+v err=%v", pendingBeforeDone, err)
	}
	if calls.Load() != 0 {
		cancel()
		<-done
		t.Fatalf("expected 0 process calls while inflight by another worker, got %d", calls.Load())
	}

	// Simulate Worker A completing E1: sets doneKey and releases inflightKey.
	if err := client.Set(ctx, doneKey, "1", time.Hour).Err(); err != nil {
		t.Fatalf("set done key: %v", err)
	}
	_ = client.Del(ctx, inflightKey).Err()

	deadline = time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		if pErr == nil && pending.Count == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if calls.Load() != 0 {
		t.Fatalf("expected 0 process calls after doneKey was set, got %d", calls.Load())
	}
	resCount, err := client.XLen(ctx, contracts.StreamJudgeResults).Result()
	if err != nil || resCount != 0 {
		t.Fatalf("expected 0 judge_results entries from deferred duplicate, got %d (err=%v)", resCount, err)
	}
	pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries once doneKey appeared, got %+v err=%v", pending, err)
	}
}

func TestRunLoop_DuplicateRecoversWhenInflightReleasedWithoutDone(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555513"
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID
	doneKey := "algobloom:worker:done:" + contracts.StreamJudgeJobs + ":" + jobID

	if err := client.Set(ctx, inflightKey, "worker-a:entry-1:1", 5*time.Minute).Err(); err != nil {
		t.Fatalf("seed inflight key: %v", err)
	}
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444413")},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	var calls atomic.Int32
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"recover-worker-2",
			contracts.StreamJudgeResults,
			testLoopConfig(),
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				calls.Add(1)
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-15T15:00:00Z",
				}
			},
		)
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		if pErr == nil && pending.Count == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if calls.Load() != 0 {
		cancel()
		<-done
		t.Fatalf("expected 0 process calls while inflightKey held, got %d", calls.Load())
	}

	// Simulate Worker A failing publish and releasing inflightKey without setting doneKey.
	if err := client.Del(ctx, inflightKey).Err(); err != nil {
		t.Fatalf("del inflight key: %v", err)
	}

	deadline = time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		resCount, rErr := client.XLen(ctx, contracts.StreamJudgeResults).Result()
		if pErr == nil && rErr == nil && pending.Count == 0 && resCount == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if calls.Load() != 1 {
		t.Fatalf("expected deferred E2 to recover and execute once after inflightKey released, got %d", calls.Load())
	}
	if resCount, err := client.XLen(ctx, contracts.StreamJudgeResults).Result(); err != nil || resCount != 1 {
		t.Fatalf("expected 1 judge_results entry, got %d (err=%v)", resCount, err)
	}
	if n, err := client.Exists(ctx, doneKey).Result(); err != nil || n != 1 {
		t.Fatalf("expected doneKey %s to be set, got %d (err=%v)", doneKey, n, err)
	}
	if pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result(); err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries after recovery, got %+v err=%v", pending, err)
	}
}

func TestRunLoop_XAutoClaimsOrphanedEntryFromDeadConsumer(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	sw := broker.NewStreamWorker(client)
	if err := sw.EnsureConsumerGroup(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers); err != nil {
		t.Fatalf("ensure group: %v", err)
	}

	jobID := "55555555-5555-4555-8555-555555555514"
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444414")},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	// Simulate an old container ("dead-worker-old-hostname") reading E1 into its PEL and dying.
	streams, err := client.XReadGroup(ctx, &goredis.XReadGroupArgs{
		Group:    contracts.GroupJudgeWorkers,
		Consumer: "dead-worker-old-hostname",
		Streams:  []string{contracts.StreamJudgeJobs, ">"},
		Count:    1,
	}).Result()
	if err != nil || len(streams) != 1 || len(streams[0].Messages) != 1 {
		t.Fatalf("pre-read into dead consumer PEL failed: streams=%+v err=%v", streams, err)
	}

	cfg := testLoopConfig()
	cfg.ReclaimInterval = 20 * time.Millisecond
	cfg.ReclaimMinIdle = 40 * time.Millisecond

	time.Sleep(60 * time.Millisecond)

	var calls atomic.Int32
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"live-worker-new-hostname",
			contracts.StreamJudgeResults,
			cfg,
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				calls.Add(1)
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-15T15:01:00Z",
				}
			},
		)
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		resCount, rErr := client.XLen(ctx, contracts.StreamJudgeResults).Result()
		if pErr == nil && rErr == nil && pending.Count == 0 && resCount == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if calls.Load() != 1 {
		t.Fatalf("expected orphaned PEL entry to be XAUTOCLAIMed and processed once, got %d", calls.Load())
	}
	doneKey := "algobloom:worker:done:" + contracts.StreamJudgeJobs + ":" + jobID
	if n, err := client.Exists(ctx, doneKey).Result(); err != nil || n != 1 {
		t.Fatalf("expected doneKey %s to be set, got %d (err=%v)", doneKey, n, err)
	}
	if pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result(); err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries after XAUTOCLAIM recovery, got %+v err=%v", pending, err)
	}
}

func TestRunLoop_HeartbeatRenewsInflightLeaseDuringLongProcess(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555515"
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID

	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444415")},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	cfg := broker.LoopConfig{
		DoneTTL:         24 * time.Hour,
		InflightTTL:     200 * time.Millisecond,
		RenewInterval:   30 * time.Millisecond,
		ReadBlock:       25 * time.Millisecond,
		ReclaimInterval: 25 * time.Millisecond,
		ReclaimMinIdle:  200 * time.Millisecond,
	}

	processErrCh := make(chan string, 1)
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"heartbeat-worker-1",
			contracts.StreamJudgeResults,
			cfg,
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				if !mr.Exists(inflightKey) {
					processErrCh <- "expected inflightKey to exist at process start"
					return contracts.JudgeResultMessage{JobID: msg.JobID}
				}
				mr.FastForward(150 * time.Millisecond)
				time.Sleep(80 * time.Millisecond)
				if !mr.Exists(inflightKey) {
					processErrCh <- "expected heartbeat to keep inflightKey alive after FastForward(150ms)"
					return contracts.JudgeResultMessage{JobID: msg.JobID}
				}
				if ttl := mr.TTL(inflightKey); ttl <= 100*time.Millisecond {
					processErrCh <- "expected heartbeat PEXPIRE to refresh inflight TTL above 100ms, got " + ttl.String()
					return contracts.JudgeResultMessage{JobID: msg.JobID}
				}
				mr.FastForward(150 * time.Millisecond) // Total virtual elapsed 300ms > initial 200ms TTL.
				if !mr.Exists(inflightKey) {
					processErrCh <- "expected inflightKey to stay alive past 300ms after renewal"
					return contracts.JudgeResultMessage{JobID: msg.JobID}
				}
				processErrCh <- ""
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-15T15:02:00Z",
				}
			},
		)
	}()

	procMsg := <-processErrCh
	if procMsg != "" {
		cancel()
		<-done
		t.Fatal(procMsg)
	}

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		if pErr == nil && pending.Count == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if mr.Exists(inflightKey) {
		t.Fatalf("expected inflightKey to be released once job completed")
	}
}

func TestRunLoop_PublishFailureReleasesInflightLease(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555516"
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID
	doneKey := "algobloom:worker:done:" + contracts.StreamJudgeJobs + ":" + jobID

	// Force XAdd to fail with WRONGTYPE by occupying StreamJudgeResults with a string key.
	if err := client.Set(ctx, contracts.StreamJudgeResults, "force-xadd-wrongtype", 0).Err(); err != nil {
		t.Fatalf("set wrongtype key: %v", err)
	}
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: makeJudgeJobPayload(t, jobID, "44444444-4444-4444-8444-444444444416")},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	var calls atomic.Int32
	firstAttemptDone := make(chan struct{})
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"pubfail-worker-1",
			contracts.StreamJudgeResults,
			testLoopConfig(),
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				n := calls.Add(1)
				if n == 1 {
					close(firstAttemptDone)
				}
				return contracts.JudgeResultMessage{
					JobID:        msg.JobID,
					SubmissionID: msg.SubmissionID,
					ProblemID:    msg.ProblemID,
					Status:       "AC",
					Score:        100,
					CompletedAt:  "2026-12-15T15:03:00Z",
				}
			},
		)
	}()

	<-firstAttemptDone
	// Wait briefly until handleEntry hits XAdd WRONGTYPE error and releases inflightKey.
	deadline := time.Now().Add(1500 * time.Millisecond)
	released := false
	for time.Now().Before(deadline) {
		if !mr.Exists(inflightKey) {
			released = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !released {
		cancel()
		<-done
		t.Fatalf("expected inflightKey %s to be released after XAdd publish failure", inflightKey)
	}
	if n, err := client.Exists(ctx, doneKey).Result(); err != nil || n != 0 {
		cancel()
		<-done
		t.Fatalf("expected doneKey not to be set on failed XAdd, got %d err=%v", n, err)
	}
	if pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result(); err != nil || pending.Count != 1 {
		cancel()
		<-done
		t.Fatalf("expected entry to remain in PEL on failed XAdd, got %+v err=%v", pending, err)
	}

	// Clear the WRONGTYPE obstacle and verify the PEL retry finishes cleanly.
	if err := client.Del(ctx, contracts.StreamJudgeResults).Err(); err != nil {
		t.Fatalf("del wrongtype key: %v", err)
	}

	deadline = time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		resCount, rErr := client.XLen(ctx, contracts.StreamJudgeResults).Result()
		if pErr == nil && rErr == nil && pending.Count == 0 && resCount == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if resCount, err := client.XLen(ctx, contracts.StreamJudgeResults).Result(); err != nil || resCount != 1 {
		t.Fatalf("expected 1 judge_results entry after retry, got %d (err=%v)", resCount, err)
	}
	if n, err := client.Exists(ctx, doneKey).Result(); err != nil || n != 1 {
		t.Fatalf("expected doneKey %s to be set after retry, got %d (err=%v)", doneKey, n, err)
	}
	if pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result(); err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries after retry, got %+v err=%v", pending, err)
	}
}

// A re-verification after a revision reuses job_id with attempt > 0: it must run, while a duplicate
// of the same attempt is still deduplicated.
func TestRunLoop_VerifyAttemptsDedupSeparately(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555520"
	for _, attempt := range []int{0, 0, 1, 1} {
		b, err := json.Marshal(contracts.VerifyJobMessage{JobID: jobID, ProblemID: "p", Attempt: attempt})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.XAdd(ctx, &goredis.XAddArgs{
			Stream: contracts.StreamVerifyJobs,
			Values: map[string]any{contracts.PayloadField: string(b)},
		}).Err(); err != nil {
			t.Fatal(err)
		}
	}

	var calls atomic.Int32
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = broker.RunLoopWithConfig(runCtx, client, contracts.StreamVerifyJobs, contracts.GroupVerifyWorkers,
			"attempt-worker-1", contracts.StreamVerifyResults, testLoopConfig(),
			func(_ context.Context, msg contracts.VerifyJobMessage) contracts.VerifyResultMessage {
				calls.Add(1)
				return contracts.VerifyResultMessage{JobID: msg.JobID, ProblemID: msg.ProblemID, Attempt: msg.Attempt}
			})
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamVerifyJobs, contracts.GroupVerifyWorkers).Result()
		if pErr == nil && pending.Count == 0 && calls.Load() == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done

	if calls.Load() != 2 {
		t.Fatalf("expected one run per attempt (2), got %d", calls.Load())
	}
	if n, err := client.XLen(ctx, contracts.StreamVerifyResults).Result(); err != nil || n != 2 {
		t.Fatalf("expected 2 verify_results entries, got %d (err=%v)", n, err)
	}
}
