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

func TestRunLoop_ConsumesPublishesAndAcks(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobPayload, _ := json.Marshal(contracts.JudgeJobMessage{
		JobID:        "55555555-5555-4555-8555-555555555502",
		SubmissionID: "44444444-4444-4444-8444-444444444401",
		ProblemID:    "33333333-3333-4333-8333-333333333301",
		Language:     "cpp20",
		SourceCode:   "int main(){}",
	})

	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: string(jobPayload)},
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

	// Poll until judge_results receives the published message.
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
	jobPayload, _ := json.Marshal(contracts.JudgeJobMessage{
		JobID:        jobID,
		SubmissionID: "44444444-4444-4444-8444-444444444410",
		ProblemID:    "33333333-3333-4333-8333-333333333301",
		Language:     "cpp20",
		SourceCode:   "int main(){}",
	})

	for i := 0; i < 2; i++ {
		if err := client.XAdd(ctx, &goredis.XAddArgs{
			Stream: contracts.StreamJudgeJobs,
			Values: map[string]any{contracts.PayloadField: string(jobPayload)},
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
		_ = broker.RunLoop(
			runCtx,
			client,
			contracts.StreamJudgeJobs,
			contracts.GroupJudgeWorkers,
			"dedup-worker-1",
			contracts.StreamJudgeResults,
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
	time.Sleep(100 * time.Millisecond)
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

func TestRunLoop_ResumesOwnInflightEntryFromPEL(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	sw := broker.NewStreamWorker(client)
	if err := sw.EnsureConsumerGroup(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers); err != nil {
		t.Fatalf("ensure group: %v", err)
	}

	jobID := "55555555-5555-4555-8555-555555555511"
	jobPayload, _ := json.Marshal(contracts.JudgeJobMessage{
		JobID:        jobID,
		SubmissionID: "44444444-4444-4444-8444-444444444411",
		ProblemID:    "33333333-3333-4333-8333-333333333301",
		Language:     "cpp20",
		SourceCode:   "int main(){}",
	})

	entryID, err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: string(jobPayload)},
	}).Result()
	if err != nil {
		t.Fatalf("xadd: %v", err)
	}

	// Simulate prior worker claiming entry into PEL and holding inflight lease before crashing.
	streams, err := client.XReadGroup(ctx, &goredis.XReadGroupArgs{
		Group:    contracts.GroupJudgeWorkers,
		Consumer: "pel-worker-1",
		Streams:  []string{contracts.StreamJudgeJobs, ">"},
		Count:    1,
	}).Result()
	if err != nil || len(streams) != 1 || len(streams[0].Messages) != 1 {
		t.Fatalf("pre-read into PEL failed: streams=%+v err=%v", streams, err)
	}
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID
	doneKey := "algobloom:worker:done:" + contracts.StreamJudgeJobs + ":" + jobID
	if err := client.Set(ctx, inflightKey, entryID, 5*time.Minute).Err(); err != nil {
		t.Fatalf("seed inflight key: %v", err)
	}

	var calls atomic.Int32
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
			"pel-worker-1",
			contracts.StreamJudgeResults,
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
	cancel()
	<-done

	if calls.Load() != 1 {
		t.Fatalf("expected PEL entry to resume and run once, got %d", calls.Load())
	}
	if n, err := client.Exists(ctx, doneKey).Result(); err != nil || n != 1 {
		t.Fatalf("expected done key %s to be set, got exists=%d err=%v", doneKey, n, err)
	}
	if n, err := client.Exists(ctx, inflightKey).Result(); err != nil || n != 0 {
		t.Fatalf("expected inflight key %s to be deleted after XAdd, got exists=%d err=%v", inflightKey, n, err)
	}
	pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries in PEL, got %+v err=%v", pending, err)
	}
}

func TestRunLoop_SkipsDuplicateWhileInflightByOtherEntry(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	jobID := "55555555-5555-4555-8555-555555555512"
	inflightKey := "algobloom:worker:inflight:" + contracts.StreamJudgeJobs + ":" + jobID
	if err := client.Set(ctx, inflightKey, "other-entry-id", 5*time.Minute).Err(); err != nil {
		t.Fatalf("seed inflight key: %v", err)
	}

	jobPayload, _ := json.Marshal(contracts.JudgeJobMessage{
		JobID:        jobID,
		SubmissionID: "44444444-4444-4444-8444-444444444412",
		ProblemID:    "33333333-3333-4333-8333-333333333301",
		Language:     "cpp20",
		SourceCode:   "int main(){}",
	})
	if err := client.XAdd(ctx, &goredis.XAddArgs{
		Stream: contracts.StreamJudgeJobs,
		Values: map[string]any{contracts.PayloadField: string(jobPayload)},
	}).Err(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	var calls atomic.Int32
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
			"dedup-worker-2",
			contracts.StreamJudgeResults,
			func(_ context.Context, msg contracts.JudgeJobMessage) contracts.JudgeResultMessage {
				calls.Add(1)
				return contracts.JudgeResultMessage{JobID: msg.JobID}
			},
		)
	}()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		pending, pErr := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
		if pErr == nil && pending.Count == 0 {
			// Also wait until group delivered at least 1 message so we know it processed & ACKed.
			info, iErr := client.XInfoConsumers(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
			if iErr == nil && len(info) > 0 && pending.Count == 0 {
				time.Sleep(50 * time.Millisecond)
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	<-done

	if calls.Load() != 0 {
		t.Fatalf("expected 0 process calls when another entry holds inflight lease, got %d", calls.Load())
	}
	resCount, err := client.XLen(ctx, contracts.StreamJudgeResults).Result()
	if err != nil || resCount != 0 {
		t.Fatalf("expected 0 judge_results entries, got %d (err=%v)", resCount, err)
	}
	pending, err := client.XPending(ctx, contracts.StreamJudgeJobs, contracts.GroupJudgeWorkers).Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("expected 0 pending entries in PEL after skipping duplicate, got %+v err=%v", pending, err)
	}
}
