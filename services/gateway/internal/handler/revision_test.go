package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

// --- memoryOrchStore: RevisionStore ---

func (m *memoryOrchStore) BeginRevision(_ context.Context, jobID string, fromAttempt int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok || j.Status == "COMPLETED" || j.Status == "FAILED" {
		return false, nil
	}
	if m.payloads == nil {
		m.payloads = map[string]map[string]any{}
	}
	if m.payloads[jobID] == nil {
		m.payloads[jobID] = map[string]any{}
	}
	cur, _ := m.payloads[jobID]["attempt"].(float64)
	if int(cur) != fromAttempt {
		return false, nil
	}
	m.payloads[jobID]["attempt"] = float64(fromAttempt + 1)
	return true, nil
}

func (m *memoryOrchStore) GetProblemForRevision(_ context.Context, problemID string) (*repo.RevisionSource, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.problems[problemID]
	if !ok {
		return nil, repo.ErrNotFound
	}
	code, ok := m.problemCode[problemID]
	if !ok {
		code = [2]string{"import sys\nprint(sys.argv[1])\n", "#include <iostream>\nint main(){return 0;}\n"}
	}
	return &repo.RevisionSource{
		ID: p.ID, Slug: p.Slug, Title: p.Title, StatementMD: p.StatementMD, InputFormatMD: p.InputFormatMD,
		OutputFormatMD: p.OutputFormatMD, ConstraintsMD: p.ConstraintsMD, TargetComplexity: p.TargetComplexity,
		TimeLimitMS: p.TimeLimitMS, MemoryLimitMB: p.MemoryLimitMB, SampleCases: p.SampleCases,
		SubtaskTiers: p.SubtaskTiers, GeneratorCode: code[0], ReferenceSolutionCPP: code[1], Status: p.Status,
	}, nil
}

func (m *memoryOrchStore) ReplaceProblemCode(_ context.Context, problemID, generatorCode, referenceCPP string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.problems[problemID]
	if !ok || p.Status != "VERIFYING" {
		return repo.ErrNotFound
	}
	if m.problemCode == nil {
		m.problemCode = map[string][2]string{}
	}
	m.problemCode[problemID] = [2]string{generatorCode, referenceCPP}
	p.Version++
	return nil
}

// --- helpers ---

func newRevisionEnv(t *testing.T) *orchTestEnv {
	t.Helper()
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 2*time.Second).WithRevision(env.store, 2)
	return env
}

func verifyJobs(t *testing.T, env *orchTestEnv) []gwredis.VerifyJobMessage {
	t.Helper()
	entries, err := env.redisClient.XRange(context.Background(), gwredis.StreamVerifyJobs, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]gwredis.VerifyJobMessage, 0, len(entries))
	for _, e := range entries {
		var msg gwredis.VerifyJobMessage
		_ = json.Unmarshal([]byte(e.Values[gwredis.PayloadField].(string)), &msg)
		out = append(out, msg)
	}
	return out
}

func deliver(t *testing.T, env *orchTestEnv, msg gwredis.VerifyResultMessage) {
	t.Helper()
	if msg.CompletedAt == "" {
		msg.CompletedAt = "2026-12-15T10:00:00Z"
	}
	if err := env.orch.HandleVerifyResult(context.Background(), msg); err != nil {
		t.Fatalf("HandleVerifyResult: %v", err)
	}
	env.orch.WaitBackgroundJobs()
}

func mismatch(job gwredis.VerifyJobMessage) gwredis.VerifyResultMessage {
	return gwredis.VerifyResultMessage{
		JobID: job.JobID, ProblemID: job.ProblemID, Attempt: job.Attempt, Verified: true,
		StoragePath: "/data/problems/" + job.ProblemID, OracleStatus: "checked",
		OracleFlags: []gwredis.OracleFlag{{Code: "ORACLE_MISMATCH", Note: "Input: 3 1 2 3 | reference prints: 5 | brute force prints: 6"}},
	}
}

