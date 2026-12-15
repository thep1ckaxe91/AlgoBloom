package repo_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

// Runs only with TEST_DATABASE_URL: PENDING_REVIEW passes the status CHECK after migration 003,
// shows up in the queue with its job result, and accepts exactly one teacher decision.
func TestReviewSQL(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := repo.NewPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for i := 0; i < 2; i++ {
		if err := repo.ApplyMigrations(ctx, pool, filepath.Join("..", "..", "migrations"), true); err != nil {
			t.Fatalf("migrate (run %d): %v", i+1, err)
		}
	}
	s := repo.NewStore(pool)
	teacher := "11111111-1111-4111-8111-111111111111"
	jobID, err := s.CreatePendingProblemGenerateJob(ctx, teacher, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	tiers := []repo.SubtaskTier{{Tier: 1, MaxN: 100, Points: 25, TimeLimitMS: 2000}, {Tier: 2, MaxN: 1000, Points: 25, TimeLimitMS: 2000},
		{Tier: 3, MaxN: 10000, Points: 25, TimeLimitMS: 2000}, {Tier: 4, MaxN: 100000, Points: 25, TimeLimitMS: 2000}}
	problemID, err := s.CreateGeneratedProblemForJob(ctx, jobID, repo.CreateGeneratedProblemParams{
		Slug: "pg-review-" + jobID[:8], Title: "PG review", StatementMD: "Statement long enough.", InputFormatMD: "N",
		OutputFormatMD: "X", ConstraintsMD: "1 <= N", Difficulty: 1200, TimeLimitMS: 2000, MemoryLimitMB: 256,
		TargetComplexity: "O(N)", SampleCases: []repo.SampleCase{{Input: "1", Output: "1"}}, SubtaskTiers: tiers,
		GeneratorCode: "print(1)", ReferenceSolutionCPP: "int main(){}", CreatedBy: teacher,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyVerifyResult(ctx, repo.ApplyVerifyResultParams{JobID: jobID, ProblemID: problemID, Verified: true,
		Result: map[string]any{"review_tier": "yellow"}, CompletedAt: time.Now(), NeedsReview: true}); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListProblemsForReview(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var found *repo.ReviewItem
	for i := range items {
		if items[i].ProblemID == problemID {
			found = &items[i]
		}
	}
	if found == nil || found.JobID == nil || *found.JobID != jobID || found.Result["review_tier"] != "yellow" {
		t.Fatalf("review queue item: %+v", found)
	}
	if job, err := s.GetJobByID(ctx, jobID); err != nil || job.Status != "COMPLETED" {
		t.Fatalf("job completes while the problem waits: %+v %v", job, err)
	}
	status, err := s.DecideProblemReview(ctx, problemID, true)
	if err != nil || status != "PUBLISHED" {
		t.Fatalf("approve: %s %v", status, err)
	}
	if _, err := s.DecideProblemReview(ctx, problemID, false); !errors.Is(err, repo.ErrNotPendingReview) {
		t.Fatalf("second decision: %v", err)
	}
	if _, err := s.DecideProblemReview(ctx, "00000000-0000-4000-8000-000000000000", true); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("missing problem: %v", err)
	}
}
