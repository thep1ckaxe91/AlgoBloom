package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/handler"
	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

func (m *memoryOrchStore) MergeJobPayload(_ context.Context, jobID string, patch map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[jobID]; !ok {
		return repo.ErrNotFound
	}
	return m.mergePayloadLocked(jobID, patch)
}

// mergePayloadLocked merges patch into the job payload; the caller holds m.mu.
func (m *memoryOrchStore) mergePayloadLocked(jobID string, patch map[string]any) error {
	if len(patch) == 0 {
		return nil
	}
	if m.payloads == nil {
		m.payloads = map[string]map[string]any{}
	}
	if m.payloads[jobID] == nil {
		m.payloads[jobID] = map[string]any{}
	}
	// Round-trip through JSON like the JSONB column does.
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	for k, v := range decoded {
		m.payloads[jobID][k] = v
	}
	return nil
}

func (m *memoryOrchStore) GetJobPayload(_ context.Context, jobID string) (map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.jobs[jobID]; !ok {
		return nil, repo.ErrNotFound
	}
	out := map[string]any{}
	for k, v := range m.payloads[jobID] {
		out[k] = v
	}
	return out, nil
}

// oracleCall is what the fake AI service saw on POST /internal/ai/test-oracle.
type oracleCall struct {
	body      string
	requestID string
	apiKey    string
}

func (e *orchTestEnv) serveTestOracle(w http.ResponseWriter, r *http.Request) {
	e.aiOracleCnt.Add(1)
	raw, _ := io.ReadAll(r.Body)
	e.aiOracleSeen.Store(&oracleCall{
		body: string(raw), requestID: r.Header.Get("X-Request-ID"), apiKey: r.Header.Get("X-Internal-API-Key"),
	})
	var req service.AITestOracleRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.Problem.StatementMD == "" {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if d := time.Duration(e.aiOracleDelay.Load()); d > 0 {
		select {
		case <-time.After(d):
		case <-r.Context().Done():
			return
		}
	}
	if code := e.aiOracleStatus.Load(); code != 0 {
		w.WriteHeader(int(code))
		return
	}
	if custom := e.aiOracleResp.Load(); custom != nil {
		handler.WriteJSON(w, http.StatusOK, custom)
		return
	}
	handler.WriteJSON(w, http.StatusOK, service.AITestOracleResponse{
		ValidatorPy:  "import sys\nsys.exit(0)\n",
		SmallMaxN:    8,
		Approach:     "try every subset",
		BruteCPP:     "#include <iostream>\nint main(){return 0;}\n",
		OutputKind:   "exact",
		ModelVersion: "mock-oracle",
	})
}

// generateAndReadVerifyJob posts a generate request, waits for the background job and returns the verify job.
func generateAndReadVerifyJob(t *testing.T, env *orchTestEnv) (string, gwredis.VerifyJobMessage) {
	t.Helper()
	rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
		"tags": []string{"dp"}, "difficulty": 1600, "time_limit_ms": 2000, "memory_limit_mb": 256,
	}, map[string]string{"Authorization": "Bearer " + env.teacherJWT, "X-Request-ID": "req-oracle-1"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	var accepted service.AcceptedJobResult
	_ = json.Unmarshal(rec.Body.Bytes(), &accepted)
	env.orch.WaitBackgroundJobs()

	entries, err := env.redisClient.XRange(context.Background(), gwredis.StreamVerifyJobs, "-", "+").Result()
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected a verify_jobs entry, got %d (%v)", len(entries), err)
	}
	var msg gwredis.VerifyJobMessage
	if err := json.Unmarshal([]byte(entries[len(entries)-1].Values[gwredis.PayloadField].(string)), &msg); err != nil {
		t.Fatalf("decode verify job: %v", err)
	}
	return accepted.JobID, msg
}

func TestOracleDisabledByDefault(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	_, msg := generateAndReadVerifyJob(t, env)
	if msg.Oracle != nil || env.aiOracleCnt.Load() != 0 {
		t.Fatalf("oracle must stay off unless enabled: oracle=%v calls=%d", msg.Oracle, env.aiOracleCnt.Load())
	}
}

func TestOracleAttachedToVerifyJob(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 2*time.Second)
	jobID, msg := generateAndReadVerifyJob(t, env)
	if env.aiOracleCnt.Load() != 1 || msg.Oracle == nil || msg.Oracle.OutputKind != "exact" ||
		msg.Oracle.SmallMaxN != 8 || msg.Oracle.BruteCPP == "" || msg.Attempt != 0 {
		t.Fatalf("expected oracle in verify job: %+v", msg)
	}
	payload, err := env.store.GetJobPayload(context.Background(), jobID)
	if err != nil || payload["oracle"] == nil || payload["ai_request"] == nil {
		t.Fatalf("expected oracle and ai_request kept in job payload: %v %v", payload, err)
	}
}