func clean(job gwredis.VerifyJobMessage) gwredis.VerifyResultMessage {
	return gwredis.VerifyResultMessage{JobID: job.JobID, ProblemID: job.ProblemID, Attempt: job.Attempt, Verified: true,
		StoragePath: "/data/problems/" + job.ProblemID, OracleStatus: "checked"}
}

func problemStatus(env *orchTestEnv, id string) string {
	env.store.mu.RLock()
	defer env.store.mu.RUnlock()
	return env.store.problems[id].Status
}

func jobOf(t *testing.T, env *orchTestEnv, id string) *repo.Job {
	t.Helper()
	j, err := env.store.GetJobByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// --- tests ---

func TestRevisionFixesFlaggedProblem(t *testing.T) {
	env := newRevisionEnv(t)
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
	if j.Status != "COMPLETED" || problemStatus(env, first.ProblemID) != "PUBLISHED" {
		t.Fatalf("without review the fixed problem publishes: job=%s problem=%s", j.Status, problemStatus(env, first.ProblemID))
	}
	if j.Result["review_tier"] != "yellow" || j.Result["revisions"] == nil {
		t.Fatalf("job result should record tier and revisions: %v", j.Result)
	}
	if revs, _ := json.Marshal(j.Result["revisions"]); !strings.Contains(string(revs), "brute force prints: 6") {
		t.Fatalf("revision record keeps the failing test for the teacher: %s", revs)
	}
}

func TestRevisionThatChangesSpecIsDropped(t *testing.T) {
	env := newRevisionEnv(t)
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
	if j.Status != "COMPLETED" || problemStatus(env, first.ProblemID) != "PUBLISHED" || j.Result["review_tier"] != "yellow" {
		t.Fatalf("the original flagged result stands: job=%s problem=%s", j.Status, problemStatus(env, first.ProblemID))
	}
	revs, _ := json.Marshal(j.Result["revisions"])
	if !strings.Contains(string(revs), `"spec_changed"`) || !strings.Contains(string(revs), "statement_md") {
		t.Fatalf("revision record should name the changed field: %s", revs)
	}
	if env.store.problemCode[first.ProblemID] != ([2]string{}) {
		t.Fatal("problem code must not change when the revision is dropped")
	}
}

func TestRevisionOnSandboxFailureAndAttemptLimit(t *testing.T) {
	env := newRevisionEnv(t)
	jobID, first := generateAndReadVerifyJob(t, env)

	code, msg := "REFERENCE_COMPILE_ERROR", "g++: error: expected ';'"
	deliver(t, env, gwredis.VerifyResultMessage{JobID: jobID, ProblemID: first.ProblemID, Verified: false, ErrorCode: &code, ErrorMessage: &msg})
	req, _ := env.lastGenReq.Load().(service.AIGenerateProblemRequest)
	if req.Revision == nil || req.Revision.Failures[0].Check != "reference_compile_error" ||
		req.Revision.Failures[0].Note != msg {
		t.Fatalf("sandbox failure should be revised with the worker note: %+v", req.Revision)
	}
	jobs := verifyJobs(t, env)
	deliver(t, env, mismatch(jobs[1]))
	jobs = verifyJobs(t, env)
	if len(jobs) != 3 || jobs[2].Attempt != 2 {
		t.Fatalf("expected a second revision: %+v", jobs)
	}
	// Attempt 2 is the last: still flagged, so it is applied without a third revision.
	deliver(t, env, mismatch(jobs[2]))
	if n := len(verifyJobs(t, env)); n != 3 {
		t.Fatalf("no third revision expected, got %d verify jobs", n)
	}
	if problemStatus(env, first.ProblemID) != "PUBLISHED" || env.aiGenerateCnt.Load() != 3 {
		t.Fatalf("problem=%s generate calls=%d", problemStatus(env, first.ProblemID), env.aiGenerateCnt.Load())
	}
	// Raw worker diagnostics reach the AI Service only, never jobs.result.
	revs, _ := json.Marshal(jobOf(t, env, jobID).Result["revisions"])
	if strings.Contains(string(revs), "g++") || !strings.Contains(string(revs), "reference_compile_error") ||
		!strings.Contains(string(revs), "brute force prints: 6") {
		t.Fatalf("revisions should keep oracle evidence and drop sandbox notes: %s", revs)
	}
}

// Revision does not depend on the oracle: with AI_ORACLE_ENABLED=false the generate request must still
// be stored so a sandbox failure can be revised.
func TestRevisionWithoutOracleRevisesSandboxFailure(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithRevision(env.store, 2)
	jobID, first := generateAndReadVerifyJob(t, env)
	if first.Oracle != nil {
		t.Fatalf("oracle is off, verify job must not carry one: %+v", first.Oracle)
	}

	code, msg := "GENERATOR_FAILED", "Traceback: IndexError"
	deliver(t, env, gwredis.VerifyResultMessage{JobID: jobID, ProblemID: first.ProblemID, Verified: false, ErrorCode: &code, ErrorMessage: &msg})
	jobs := verifyJobs(t, env)
	if len(jobs) != 2 || jobs[1].Attempt != 1 || jobs[1].Oracle != nil {
		t.Fatalf("expected a re-verify job with attempt 1 and no oracle: %+v", jobs)
	}
	req, _ := env.lastGenReq.Load().(service.AIGenerateProblemRequest)
	if req.Revision == nil || req.Revision.Failures[0].Check != "generator_failed" || len(req.Tags) == 0 {
		t.Fatalf("unexpected revision request: %+v", req.Revision)
	}
}

func TestStaleAndDuplicateVerifyResultsAreIgnored(t *testing.T) {
	env := newRevisionEnv(t)
	jobID, first := generateAndReadVerifyJob(t, env)
	deliver(t, env, mismatch(first))
	deliver(t, env, mismatch(first)) // redelivery of attempt 0 after the revision started
	if n := len(verifyJobs(t, env)); n != 2 || env.aiGenerateCnt.Load() != 2 {
		t.Fatalf("duplicate must not start another revision: verify jobs=%d generate=%d", n, env.aiGenerateCnt.Load())
	}
	if j := jobOf(t, env, jobID); j.Status != "RUNNING" {
		t.Fatalf("stale result must not finish the job: %s", j.Status)
	}
}

func TestInfrastructureErrorIsNotRevised(t *testing.T) {
	env := newRevisionEnv(t)
	jobID, first := generateAndReadVerifyJob(t, env)
	code, msg := "WORKER_IO_ERROR", "disk full"
	deliver(t, env, gwredis.VerifyResultMessage{JobID: jobID, ProblemID: first.ProblemID, ErrorCode: &code, ErrorMessage: &msg})
	if n := len(verifyJobs(t, env)); n != 1 || problemStatus(env, first.ProblemID) != "FAILED" {
		t.Fatalf("infrastructure errors fail as before: verify jobs=%d problem=%s", n, problemStatus(env, first.ProblemID))
	}
	if j := jobOf(t, env, jobID); j.Result["review_tier"] != "red" {
		t.Fatalf("expected red tier: %v", j.Result)
	}
}

// With the oracle on, a problem the oracle could not check is not green: it has had no independent check.
func TestUncheckedOracleIsYellow(t *testing.T) {
	env := newRevisionEnv(t)
	jobID, first := generateAndReadVerifyJob(t, env)
	res := clean(first)
	res.OracleStatus = "unusable"
	deliver(t, env, res)
	j := jobOf(t, env, jobID)
	if n := len(verifyJobs(t, env)); n != 1 {
		t.Fatalf("an unusable oracle raises no flag and must not be revised, got %d verify jobs", n)
	}
	if j.Result["review_tier"] != "yellow" || j.Result["oracle_status"] != "unusable" {
		t.Fatalf("expected yellow tier with oracle_status unusable: %v", j.Result)
	}
}

func TestCleanFirstVerifyIsPublishedDirectly(t *testing.T) {
	env := newRevisionEnv(t)
	jobID, first := generateAndReadVerifyJob(t, env)
	deliver(t, env, clean(first))
	if problemStatus(env, first.ProblemID) != "PUBLISHED" || jobOf(t, env, jobID).Result["review_tier"] != "green" {
		t.Fatalf("green problems publish as before: %s", problemStatus(env, first.ProblemID))
	}
}
