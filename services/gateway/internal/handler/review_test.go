package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

// --- memoryOrchStore: ReviewStore ---

func (m *memoryOrchStore) ListProblemsForReview(_ context.Context, _ int) ([]repo.ReviewItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := []repo.ReviewItem{}
	for id, p := range m.problems {
		if p.Status != "PENDING_REVIEW" {
			continue
		}
		it := repo.ReviewItem{ProblemID: id, Slug: p.Slug, Title: p.Title, Difficulty: p.Difficulty, CreatedBy: p.CreatedBy, UpdatedAt: p.UpdatedAt}
		for jid, j := range m.jobs {
			if j.ResourceID != nil && *j.ResourceID == id {
				jobID := jid
				it.JobID, it.Result = &jobID, j.Result
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func (m *memoryOrchStore) DecideProblemReview(_ context.Context, problemID string, approve bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.problems[problemID]
	if !ok {
		return "", repo.ErrNotFound
	}
	if p.Status != "PENDING_REVIEW" {
		return "", repo.ErrNotPendingReview
	}
	p.Status = "FAILED"
	if approve {
		p.Status = "PUBLISHED"
	}
	return p.Status, nil
}

func newReviewEnv(t *testing.T, review bool) *orchTestEnv {
	t.Helper()
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 2*time.Second).WithRevision(env.store, 2).WithProblemReview(env.store, review)
	return env
}

func TestReviewFixedProblemWaitsForTeacher(t *testing.T) {
	env := newReviewEnv(t, true)
	jobID, first := generateAndReadVerifyJob(t, env)

	deliver(t, env, mismatch(first))
	jobs := verifyJobs(t, env)
	if len(jobs) != 2 || jobs[1].JobID != jobID || jobs[1].Attempt != 1 || jobs[1].Oracle == nil {
		t.Fatalf("expected a re-verify job with attempt 1 and the same oracle: %+v", jobs)
	}
	req, _ := env.lastGenReq.Load().(service.AIGenerateProblemRequest)
	if req.Revision == nil || req.Revision.Attempt != 1 || req.Revision.PreviousProblem == nil ||
		len(req.Revision.Failures) != 1 || req.Revision.Failures[0].Check != "oracle_agrees" ||
		!strings.Contains(req.Revision.Failures[0].Note, "brute force prints: 6") || len(req.Tags) == 0 {
		t.Fatalf("unexpected revision request: %+v", req.Revision)
	}
	if j := jobOf(t, env, jobID); j.Status != "RUNNING" || problemStatus(env, first.ProblemID) != "VERIFYING" {
		t.Fatalf("job and problem stay in progress during re-verify: job=%s problem=%s", j.Status, problemStatus(env, first.ProblemID))
	}

	deliver(t, env, clean(jobs[1]))
	j := jobOf(t, env, jobID)
	if j.Status != "COMPLETED" || problemStatus(env, first.ProblemID) != "PENDING_REVIEW" {
		t.Fatalf("revised problem must wait for review: job=%s problem=%s", j.Status, problemStatus(env, first.ProblemID))
	}
	if j.Result["review_tier"] != "yellow" || j.Result["revisions"] == nil || j.Result["problem_status"] != "PENDING_REVIEW" {
		t.Fatalf("job result should record tier, outcome and revisions: %v", j.Result)
	}
	if revs, _ := json.Marshal(j.Result["revisions"]); !strings.Contains(string(revs), "brute force prints: 6") {
		t.Fatalf("revision record keeps the failing test for the teacher: %s", revs)
	}

	// Teacher sees it in the queue and approves it.
	rec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/problems/review-queue", nil,
		map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), first.ProblemID) {
		t.Fatalf("review queue: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/"+first.ProblemID+"/review",
		map[string]any{"decision": "APPROVE"}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusOK || problemStatus(env, first.ProblemID) != "PUBLISHED" {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/"+first.ProblemID+"/review",
		map[string]any{"decision": "REJECT"}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second decision must be refused, got %d", rec.Code)
	}
}

func TestReviewGetsFlaggedOriginalWhenRevisionIsDropped(t *testing.T) {
	env := newReviewEnv(t, true)
	jobID, first := generateAndReadVerifyJob(t, env)

	changed := service.AIGenerateProblemResponse{
		Slug: "generated-dp-problem", Title: "Generated DP Problem",
		StatementMD: "A different statement the model wrote while fixing the code.", InputFormatMD: "First line N",
		OutputFormatMD: "Single int", ConstraintsMD: "1 <= N <= 10^5", TargetComplexity: "O(N log N)",
		SampleCases: []repo.SampleCase{{Input: "1\n1", Output: "1"}},
		SubtaskTiers: []repo.SubtaskTier{{Tier: 1, MaxN: 100, Points: 25, TimeLimitMS: 2000}, {Tier: 2, MaxN: 1000, Points: 25, TimeLimitMS: 2000},
			{Tier: 3, MaxN: 10000, Points: 25, TimeLimitMS: 2000}, {Tier: 4, MaxN: 100000, Points: 25, TimeLimitMS: 2000}},
		GeneratorCode: "print(2)\n", ReferenceSolutionCPP: "int main(){}\n", ModelVersion: "gemini-3.8-flash",
	}
	body, _ := json.Marshal(changed)
	env.setCustomAIResponse(http.StatusOK, "", string(body))

	deliver(t, env, mismatch(first))
	if n := len(verifyJobs(t, env)); n != 1 {
		t.Fatalf("a revision that changes the statement must not be verified, got %d verify jobs", n)
	}
	j := jobOf(t, env, jobID)
	if j.Status != "COMPLETED" || problemStatus(env, first.ProblemID) != "PENDING_REVIEW" {
		t.Fatalf("original flagged problem goes to review: job=%s problem=%s", j.Status, problemStatus(env, first.ProblemID))
	}
	revs, _ := json.Marshal(j.Result["revisions"])
	if !strings.Contains(string(revs), `"spec_changed"`) || !strings.Contains(string(revs), "statement_md") {
		t.Fatalf("revision record should name the changed field: %s", revs)
	}
	if env.store.problemCode[first.ProblemID] != ([2]string{}) {
		t.Fatal("problem code must not change when the revision is dropped")
	}
}

func TestReviewOffPublishesButRecordsTier(t *testing.T) {
	env := newReviewEnv(t, false)
	jobID, first := generateAndReadVerifyJob(t, env)
	deliver(t, env, mismatch(first))
	jobs := verifyJobs(t, env)
	deliver(t, env, clean(jobs[1]))
	j := jobOf(t, env, jobID)
	if problemStatus(env, first.ProblemID) != "PUBLISHED" || j.Result["review_tier"] != "yellow" ||
		j.Result["problem_status"] != "PUBLISHED" {
		t.Fatalf("review off: problem=%s result=%v", problemStatus(env, first.ProblemID), j.Result)
	}
}

func TestReviewEndpointsAreTeacherOnly(t *testing.T) {
	env := newReviewEnv(t, true)
	rec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/problems/review-queue", nil,
		map[string]string{"Authorization": "Bearer " + env.studentJWT})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student review queue: %d", rec.Code)
	}
	rec = doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/"+env.problem1ID+"/review",
		map[string]any{"decision": "MAYBE"}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid decision: %d", rec.Code)
	}
	rec = doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/"+env.problem1ID+"/review",
		map[string]any{"decision": "APPROVE"}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("published problem is not pending review: %d", rec.Code)
	}
}
