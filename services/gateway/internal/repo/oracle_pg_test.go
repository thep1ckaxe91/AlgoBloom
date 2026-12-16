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

// Runs only with TEST_DATABASE_URL (a throwaway Postgres): the JSONB merge must keep jobs.payload an object.
func TestJobPayloadSQL(t *testing.T) {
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
	if err := repo.ApplyMigrations(ctx, pool, filepath.Join("..", "..", "migrations"), true); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := repo.NewStore(pool)
	teacher := "11111111-1111-4111-8111-111111111111"

	jobID, err := s.CreatePendingProblemGenerateJob(ctx, teacher, map[string]any{"tags": []string{"dp"}})
	if err != nil {
		t.Fatal(err)
	}
	problemID, err := s.CreateGeneratedProblemForJob(ctx, jobID, repo.CreateGeneratedProblemParams{
		Slug: "pg-payload-" + jobID[:8], Title: "PG payload", StatementMD: "Statement long enough.", InputFormatMD: "N",
		OutputFormatMD: "X", ConstraintsMD: "1 <= N", Difficulty: 1200, TimeLimitMS: 2000, MemoryLimitMB: 256,
		TargetComplexity: "O(N)", SampleCases: []repo.SampleCase{{Input: "1", Output: "1"}},
		GeneratorCode: "print(1)", ReferenceSolutionCPP: "int main(){}", CreatedBy: teacher,
		JobPayload: map[string]any{"tags": []string{"dp"}, "ai_request": map[string]any{"difficulty": 1200}},
	})
	if err != nil || problemID == "" {
		t.Fatalf("create generated problem: %q %v", problemID, err)
	}
	payload, err := s.GetJobPayload(ctx, jobID)
	if err != nil || payload["tags"] == nil || payload["ai_request"] == nil {
		t.Fatalf("job payload must be merged in the create transaction: %v %v", payload, err)
	}
	if err := s.MergeJobPayload(ctx, jobID, nil); err != nil {
		t.Fatalf("nil patch: %v", err)
	}
	if err := s.MergeJobPayload(ctx, jobID, map[string]any{"oracle": map[string]any{"small_max_n": 8}}); err != nil {
		t.Fatal(err)
	}
	payload, err = s.GetJobPayload(ctx, jobID)
	if err != nil || payload["oracle"] == nil || payload["tags"] == nil || payload["ai_request"] == nil {
		t.Fatalf("payload after merge: %v %v", payload, err)
	}

	for _, id := range []string{"33333333-3333-4333-8333-333333333333", "not-a-uuid"} {
		if err := s.MergeJobPayload(ctx, id, map[string]any{"k": 1}); !errors.Is(err, repo.ErrNotFound) {
			t.Errorf("MergeJobPayload(%q) = %v, want ErrNotFound", id, err)
		}
		if _, err := s.GetJobPayload(ctx, id); !errors.Is(err, repo.ErrNotFound) {
			t.Errorf("GetJobPayload(%q) = %v, want ErrNotFound", id, err)
		}
	}
}