func TestOracleFailureDoesNotBlockGeneration(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 2*time.Second)
	env.aiOracleStatus.Store(http.StatusBadGateway)
	jobID, msg := generateAndReadVerifyJob(t, env)
	if env.aiOracleCnt.Load() != 1 || msg.Oracle != nil || msg.JobID != jobID {
		t.Fatalf("a failed oracle call must still publish the verify job without oracle: %+v", msg)
	}
}

// A shutdown while test-oracle runs fails the job before anything is saved: no VERIFYING problem
// is left without a verify job.
func TestOracleShutdownBeforeProblemIsSaved(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 30*time.Second)
	env.aiOracleDelay.Store(int64(30 * time.Second))
	rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
		"tags": []string{"dp"}, "difficulty": 1600,
	}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	var accepted service.AcceptedJobResult
	_ = json.Unmarshal(rec.Body.Bytes(), &accepted)
	deadline := time.Now().Add(5 * time.Second)
	for env.aiOracleCnt.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("test-oracle was never called")
		}
		time.Sleep(5 * time.Millisecond)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := env.orch.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	job, _ := env.store.GetJobByID(context.Background(), accepted.JobID)
	if job == nil || job.Status != "FAILED" || job.ErrorCode == nil || *job.ErrorCode != "GATEWAY_SHUTDOWN" || job.ResourceID != nil {
		t.Fatalf("expected GATEWAY_SHUTDOWN with no problem attached, got %+v", job)
	}
	if n, _ := env.redisClient.XLen(context.Background(), gwredis.StreamVerifyJobs).Result(); n != 0 {
		t.Fatalf("no verify job may be published on shutdown, got %d", n)
	}
}

// The oracle request carries the statement only (never the generator or the reference) and the
// same request id and internal key as generate-problem.
func TestOracleRequestBodyAndHeaders(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 2*time.Second)
	generateAndReadVerifyJob(t, env)
	seen := env.aiOracleSeen.Load()
	if seen == nil {
		t.Fatal("test-oracle was not called")
	}
	for _, key := range []string{"generator_code", "reference_solution_cpp"} {
		if strings.Contains(seen.body, key) {
			t.Errorf("test-oracle body must not contain %s: %s", key, seen.body)
		}
	}
	if seen.requestID != "req-oracle-1" || seen.apiKey != "test-internal-key" {
		t.Errorf("headers not forwarded: request_id=%q api_key_set=%v", seen.requestID, seen.apiKey != "")
	}
}

// A test-oracle call slower than its timeout is dropped: verify still goes out, without an oracle.
func TestOracleTimeoutPublishesWithoutOracle(t *testing.T) {
	env := newOrchTestEnv(t, 0)
	env.orch.WithOracle(true, 150*time.Millisecond)
	env.aiOracleDelay.Store(int64(10 * time.Second))
	start := time.Now()
	jobID, msg := generateAndReadVerifyJob(t, env)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("generation waited %v for a 150ms oracle timeout", elapsed)
	}
	if env.aiOracleCnt.Load() != 1 || msg.Oracle != nil || msg.JobID != jobID {
		t.Fatalf("expected verify job without oracle: %+v", msg)
	}
	payload, err := env.store.GetJobPayload(context.Background(), jobID)
	if err != nil || payload["oracle"] != nil || payload["ai_request"] == nil {
		t.Fatalf("expected ai_request but no oracle in job payload: %v %v", payload, err)
	}
}

// HTTP 200 with an oracle the judge would reject: verify goes out without it, ai_request is kept.
func TestOracleUnusableResponse(t *testing.T) {
	for name, resp := range map[string]service.AITestOracleResponse{
		"small_max_n too big": {ValidatorPy: "v", SmallMaxN: 1001, OutputKind: "exact", BruteCPP: "b"},
		"exact without brute": {ValidatorPy: "v", SmallMaxN: 8, OutputKind: "exact", ValidPy: "c"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newOrchTestEnv(t, 0)
			env.orch.WithOracle(true, 2*time.Second)
			env.aiOracleResp.Store(&resp)
			jobID, msg := generateAndReadVerifyJob(t, env)
			if env.aiOracleCnt.Load() != 1 || msg.Oracle != nil {
				t.Fatalf("expected verify job without oracle: %+v", msg)
			}
			payload, err := env.store.GetJobPayload(context.Background(), jobID)
			if err != nil || payload["oracle"] != nil || payload["ai_request"] == nil {
				t.Fatalf("expected ai_request but no oracle in job payload: %v %v", payload, err)
			}
		})
	}
}
