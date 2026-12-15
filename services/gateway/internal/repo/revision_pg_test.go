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

// Runs only with TEST_DATABASE_URL (a throwaway Postgres): applies the migrations twice and walks
// one job through the oracle payload and a revision.
func TestRevisionSQL(t *testing.T) {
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
	dir := filepath.Join("..", "..", "migrations")
	for i := 0; i < 2; i++ { // migrations run on every start
		if err := repo.ApplyMigrations(ctx, pool, dir, true); err != nil {
			t.Fatalf("migrate (run %d): %v", i+1, err)
		}
	}
	s := repo.NewStore(pool)
	teacher := "11111111-1111-4111-8111-111111111111"

	jobID, err := s.CreatePendingProblemGenerateJob(ctx, teacher, map[string]any{"tags": []string{"dp"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkJobRunning(ctx, jobID); err != nil {
		t.Fatal(err)
	}
	tiers := []repo.SubtaskTier{{Tier: 1, MaxN: 100, Points: 25, TimeLimitMS: 2000}, {Tier: 2, MaxN: 1000, Points: 25, TimeLimitMS: 2000},
		{Tier: 3, MaxN: 10000, Points: 25, TimeLimitMS: 2000}, {Tier: 4, MaxN: 100000, Points: 25, TimeLimitMS: 2000}}
	problemID, err := s.CreateGeneratedProblemForJob(ctx, jobID, repo.CreateGeneratedProblemParams{
		Slug: "pg-revision-" + jobID[:8], Title: "PG revision", StatementMD: "Statement long enough.", InputFormatMD: "N",
		OutputFormatMD: "X", ConstraintsMD: "1 <= N", Difficulty: 1200, TimeLimitMS: 2000, MemoryLimitMB: 256,
		TargetComplexity: "O(N)", SampleCases: []repo.SampleCase{{Input: "1", Output: "1"}}, SubtaskTiers: tiers,
		GeneratorCode: "print(1)", ReferenceSolutionCPP: "int main(){}", CreatedBy: teacher,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.MergeJobPayload(ctx, jobID, map[string]any{"oracle": map[string]any{"small_max_n": 8}}); err != nil {
		t.Fatal(err)
	}
	payload, err := s.GetJobPayload(ctx, jobID)
	if err != nil || payload["oracle"] == nil || payload["tags"] == nil {
		t.Fatalf("merged payload keeps old keys: %v %v", payload, err)
	}

	if ok, err := s.BeginRevision(ctx, jobID, 0); err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if ok, _ := s.BeginRevision(ctx, jobID, 0); ok {
		t.Fatal("second claim of attempt 0 must fail")
	}
	payload, _ = s.GetJobPayload(ctx, jobID)
	if payload["attempt"] != float64(1) {
		t.Fatalf("attempt = %v", payload["attempt"])
	}

	src, err := s.GetProblemForRevision(ctx, problemID)
	if err != nil || src.Status != "VERIFYING" || len(src.SubtaskTiers) != 4 || src.SampleCases[0].Output != "1" {
		t.Fatalf("revision source: %+v %v", src, err)
	}
	if err := s.ReplaceProblemCode(ctx, problemID, "print(2)", "int main(){return 0;}"); err != nil {
		t.Fatal(err)
	}
	if src, _ = s.GetProblemForRevision(ctx, problemID); src.GeneratorCode != "print(2)" {
		t.Fatalf("code not replaced: %q", src.GeneratorCode)
	}

	if err := s.ApplyVerifyResult(ctx, repo.ApplyVerifyResultParams{JobID: jobID, ProblemID: problemID, Verified: true,
		Result: map[string]any{"review_tier": "yellow"}, CompletedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceProblemCode(ctx, problemID, "x", "y"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("code is frozen after verification: %v", err)
	}
	if ok, _ := s.BeginRevision(ctx, jobID, 1); ok {
		t.Fatal("a completed job cannot start a revision")
	}
}
