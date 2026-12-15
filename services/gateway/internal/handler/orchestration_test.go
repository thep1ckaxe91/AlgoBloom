package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/auth"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/handler"
	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

type memoryOrchStore struct {
	*memoryQueryStore
	mu              sync.RWMutex
	internalProbs   map[string]*repo.ProblemForJudging
	submissionHash  map[string]string
	jobs            map[string]*repo.Job
	aiCache         map[string]repo.AICacheEntry
	aiCacheInsertOp atomic.Int32
	payloads        map[string]map[string]any
	problemCode     map[string][2]string
}

func newMemoryOrchStore(base *memoryQueryStore) *memoryOrchStore {
	internalProbs := make(map[string]*repo.ProblemForJudging, len(base.problems))
	for id, p := range base.problems {
		internalProbs[id] = &repo.ProblemForJudging{
			ID:               p.ID,
			Title:            p.Title,
			TargetComplexity: p.TargetComplexity,
			TimeLimitMS:      p.TimeLimitMS,
			MemoryLimitMB:    p.MemoryLimitMB,
			StoragePath:      "/data/problems/" + id,
			Status:           p.Status,
			SubtaskTiers:     p.SubtaskTiers,
		}
	}
	return &memoryOrchStore{
		memoryQueryStore: base,
		internalProbs:    internalProbs,
		submissionHash:   make(map[string]string),
		jobs:             make(map[string]*repo.Job),
		aiCache:          make(map[string]repo.AICacheEntry),
	}
}

func (m *memoryOrchStore) ResolveTagsBySlugs(_ context.Context, slugs []string) ([]repo.Tag, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	want := make(map[string]struct{}, len(slugs))
	for _, s := range slugs {
		want[s] = struct{}{}
	}
	var out []repo.Tag
	for _, t := range m.tags {
		if _, ok := want[t.Slug]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memoryOrchStore) CreatePendingProblemGenerateJob(_ context.Context, requestedBy string, _ map[string]any) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	jobID := uuid.NewString()
	now := time.Now().UTC()
	resType := "PROBLEM"
	m.jobs[jobID] = &repo.Job{
		ID: jobID, Type: "PROBLEM_GENERATE", Status: "PENDING", RequestedBy: requestedBy,
		ResourceType: &resType, ResourceID: nil, CreatedAt: now, UpdatedAt: now,
	}
	return jobID, nil
}

func (m *memoryOrchStore) MarkJobRunning(_ context.Context, jobID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if j, ok := m.jobs[jobID]; ok && j.Status == "PENDING" {
		j.Status = "RUNNING"
		j.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (m *memoryOrchStore) CreateGeneratedProblemForJob(_ context.Context, jobID string, params repo.CreateGeneratedProblemParams) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[jobID]
	if !ok {
		return "", repo.ErrNotFound
	}
	if j.Status == "COMPLETED" || j.Status == "FAILED" {
		return "", context.Canceled
	}

	problemID := uuid.NewString()
	now := time.Now().UTC()

	var resolvedTags []repo.Tag
	for _, tid := range params.TagIDs {
		for _, t := range m.tags {
			if t.ID == tid {
				resolvedTags = append(resolvedTags, t)
			}
		}
	}

	m.problems[problemID] = &repo.ProblemDetail{
		ProblemSummary: repo.ProblemSummary{
			ID: problemID, Slug: params.Slug, Title: params.Title,
			Difficulty: params.Difficulty, TimeLimitMS: params.TimeLimitMS,
			MemoryLimitMB: params.MemoryLimitMB, TargetComplexity: params.TargetComplexity,
			Status: "VERIFYING", Tags: resolvedTags, CreatedAt: now,
		},
		StatementMD: params.StatementMD, InputFormatMD: params.InputFormatMD,
		OutputFormatMD: params.OutputFormatMD, ConstraintsMD: params.ConstraintsMD,
		SampleCases: params.SampleCases, SubtaskTiers: params.SubtaskTiers,
		CreatedBy: params.CreatedBy, Version: 1, UpdatedAt: now,
	}
	m.internalProbs[problemID] = &repo.ProblemForJudging{
		ID: problemID, Title: params.Title, TargetComplexity: params.TargetComplexity,
		TimeLimitMS: params.TimeLimitMS, MemoryLimitMB: params.MemoryLimitMB,
		StoragePath: "/data/problems/" + problemID, Status: "VERIFYING",
		SubtaskTiers: params.SubtaskTiers,
	}
	resType := "PROBLEM"
	resID := problemID
	j.ResourceType = &resType
	j.ResourceID = &resID
	j.UpdatedAt = now
	return problemID, m.mergePayloadLocked(jobID, params.JobPayload)
}

func (m *memoryOrchStore) GetProblemForJudging(_ context.Context, problemID string) (*repo.ProblemForJudging, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p, ok := m.internalProbs[problemID]
	if !ok {
		return nil, repo.ErrNotFound
	}
	cp := *p
	return &cp, nil
}

func (m *memoryOrchStore) CreateSubmissionAndJob(_ context.Context, params repo.CreateSubmissionAndJobParams) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	subID := uuid.NewString()
	jobID := uuid.NewString()
	now := time.Now().UTC()

	m.submissions[subID] = &repo.SubmissionDetail{
		SubmissionSummary: repo.SubmissionSummary{
			ID: subID, ProblemID: params.ProblemID, StudentID: params.StudentID,
			Language: params.Language, Status: "PENDING", Score: 0, CreatedAt: now,
		},
		SourceCode: params.SourceCode, SubtaskTimings: []repo.SubtaskTiming{}, Version: 1,
	}
	m.submissionHash[subID] = params.SourceCodeSHA256

	resType := "SUBMISSION"
	resID := subID
	m.jobs[jobID] = &repo.Job{
		ID: jobID, Type: "SUBMISSION_JUDGE", Status: "PENDING", RequestedBy: params.StudentID,
		ResourceType: &resType, ResourceID: &resID, CreatedAt: now, UpdatedAt: now,
	}
	return subID, jobID, nil
}

func (m *memoryOrchStore) GetJobByID(_ context.Context, jobID string) (*repo.Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	j, ok := m.jobs[jobID]
	if !ok {
		return nil, repo.ErrNotFound
	}
	cp := *j
	return &cp, nil
}

func (m *memoryOrchStore) MarkJobFailed(_ context.Context, jobID, errorCode, errorMessage string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if j, ok := m.jobs[jobID]; ok && j.Status != "COMPLETED" && j.Status != "FAILED" {
		now := time.Now().UTC()
		j.Status = "FAILED"
		j.ErrorCode = &errorCode
		j.ErrorMessage = &errorMessage
		j.UpdatedAt = now
		j.CompletedAt = &now
	}
	return nil
}

func (m *memoryOrchStore) MarkProblemAndJobFailed(_ context.Context, jobID, problemID, errorCode, errorMessage string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	if j, ok := m.jobs[jobID]; ok && j.Status != "COMPLETED" && j.Status != "FAILED" {
		j.Status = "FAILED"
		j.ErrorCode = &errorCode
		j.ErrorMessage = &errorMessage
		j.UpdatedAt = now
		j.CompletedAt = &now
	}
	if p, ok := m.problems[problemID]; ok && p.Status == "VERIFYING" {
		p.Status = "FAILED"
		p.Version++
		p.UpdatedAt = now
	}
	if ip, ok := m.internalProbs[problemID]; ok && ip.Status == "VERIFYING" {
		ip.Status = "FAILED"
	}
	return nil
}

func (m *memoryOrchStore) ApplyVerifyResult(_ context.Context, params repo.ApplyVerifyResultParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[params.JobID]
	if !ok || j.Status == "COMPLETED" || j.Status == "FAILED" {
		return nil
	}
	if j.Type != "PROBLEM_GENERATE" || j.ResourceType == nil || *j.ResourceType != "PROBLEM" ||
		j.ResourceID == nil || !strings.EqualFold(*j.ResourceID, params.ProblemID) {
		return nil
	}
	p, exists := m.problems[params.ProblemID]
	if !exists {
		return nil
	}
	status := "FAILED"
	jobStatus := "FAILED"
	if params.Verified {
		status = "PUBLISHED"
		jobStatus = "COMPLETED"
		if params.NeedsReview {
			status = "PENDING_REVIEW"
		}
	}
	p.Status = status
	p.Version++
	p.UpdatedAt = params.CompletedAt
	if ip, ipExists := m.internalProbs[params.ProblemID]; ipExists {
		ip.Status = status
		if params.StoragePath != "" {
			ip.StoragePath = params.StoragePath
		}
	}
	j.Status = jobStatus
	j.Result = params.Result
	j.ErrorCode = params.ErrorCode
	j.ErrorMessage = params.ErrorMessage
	j.UpdatedAt = params.CompletedAt
	j.CompletedAt = &params.CompletedAt
	return nil
}

func (m *memoryOrchStore) ApplyJudgeResult(_ context.Context, params repo.ApplyJudgeResultParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[params.JobID]
	if !ok || j.Status == "COMPLETED" || j.Status == "FAILED" {
		return nil
	}
	if j.Type != "SUBMISSION_JUDGE" || j.ResourceType == nil || *j.ResourceType != "SUBMISSION" ||
		j.ResourceID == nil || !strings.EqualFold(*j.ResourceID, params.SubmissionID) || strings.TrimSpace(params.ProblemID) == "" {
		return nil
	}
	sub, exists := m.submissions[params.SubmissionID]
	if !exists || !strings.EqualFold(sub.ProblemID, params.ProblemID) {
		return nil
	}
	sub.Status = params.Status
	sub.Score = params.Score
	maxT := params.MaxTimeMS
	maxM := params.MaxMemoryKB
	sub.MaxTimeMS = &maxT
	sub.MaxMemoryKB = &maxM
	sub.SubtaskTimings = params.SubtaskTimings
	sub.CompilerOutput = params.CompilerOutput
	sub.Version++
	judgedAt := params.CompletedAt
	sub.JudgedAt = &judgedAt
	j.Status = "COMPLETED"
	j.Result = params.Result
	j.UpdatedAt = params.CompletedAt
	j.CompletedAt = &params.CompletedAt
	return nil
}

func (m *memoryOrchStore) GetSubmissionForAnalysis(_ context.Context, submissionID string) (*repo.SubmissionForAnalysis, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sub, ok := m.submissions[submissionID]
	if !ok {
		return nil, repo.ErrNotFound
	}
	return &repo.SubmissionForAnalysis{
		SubmissionDetail: *sub,
		SourceCodeSHA256: m.submissionHash[submissionID],
	}, nil
}

func (m *memoryOrchStore) GetAICache(_ context.Context, problemID, sha256Hex string) (*repo.AICacheEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	entry, ok := m.aiCache[problemID+":"+sha256Hex]
	if !ok {
		return nil, repo.ErrNotFound
	}
	cp := entry
	return &cp, nil
}

func (m *memoryOrchStore) InsertAICache(_ context.Context, entry repo.AICacheEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.aiCacheInsertOp.Add(1)
	key := entry.ProblemID + ":" + entry.SourceCodeSHA256
	existing, exists := m.aiCache[key]
	if !exists {
		m.aiCache[key] = entry
		return nil
	}
	isExistingMock := strings.HasPrefix(strings.ToLower(strings.TrimSpace(existing.ModelVersion)), "mock-")
	isNewMock := strings.HasPrefix(strings.ToLower(strings.TrimSpace(entry.ModelVersion)), "mock-")
	if isExistingMock && !isNewMock {
		m.aiCache[key] = entry
	}
	return nil
}

type orchTestEnv struct {
	*queryTestEnv
	mr             *miniredis.Miniredis
	aiServer       *httptest.Server
	store          *memoryOrchStore
	redisClient    *goredis.Client
	orch           *service.Orchestrator
	aiGenerateCnt  atomic.Int32
	aiAnalyzeCnt   atomic.Int32
	aiDelay        time.Duration
	aiReturn429    atomic.Bool
	aiCustomMu     sync.Mutex
	aiCustomResp   *aiCustomHTTPResp
	aiGateStarted  chan struct{}
	aiGateRelease  chan struct{}
	lastInternalAK atomic.Value
	lastRequestID  atomic.Value
	lastGenReq     atomic.Value
	lastAnalyzeReq atomic.Value
	aiOracleCnt    atomic.Int32
	aiOracleStatus atomic.Int32
	aiOracleDelay  atomic.Int64 // nanoseconds the fake test-oracle waits before answering
	aiOracleResp   atomic.Pointer[service.AITestOracleResponse]
	aiOracleSeen   atomic.Pointer[oracleCall]
}

type aiCustomHTTPResp struct {
	statusCode int
	retryAfter string
	body       string
}

func (e *orchTestEnv) setCustomAIResponse(statusCode int, retryAfter, body string) {
	e.aiCustomMu.Lock()
	defer e.aiCustomMu.Unlock()
	if statusCode == 0 {
		e.aiCustomResp = nil
		return
	}
	e.aiCustomResp = &aiCustomHTTPResp{
		statusCode: statusCode,
		retryAfter: retryAfter,
		body:       body,
	}
}

func (e *orchTestEnv) getCustomAIResponse() *aiCustomHTTPResp {
	e.aiCustomMu.Lock()
	defer e.aiCustomMu.Unlock()
	return e.aiCustomResp
}

func (e *orchTestEnv) setAIGate(started, release chan struct{}) {
	e.aiCustomMu.Lock()
	defer e.aiCustomMu.Unlock()
	e.aiGateStarted = started
	e.aiGateRelease = release
}

func (e *orchTestEnv) getAIGate() (chan struct{}, chan struct{}) {
	e.aiCustomMu.Lock()
	defer e.aiCustomMu.Unlock()
	return e.aiGateStarted, e.aiGateRelease
}

func newOrchTestEnv(t *testing.T, aiDelay time.Duration) *orchTestEnv {
	t.Helper()

	qEnv := newQueryTestEnv(t)

	mr := miniredis.RunT(t)
	redisClient := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })
	broker := gwredis.NewStreamBroker(redisClient)
	if err := broker.EnsureConsumerGroups(context.Background()); err != nil {
		t.Fatalf("EnsureConsumerGroups: %v", err)
	}

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	tokens, _ := auth.NewTokenManager("test-orch-secret", time.Hour, 604800*time.Second)
	tokens.SetClock(func() time.Time { return now })

	dpTag := repo.Tag{ID: "22222222-2222-4222-8222-222222222201", Slug: "dp", Name: "Dynamic Programming", Category: "ALGORITHM"}
	bsTag := repo.Tag{ID: "22222222-2222-4222-8222-222222222202", Slug: "binary-search", Name: "Binary Search", Category: "TECHNIQUE"}

	baseStore := &memoryQueryStore{
		users: map[string]*repo.User{
			qEnv.teacherID: {ID: qEnv.teacherID, Email: "teacher@algobloom.edu.vn", FullName: "Tran Thi Lan", Role: "TEACHER"},
			qEnv.studentID: {ID: qEnv.studentID, Email: "student@algobloom.edu.vn", FullName: "Nguyen Van Minh", Role: "STUDENT"},
			qEnv.otherID:   {ID: qEnv.otherID, Email: "other@algobloom.edu.vn", FullName: "Le Thi B", Role: "STUDENT"},
		},
		tags: []repo.Tag{dpTag, bsTag},
		problems: map[string]*repo.ProblemDetail{
			qEnv.problem1ID: {
				ProblemSummary: repo.ProblemSummary{
					ID: qEnv.problem1ID, Slug: "longest-increasing-energy-chain", Title: "Longest Increasing Energy Chain",
					Difficulty: 1600, TimeLimitMS: 2000, MemoryLimitMB: 256, TargetComplexity: "O(N log N)",
					Status: "PUBLISHED", Tags: []repo.Tag{dpTag, bsTag}, CreatedAt: now,
				},
				StatementMD: "Stmt", InputFormatMD: "In", OutputFormatMD: "Out", ConstraintsMD: "Con",
				SampleCases: []repo.SampleCase{{Input: "1\n1", Output: "1"}},
				SubtaskTiers: []repo.SubtaskTier{
					{Tier: 1, MaxN: 100, Points: 25, TimeLimitMS: 2000},
					{Tier: 2, MaxN: 1000, Points: 25, TimeLimitMS: 2000},
					{Tier: 3, MaxN: 10000, Points: 25, TimeLimitMS: 2000},
					{Tier: 4, MaxN: 100000, Points: 25, TimeLimitMS: 2000},
				},
				CreatedBy: qEnv.teacherID, Version: 1, UpdatedAt: now,
			},
		},
		submissions: make(map[string]*repo.SubmissionDetail),
	}
	orchStore := newMemoryOrchStore(baseStore)

	env := &orchTestEnv{
		queryTestEnv: qEnv,
		mr:           mr,
		store:        orchStore,
		redisClient:  redisClient,
		aiDelay:      aiDelay,
	}

	aiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.lastInternalAK.Store(r.Header.Get("X-Internal-API-Key"))
		env.lastRequestID.Store(r.Header.Get("X-Request-ID"))
		if r.Header.Get("X-Internal-API-Key") != "test-internal-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if started, release := env.getAIGate(); started != nil && release != nil {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if custom := env.getCustomAIResponse(); custom != nil {
			if custom.retryAfter != "" {
				w.Header().Set("Retry-After", custom.retryAfter)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(custom.statusCode)
			_, _ = w.Write([]byte(custom.body))
			return
		}
		if env.aiReturn429.Load() {
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if env.aiDelay > 0 {
			select {
			case <-time.After(env.aiDelay):
			case <-r.Context().Done():
				return
			}
		}

		switch r.URL.Path {
		case "/internal/ai/generate-problem":
			var genReq service.AIGenerateProblemRequest
			if err := json.NewDecoder(r.Body).Decode(&genReq); err == nil {
				env.lastGenReq.Store(genReq)
			}
			env.aiGenerateCnt.Add(1)
			handler.WriteJSON(w, http.StatusOK, service.AIGenerateProblemResponse{
				Slug:             "generated-dp-problem",
				Title:            "Generated DP Problem",
				StatementMD:      "Long enough problem statement for schema validation.",
				InputFormatMD:    "First line N",
				OutputFormatMD:   "Single int",
				ConstraintsMD:    "1 <= N <= 10^5",
				TargetComplexity: "O(N log N)",
				SampleCases:      []repo.SampleCase{{Input: "1\n1", Output: "1"}},
				SubtaskTiers: []repo.SubtaskTier{
					{Tier: 1, MaxN: 100, Points: 25, TimeLimitMS: 2000},
					{Tier: 2, MaxN: 1000, Points: 25, TimeLimitMS: 2000},
					{Tier: 3, MaxN: 10000, Points: 25, TimeLimitMS: 2000},
					{Tier: 4, MaxN: 100000, Points: 25, TimeLimitMS: 2000},
				},
				GeneratorCode:        "import sys\nprint(sys.argv[1])\n",
				ReferenceSolutionCPP: "#include <iostream>\nint main(){return 0;}\n",
				ModelVersion:         "gemini-3.8-flash",
			})
		case "/internal/ai/test-oracle":
			env.serveTestOracle(w, r)
		case "/internal/ai/analyze-complexity":
			var anReq service.AIAnalyzeComplexityRequest
			if err := json.NewDecoder(r.Body).Decode(&anReq); err == nil {
				env.lastAnalyzeReq.Store(anReq)
			}
			env.aiAnalyzeCnt.Add(1)
			handler.WriteJSON(w, http.StatusOK, service.AIAnalyzeComplexityResponse{
				DetectedComplexity: "O(N^2)",
				TargetComplexity:   "O(N log N)",
				BottleneckSummary:  "Nested loop over i and j causes quadratic growth at N=10,000.",
				SocraticHint:       "Maintain minimum ending tails so binary search can locate the position in O(log N).",
				GuidingQuestions:   []string{"Why is tails monotonic?", "Which binary search enforces strict increase?"},
				ModelVersion:       "gemini-3.8-flash",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(aiServer.Close)
	env.aiServer = aiServer

	aiClient := service.NewHTTPAIClient(aiServer.URL, "test-internal-key", 5*time.Second, 5*time.Second)
	orch := service.NewOrchestrator(orchStore).
		WithOrchestration(orchStore, broker, aiClient).
		WithAITimeouts(5*time.Second, 5*time.Second)
	orch.SetClock(func() time.Time { return now })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = orch.Shutdown(ctx)
	})
	env.orch = orch

	h := handler.NewAPIHandler(newMemoryUserRepo(), tokens, auth.NewRedisRefreshStore(redisClient), orch)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	teacherPair, _ := tokens.IssueTokenPair(qEnv.teacherID, auth.RoleTeacher, "")
	studentPair, _ := tokens.IssueTokenPair(qEnv.studentID, auth.RoleStudent, "")
	otherPair, _ := tokens.IssueTokenPair(qEnv.otherID, auth.RoleStudent, "")

	env.router = handler.RequestIDMiddleware(handler.CORSMiddleware("*")(mux))
	env.teacherJWT = teacherPair.AccessToken
	env.studentJWT = studentPair.AccessToken
	env.otherJWT = otherPair.AccessToken
	return env
}

func TestGenerateProblemAndVerifyResultConsumer(t *testing.T) {
	env := newOrchTestEnv(t, 0)

	// Invalid difficulty -> 422 VALIDATION_ERROR.
	badRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
		"tags":       []string{"dp"},
		"difficulty": 9999,
	}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
	assertErrorEnvelope(t, badRec, http.StatusUnprocessableEntity, handler.ErrCodeValidationError)

	// Gate AI response to prove 202 returns immediately while background AI generation is RUNNING.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	env.setAIGate(started, release)

	rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
		"tags":            []string{"dp", "binary-search"},
		"difficulty":      1600,
		"time_limit_ms":   2000,
		"memory_limit_mb": 256,
	}, map[string]string{
		"Authorization": "Bearer " + env.teacherJWT,
		"X-Request-ID":  "req-gen-trace-1",
	})
	if rec.Code != http.StatusAccepted {
		close(release)
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}

	var accepted service.AcceptedJobResult
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil {
		close(release)
		t.Fatalf("unmarshal 202: %v", err)
	}
	if accepted.Type != "PROBLEM_GENERATE" || accepted.Status != "PENDING" || accepted.PollURL != "/api/v1/jobs/"+accepted.JobID {
		close(release)
		t.Fatalf("unexpected accepted payload: %+v", accepted)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("timed out waiting for background AI generate call to start")
	}

	// While AI is still running, job exists with status RUNNING and resource_id == nil.
	runningRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+accepted.JobID, nil, map[string]string{
		"Authorization": "Bearer " + env.teacherJWT,
	})
	if runningRec.Code != http.StatusOK {
		close(release)
		t.Fatalf("expected 200 on running job poll, got %d", runningRec.Code)
	}
	var runningJob struct {
		Status     string  `json:"status"`
		ResourceID *string `json:"resource_id"`
	}
	_ = json.Unmarshal(runningRec.Body.Bytes(), &runningJob)
	if runningJob.Status != "RUNNING" || runningJob.ResourceID != nil {
		close(release)
		t.Fatalf("expected RUNNING job with nil resource_id while AI is in-flight, got %+v", runningJob)
	}

	// Release AI and wait for background persistence + XADD verify_jobs.
	close(release)
	env.orch.WaitBackgroundJobs()
	env.setAIGate(nil, nil)

	if env.lastInternalAK.Load() != "test-internal-key" {
		t.Fatalf("expected X-Internal-API-Key header, got %v", env.lastInternalAK.Load())
	}
	if env.lastRequestID.Load() != "req-gen-trace-1" {
		t.Fatalf("expected X-Request-ID propagated to AI service, got %v", env.lastRequestID.Load())
	}

	// Confirm verify_jobs Redis stream entry.
	entries, err := env.redisClient.XRange(context.Background(), gwredis.StreamVerifyJobs, "-", "+").Result()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 verify_jobs stream entry, got len=%d err=%v", len(entries), err)
	}
	var verifyJob gwredis.VerifyJobMessage
	_ = json.Unmarshal([]byte(entries[0].Values[gwredis.PayloadField].(string)), &verifyJob)
	if verifyJob.JobID != accepted.JobID {
		t.Fatalf("verify_jobs job_id mismatch: %s vs %s", verifyJob.JobID, accepted.JobID)
	}

	// Simulate verify_results processed by consumer -> problem PUBLISHED + job COMPLETED.
	if err := env.orch.HandleVerifyResult(context.Background(), gwredis.VerifyResultMessage{
		JobID:       accepted.JobID,
		ProblemID:   verifyJob.ProblemID,
		Verified:    true,
		StoragePath: "/data/problems/" + verifyJob.ProblemID,
		SubtaskBenchmarks: []gwredis.SubtaskBenchmarkPayload{
			{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 2, MemoryKB: 3000, TestCount: 5},
		},
		CompletedAt: "2026-12-01T15:01:00Z",
	}); err != nil {
		t.Fatalf("HandleVerifyResult: %v", err)
	}

	jobRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+accepted.JobID, nil, map[string]string{
		"Authorization": "Bearer " + env.teacherJWT,
	})
	if jobRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /jobs/{id}, got %d", jobRec.Code)
	}
	var jobBody struct {
		Status       string  `json:"status"`
		ResourceType *string `json:"resource_type"`
		ResourceID   *string `json:"resource_id"`
	}
	_ = json.Unmarshal(jobRec.Body.Bytes(), &jobBody)
	if jobBody.Status != "COMPLETED" || jobBody.ResourceID == nil || *jobBody.ResourceID != verifyJob.ProblemID {
		t.Fatalf("unexpected job state after verify_results: %+v", jobBody)
	}

	// Other student cannot poll teacher's job -> 403.
	assertErrorEnvelope(t,
		doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+accepted.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		}),
		http.StatusForbidden, handler.ErrCodeForbidden,
	)
}

func TestGenerateProblemBackgroundFailuresAndConcurrency(t *testing.T) {
	t.Run("UNSATISFIABLE_REQUEST marks job FAILED", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		env.setCustomAIResponse(http.StatusUnprocessableEntity, "", `{"error":{"code":"UNSATISFIABLE_REQUEST","message":"Cannot fit constraints","details":[],"request_id":"ai-1","retryable":false}}`)

		rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
		}
		var accepted service.AcceptedJobResult
		_ = json.Unmarshal(rec.Body.Bytes(), &accepted)

		env.orch.WaitBackgroundJobs()

		jobRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+accepted.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		var jobBody struct {
			Status       string  `json:"status"`
			ResourceID   *string `json:"resource_id"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(jobRec.Body.Bytes(), &jobBody)
		if jobBody.Status != "FAILED" || jobBody.ResourceID != nil || jobBody.ErrorCode == nil || *jobBody.ErrorCode != "UNSATISFIABLE_REQUEST" {
			t.Fatalf("unexpected job failure state: %+v", jobBody)
		}
		entries, _ := env.redisClient.XRange(context.Background(), gwredis.StreamVerifyJobs, "-", "+").Result()
		if len(entries) != 0 {
			t.Fatalf("expected 0 verify_jobs entries on AI failure, got %d", len(entries))
		}
	})

	t.Run("UPSTREAM_TIMEOUT and 503 UPSTREAM_RATE_LIMITED mark job FAILED", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		env.setCustomAIResponse(http.StatusGatewayTimeout, "", `{"error":{"code":"UPSTREAM_TIMEOUT","message":"Deadline exceeded","details":[],"request_id":"ai-2","retryable":true}}`)

		rec1 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec1.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d", rec1.Code)
		}
		var acc1 service.AcceptedJobResult
		_ = json.Unmarshal(rec1.Body.Bytes(), &acc1)
		env.orch.WaitBackgroundJobs()

		job1, _ := env.store.GetJobByID(context.Background(), acc1.JobID)
		if job1.Status != "FAILED" || job1.ErrorCode == nil || *job1.ErrorCode != "UPSTREAM_TIMEOUT" {
			t.Fatalf("expected UPSTREAM_TIMEOUT job failure, got %+v", job1)
		}

		env.setCustomAIResponse(http.StatusServiceUnavailable, "12", `{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Provider 429 persisted","details":[],"request_id":"ai-3","retryable":true}}`)
		rec2 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec2.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d", rec2.Code)
		}
		var acc2 service.AcceptedJobResult
		_ = json.Unmarshal(rec2.Body.Bytes(), &acc2)
		env.orch.WaitBackgroundJobs()

		job2, _ := env.store.GetJobByID(context.Background(), acc2.JobID)
		if job2.Status != "FAILED" || job2.ErrorCode == nil || *job2.ErrorCode != "UPSTREAM_RATE_LIMITED" {
			t.Fatalf("expected UPSTREAM_RATE_LIMITED job failure, got %+v", job2)
		}
	})

	t.Run("Semaphore saturation returns 429 RATE_LIMITED", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		env.orch.WithMaxConcurrentGenerations(1)

		started := make(chan struct{}, 1)
		release := make(chan struct{})
		env.setAIGate(started, release)

		rec1 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec1.Code != http.StatusAccepted {
			close(release)
			t.Fatalf("expected first request 202, got %d", rec1.Code)
		}
		<-started

		rec2 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		assertErrorEnvelope(t, rec2, http.StatusTooManyRequests, handler.ErrCodeRateLimited)

		close(release)
		env.orch.WaitBackgroundJobs()
	})

	t.Run("Graceful shutdown marks in-flight job FAILED with GATEWAY_SHUTDOWN", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		defer close(release)
		env.setAIGate(started, release)

		rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d", rec.Code)
		}
		var accepted service.AcceptedJobResult
		_ = json.Unmarshal(rec.Body.Bytes(), &accepted)
		<-started

		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := env.orch.Shutdown(shutCtx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}

		job, _ := env.store.GetJobByID(context.Background(), accepted.JobID)
		if job.Status != "FAILED" || job.ErrorCode == nil || *job.ErrorCode != "GATEWAY_SHUTDOWN" {
			t.Fatalf("expected GATEWAY_SHUTDOWN job failure, got %+v", job)
		}
	})

	t.Run("Broker enqueue failure marks both job and VERIFYING problem FAILED", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		env.setAIGate(started, release)

		rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if rec.Code != http.StatusAccepted {
			close(release)
			t.Fatalf("expected 202, got %d", rec.Code)
		}
		var accepted service.AcceptedJobResult
		_ = json.Unmarshal(rec.Body.Bytes(), &accepted)
		<-started

		// Simulate Redis broker outage before XADD verify_jobs.
		env.mr.Close()
		close(release)
		env.orch.WaitBackgroundJobs()

		job, _ := env.store.GetJobByID(context.Background(), accepted.JobID)
		if job.Status != "FAILED" || job.ErrorCode == nil || *job.ErrorCode != "BROKER_ENQUEUE_FAILED" || job.ResourceID == nil {
			t.Fatalf("expected BROKER_ENQUEUE_FAILED with attached resource_id, got %+v", job)
		}
		prob, _ := env.store.GetProblemForJudging(context.Background(), *job.ResourceID)
		if prob.Status != "FAILED" {
			t.Fatalf("expected VERIFYING problem marked FAILED on XADD failure, got %s", prob.Status)
		}
	})
}

func TestAnalyze_CanonicalCacheHit_Singleflight_AndCEGate(t *testing.T) {
	// Configure 80ms AI delay so concurrent requests visibly overlap inside singleflight.
	env := newOrchTestEnv(t, 80*time.Millisecond)

	// 1) CE Gate: Submission with status == CE must return 422 VALIDATION_ERROR and 0 AI calls.
	ceSubID := uuid.NewString()
	env.store.submissions[ceSubID] = &repo.SubmissionDetail{
		SubmissionSummary: repo.SubmissionSummary{
			ID: ceSubID, ProblemID: env.problem1ID, StudentID: env.studentID,
			Language: "cpp20", Status: "CE", Score: 0, CreatedAt: time.Now().UTC(),
		},
		SourceCode: "int main() { broken", SubtaskTimings: []repo.SubtaskTiming{}, Version: 1,
	}
	ceRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+ceSubID+"/analyze", nil, map[string]string{
		"Authorization": "Bearer " + env.studentJWT,
	})
	assertErrorEnvelope(t, ceRec, http.StatusUnprocessableEntity, handler.ErrCodeValidationError)
	if env.aiAnalyzeCnt.Load() != 0 {
		t.Fatalf("CE gate failed: AI analyze called %d times", env.aiAnalyzeCnt.Load())
	}

	// 2) Submit code A via POST /api/v1/submissions -> 202 + server computes canonical sha256.
	codeA := "#include <bits/stdc++.h>\nusing namespace std;\nint main(){int n;cin >> n;for(int i=0;i<n;i++)for(int j=0;j<i;j++);return 0;}"
	subARec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions", map[string]any{
		"problem_id":  env.problem1ID,
		"language":    "cpp20",
		"source_code": codeA,
	}, map[string]string{"Authorization": "Bearer " + env.studentJWT})
	if subARec.Code != http.StatusAccepted {
		t.Fatalf("submit A failed: %d %s", subARec.Code, subARec.Body.String())
	}
	var accA service.AcceptedSubmissionResult
	_ = json.Unmarshal(subARec.Body.Bytes(), &accA)

	// Unjudged (PENDING) submission -> 422 VALIDATION_ERROR.
	pendRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+accA.SubmissionID+"/analyze", nil, map[string]string{
		"Authorization": "Bearer " + env.studentJWT,
	})
	assertErrorEnvelope(t, pendRec, http.StatusUnprocessableEntity, handler.ErrCodeValidationError)

	// Judge submission A as TLE via judge_results consumer handler.
	if err := env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
		JobID: accA.JobID, SubmissionID: accA.SubmissionID, ProblemID: env.problem1ID,
		Status: "TLE", Score: 50, MaxTimeMS: 2001, MaxMemoryKB: 4096,
		SubtaskTimings: []gwredis.SubtaskTimingPayload{
			{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 4, MemoryKB: 3200, PassedCases: 5, TotalCases: 5},
			{Tier: 2, MaxN: 1000, Status: "TLE", TimeMS: 2001, MemoryKB: 4096, PassedCases: 0, TotalCases: 5},
		},
		CompletedAt: "2026-12-01T15:02:00Z",
	}); err != nil {
		t.Fatalf("HandleJudgeResult A: %v", err)
	}

	// 3) Concurrent singleflight test: 2 parallel /analyze requests on Submission A -> AI called ONCE.
	const concurrentTabs = 2
	results := make(chan service.BigOAnalysisResult, concurrentTabs)
	statuses := make(chan int, concurrentTabs)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < concurrentTabs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+accA.SubmissionID+"/analyze", nil, map[string]string{
				"Authorization": "Bearer " + env.studentJWT,
			})
			statuses <- rec.Code
			if rec.Code == http.StatusOK {
				var res service.BigOAnalysisResult
				_ = json.Unmarshal(rec.Body.Bytes(), &res)
				results <- res
			}
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)
	close(results)

	for code := range statuses {
		if code != http.StatusOK {
			t.Fatalf("expected 200 on concurrent /analyze, got %d", code)
		}
	}
	if env.aiAnalyzeCnt.Load() != 1 {
		t.Fatalf("expected singleflight to call AI analyze EXACTLY 1 time for 2 concurrent requests, got %d", env.aiAnalyzeCnt.Load())
	}
	for res := range results {
		if res.DetectedComplexity != "O(N^2)" || res.Cached {
			t.Fatalf("unexpected concurrent /analyze result: %+v", res)
		}
	}

	// 4) Canonical hash cache hit test:
	// Submit Code B with added spaces, tabs, blank lines, // and /* */ comments.
	codeB := `  #include <bits/stdc++.h> // added comment
using namespace std;

/* block comment trying to bypass ai_cache */
int main( ) {
    int n ; // another comment
    cin >> n ;
    for ( int i=0 ; i<n ; i++ )
        for ( int j=0 ; j<i ; j++ ) ;
    return 0 ;
}
`
	subBRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions", map[string]any{
		"problem_id":  env.problem1ID,
		"language":    "cpp20",
		"source_code": codeB,
	}, map[string]string{"Authorization": "Bearer " + env.studentJWT})
	if subBRec.Code != http.StatusAccepted {
		t.Fatalf("submit B failed: %d", subBRec.Code)
	}
	var accB service.AcceptedSubmissionResult
	_ = json.Unmarshal(subBRec.Body.Bytes(), &accB)

	if env.store.submissionHash[accA.SubmissionID] != env.store.submissionHash[accB.SubmissionID] {
		t.Fatalf("expected identical canonical sha256 for A and B: %s vs %s",
			env.store.submissionHash[accA.SubmissionID], env.store.submissionHash[accB.SubmissionID])
	}

	_ = env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
		JobID: accB.JobID, SubmissionID: accB.SubmissionID, ProblemID: env.problem1ID,
		Status: "TLE", Score: 50, MaxTimeMS: 2001, MaxMemoryKB: 4096,
		SubtaskTimings: []gwredis.SubtaskTimingPayload{
			{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 4, MemoryKB: 3200, PassedCases: 5, TotalCases: 5},
		},
		CompletedAt: "2026-12-01T15:03:00Z",
	})

	analyzeB := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+accB.SubmissionID+"/analyze", nil, map[string]string{
		"Authorization": "Bearer " + env.studentJWT,
	})
	if analyzeB.Code != http.StatusOK {
		t.Fatalf("expected 200 on analyze B, got %d: %s", analyzeB.Code, analyzeB.Body.String())
	}
	var resB service.BigOAnalysisResult
	_ = json.Unmarshal(analyzeB.Body.Bytes(), &resB)
	if !resB.Cached {
		t.Fatalf("expected cached=true on Submission B (same canonical sha256), got %+v", resB)
	}
	if env.aiAnalyzeCnt.Load() != 1 {
		t.Fatalf("expected AI analyze count to stay 1 after canonical cache hit, got %d", env.aiAnalyzeCnt.Load())
	}

	// Other student cannot analyze someone else's submission -> 403 FORBIDDEN.
	assertErrorEnvelope(t,
		doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+accA.SubmissionID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.otherJWT,
		}),
		http.StatusForbidden, handler.ErrCodeForbidden,
	)
}

func TestAnalyze_503MapsTo429AndPropagatesRequestID(t *testing.T) {
	env := newOrchTestEnv(t, 0)

	subID := uuid.NewString()
	env.store.submissions[subID] = &repo.SubmissionDetail{
		SubmissionSummary: repo.SubmissionSummary{
			ID: subID, ProblemID: env.problem1ID, StudentID: env.studentID,
			Language: "cpp20", Status: "TLE", Score: 50, CreatedAt: time.Now().UTC(),
		},
		SourceCode: "int main(){return 0;}",
		SubtaskTimings: []repo.SubtaskTiming{
			{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 2, MemoryKB: 1024, PassedCases: 3, TotalCases: 3},
		},
		Version: 1,
	}

	env.setCustomAIResponse(http.StatusServiceUnavailable, "12", `{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Provider 429 persisted after retries","details":[],"request_id":"req-analyze-trace-1","retryable":true}}`)
	rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+subID+"/analyze", nil, map[string]string{
		"Authorization": "Bearer " + env.studentJWT,
		"X-Request-ID":  "req-analyze-trace-1",
	})
	assertErrorEnvelope(t, rec, http.StatusTooManyRequests, handler.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") != "12" {
		t.Fatalf("expected Retry-After=12 header, got %q", rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "Retry-After") {
		t.Fatalf("expected CORS Access-Control-Expose-Headers to include Retry-After, got %q", rec.Header().Get("Access-Control-Expose-Headers"))
	}
	if env.lastRequestID.Load() != "req-analyze-trace-1" {
		t.Fatalf("expected X-Request-ID propagated through singleflight detached context, got %v", env.lastRequestID.Load())
	}
}

func TestHardening_RelationalValidation_CompilerOutput_AIPayloadGuards_AndCacheMode(t *testing.T) {
	t.Run("Judge and Verify relational validation rejects mismatched IDs", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)

		subResp := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions", map[string]any{
			"problem_id":  env.problem1ID,
			"language":    "cpp20",
			"source_code": "int main(){return 0;}",
		}, map[string]string{"Authorization": "Bearer " + env.studentJWT})
		var acc service.AcceptedSubmissionResult
		_ = json.Unmarshal(subResp.Body.Bytes(), &acc)

		// Mismatched ProblemID -> ignored, job remains PENDING.
		if err := env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
			JobID: acc.JobID, SubmissionID: acc.SubmissionID, ProblemID: uuid.NewString(),
			Status: "AC", Score: 100, CompletedAt: "2026-12-01T15:05:00Z",
		}); err != nil {
			t.Fatalf("HandleJudgeResult mismatched problem: %v", err)
		}
		j, _ := env.store.GetJobByID(context.Background(), acc.JobID)
		if j.Status != "PENDING" {
			t.Fatalf("expected PENDING after mismatched problem_id judge_result, got %s", j.Status)
		}

		// Mismatched SubmissionID -> ignored, job remains PENDING.
		if err := env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
			JobID: acc.JobID, SubmissionID: uuid.NewString(), ProblemID: env.problem1ID,
			Status: "AC", Score: 100, CompletedAt: "2026-12-01T15:05:00Z",
		}); err != nil {
			t.Fatalf("HandleJudgeResult mismatched submission: %v", err)
		}
		j, _ = env.store.GetJobByID(context.Background(), acc.JobID)
		if j.Status != "PENDING" {
			t.Fatalf("expected PENDING after mismatched submission_id judge_result, got %s", j.Status)
		}

		// VerifyResult with mismatched ProblemID on a PROBLEM_GENERATE job -> ignored.
		genRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		var genAcc service.AcceptedJobResult
		_ = json.Unmarshal(genRec.Body.Bytes(), &genAcc)
		env.orch.WaitBackgroundJobs()

		if err := env.orch.HandleVerifyResult(context.Background(), gwredis.VerifyResultMessage{
			JobID: genAcc.JobID, ProblemID: uuid.NewString(), Verified: true,
			CompletedAt: "2026-12-01T15:06:00Z",
		}); err != nil {
			t.Fatalf("HandleVerifyResult mismatched problem: %v", err)
		}
		genJob, _ := env.store.GetJobByID(context.Background(), genAcc.JobID)
		if genJob.Status == "COMPLETED" {
			t.Fatalf("expected verify job not COMPLETED on mismatched problem_id, got %+v", genJob)
		}
	})

	t.Run("CE exposes compiler_output to student while IE strips internal diagnostics", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)

		submit := func(code string) service.AcceptedSubmissionResult {
			rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions", map[string]any{
				"problem_id": env.problem1ID, "language": "cpp20", "source_code": code,
			}, map[string]string{"Authorization": "Bearer " + env.studentJWT})
			var acc service.AcceptedSubmissionResult
			_ = json.Unmarshal(rec.Body.Bytes(), &acc)
			return acc
		}

		ceAcc := submit("int main(){ broken }")
		ceMsg := "error: 'broken' was not declared in this scope"
		_ = env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
			JobID: ceAcc.JobID, SubmissionID: ceAcc.SubmissionID, ProblemID: env.problem1ID,
			Status: "CE", Score: 0, CompilerOutput: &ceMsg, CompletedAt: "2026-12-01T15:05:00Z",
		})
		ceDetail := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/submissions/"+ceAcc.SubmissionID, nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		var ceBody struct {
			Status         string  `json:"status"`
			CompilerOutput *string `json:"compiler_output"`
		}
		_ = json.Unmarshal(ceDetail.Body.Bytes(), &ceBody)
		if ceBody.Status != "CE" || ceBody.CompilerOutput == nil || *ceBody.CompilerOutput != ceMsg {
			t.Fatalf("expected CE compiler_output preserved for student, got %+v", ceBody)
		}

		ieAcc := submit("int main(){ return 0; }")
		ieSecret := "/data/problems/secret/init.yml: permission denied"
		_ = env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
			JobID: ieAcc.JobID, SubmissionID: ieAcc.SubmissionID, ProblemID: env.problem1ID,
			Status: "IE", Score: 0, CompilerOutput: &ieSecret, CompletedAt: "2026-12-01T15:05:00Z",
		})
		ieDetail := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/submissions/"+ieAcc.SubmissionID, nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		var ieBody struct {
			Status         string  `json:"status"`
			CompilerOutput *string `json:"compiler_output"`
		}
		_ = json.Unmarshal(ieDetail.Body.Bytes(), &ieBody)
		if ieBody.Status != "IE" || ieBody.CompilerOutput != nil {
			t.Fatalf("expected IE compiler_output stripped to nil, got %+v", ieBody)
		}
	})

	t.Run("AI T14 guards clamp timings, metadata lengths, and weak_tags <= 20", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)

		// 1) >4 subtask_timings blocked with 422 and 0 AI calls.
		badSubID := uuid.NewString()
		env.store.submissions[badSubID] = &repo.SubmissionDetail{
			SubmissionSummary: repo.SubmissionSummary{
				ID: badSubID, ProblemID: env.problem1ID, StudentID: env.studentID,
				Language: "cpp20", Status: "TLE", Score: 40, CreatedAt: time.Now().UTC(),
			},
			SourceCode: "int main(){return 0;}",
			SubtaskTimings: []repo.SubtaskTiming{
				{Tier: 1, MaxN: 10, Status: "AC"}, {Tier: 2, MaxN: 100, Status: "AC"},
				{Tier: 3, MaxN: 1000, Status: "AC"}, {Tier: 4, MaxN: 10000, Status: "TLE"},
				{Tier: 5, MaxN: 100000, Status: "TLE"},
			},
			Version: 1,
		}
		badRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+badSubID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		assertErrorEnvelope(t, badRec, http.StatusUnprocessableEntity, handler.ErrCodeValidationError)
		if env.aiAnalyzeCnt.Load() != 0 {
			t.Fatalf("expected 0 AI calls when >4 timings, got %d", env.aiAnalyzeCnt.Load())
		}

		// 2) Long problem_title (>200) and target_complexity (>64) are truncated before calling AI.
		longProbID := uuid.NewString()
		env.store.problems[longProbID] = &repo.ProblemDetail{
			ProblemSummary: repo.ProblemSummary{
				ID: longProbID, Slug: "long-meta", Title: strings.Repeat("A", 250),
				Difficulty: 1600, TimeLimitMS: 2000, MemoryLimitMB: 256,
				TargetComplexity: strings.Repeat("O(N)", 25), Status: "PUBLISHED",
			},
		}
		env.store.internalProbs[longProbID] = &repo.ProblemForJudging{
			ID: longProbID, Title: strings.Repeat("A", 250), TargetComplexity: strings.Repeat("O(N)", 25),
			TimeLimitMS: 2000, MemoryLimitMB: 256, StoragePath: "/data/problems/" + longProbID, Status: "PUBLISHED",
		}
		okSubID := uuid.NewString()
		env.store.submissions[okSubID] = &repo.SubmissionDetail{
			SubmissionSummary: repo.SubmissionSummary{
				ID: okSubID, ProblemID: longProbID, StudentID: env.studentID,
				Language: "cpp20", Status: "TLE", Score: 50, CreatedAt: time.Now().UTC(),
			},
			SourceCode:     "int main(){return 0;}",
			SubtaskTimings: []repo.SubtaskTiming{{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 2, MemoryKB: 1024}},
			Version:        1,
		}
		okRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+okSubID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		if okRec.Code != http.StatusOK {
			t.Fatalf("expected 200 with truncated metadata, got %d: %s", okRec.Code, okRec.Body.String())
		}
		sentAnalyze := env.lastAnalyzeReq.Load().(service.AIAnalyzeComplexityRequest)
		if len(sentAnalyze.ProblemTitle) != 200 || len(sentAnalyze.TargetComplexity) != 64 {
			t.Fatalf("expected truncated metadata (200, 64), got (%d, %d)", len(sentAnalyze.ProblemTitle), len(sentAnalyze.TargetComplexity))
		}

		// 3) >20 weak tags for target_student_id are capped to 20 before GenerateProblem AI call.
		manyTags := make([]repo.Tag, 0, 25)
		for i := 0; i < 25; i++ {
			manyTags = append(manyTags, repo.Tag{
				ID: uuid.NewString(), Slug: fmt.Sprintf("tag-%02d", i), Name: fmt.Sprintf("Tag %02d", i), Category: "ALGORITHM",
			})
		}
		env.store.problems[longProbID].Tags = manyTags
		genRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":              []string{"dp"},
			"difficulty":        1600,
			"target_student_id": env.studentID,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		if genRec.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d: %s", genRec.Code, genRec.Body.String())
		}
		env.orch.WaitBackgroundJobs()
		sentGen := env.lastGenReq.Load().(service.AIGenerateProblemRequest)
		if sentGen.StudentWeaknessContext == nil || len(sentGen.StudentWeaknessContext.WeakTags) != 20 {
			t.Fatalf("expected weak_tags capped to 20, got %+v", sentGen.StudentWeaknessContext)
		}
	})

	t.Run("Live mode ignores and overwrites mock-fixture ai_cache entries", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		env.orch.WithAllowMockAICache(false)

		code := "int main(){return 42;}"
		subResp := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions", map[string]any{
			"problem_id": env.problem1ID, "language": "cpp20", "source_code": code,
		}, map[string]string{"Authorization": "Bearer " + env.studentJWT})
		var acc service.AcceptedSubmissionResult
		_ = json.Unmarshal(subResp.Body.Bytes(), &acc)
		_ = env.orch.HandleJudgeResult(context.Background(), gwredis.JudgeResultMessage{
			JobID: acc.JobID, SubmissionID: acc.SubmissionID, ProblemID: env.problem1ID,
			Status: "AC", Score: 100,
			SubtaskTimings: []gwredis.SubtaskTimingPayload{{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 1, MemoryKB: 1024, PassedCases: 1, TotalCases: 1}},
			CompletedAt:    "2026-12-01T15:05:00Z",
		})

		// Seed stale mock entry matching the canonical hash.
		sha := env.store.submissionHash[acc.SubmissionID]
		env.store.aiCache[env.problem1ID+":"+sha] = repo.AICacheEntry{
			ProblemID: env.problem1ID, SourceCodeSHA256: sha, Language: "cpp20",
			DetectedComplexity: "O(1)", TargetComplexity: "O(N log N)",
			BottleneckSummary: "mock summary", SocraticHint: "mock hint",
			GuidingQuestions: []string{"mock q"}, ModelVersion: "mock-fixture-v1",
		}

		// 1st live analyze must ignore mock entry and call AI (cached=false), replacing cache with gemini-3.8-flash.
		rec1 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+acc.SubmissionID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		if rec1.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec1.Code, rec1.Body.String())
		}
		var res1 service.BigOAnalysisResult
		_ = json.Unmarshal(rec1.Body.Bytes(), &res1)
		if res1.Cached || res1.SocraticHint == "mock hint" || env.aiAnalyzeCnt.Load() != 1 {
			t.Fatalf("expected live AI call bypassing mock cache, got res=%+v cnt=%d", res1, env.aiAnalyzeCnt.Load())
		}

		// 2nd analyze hits the live-cached entry (cached=true, still 1 AI call).
		rec2 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+acc.SubmissionID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		var res2 service.BigOAnalysisResult
		_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
		if !res2.Cached || env.aiAnalyzeCnt.Load() != 1 {
			t.Fatalf("expected live cache hit on 2nd call, got res=%+v cnt=%d", res2, env.aiAnalyzeCnt.Load())
		}

		// Bypass mode skips cache altogether.
		env.orch.WithBypassAICache(true)
		rec3 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+acc.SubmissionID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
		})
		var res3 service.BigOAnalysisResult
		_ = json.Unmarshal(rec3.Body.Bytes(), &res3)
		if res3.Cached || env.aiAnalyzeCnt.Load() != 2 {
			t.Fatalf("expected AI_CACHE_BYPASS to skip cache, got res=%+v cnt=%d", res3, env.aiAnalyzeCnt.Load())
		}
	})
}

func TestErrorSanitization_NoPublicOrJobInfrastructureLeakage(t *testing.T) {
	t.Run("HTTP 429 from non-envelope 503/429 does not leak raw upstream body", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)

		subID := uuid.NewString()
		env.store.submissions[subID] = &repo.SubmissionDetail{
			SubmissionSummary: repo.SubmissionSummary{
				ID: subID, ProblemID: env.problem1ID, StudentID: env.studentID,
				Language: "cpp20", Status: "TLE", Score: 50, CreatedAt: time.Now().UTC(),
			},
			SourceCode: "int main(){return 0;}",
			SubtaskTimings: []repo.SubtaskTiming{
				{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 2, MemoryKB: 1024, PassedCases: 3, TotalCases: 3},
			},
			Version: 1,
		}

		for _, upstreamStatus := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
			env.setCustomAIResponse(upstreamStatus, "14", "<html>nginx upstream http://ai-service:8001/internal/ai/analyze-complexity raw-upstream-secret</html>")
			rec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+subID+"/analyze", nil, map[string]string{
				"Authorization": "Bearer " + env.studentJWT,
				"X-Request-ID":  "req-no-leak-429",
			})
			assertErrorEnvelope(t, rec, http.StatusTooManyRequests, handler.ErrCodeRateLimited)
			if rec.Header().Get("Retry-After") != "14" {
				t.Fatalf("status %d: expected Retry-After=14, got %q", upstreamStatus, rec.Header().Get("Retry-After"))
			}
			if rec.Header().Get("X-Request-ID") != "req-no-leak-429" {
				t.Fatalf("status %d: expected X-Request-ID=req-no-leak-429, got %q", upstreamStatus, rec.Header().Get("X-Request-ID"))
			}
			raw := rec.Body.String()
			for _, forbidden := range []string{"<html>", "nginx", "http://", "ai-service:8001", "/internal/ai/", "raw-upstream-secret"} {
				if strings.Contains(raw, forbidden) {
					t.Fatalf("status %d: public 429 body leaked %q: %s", upstreamStatus, forbidden, raw)
				}
			}
		}
	})

	t.Run("GET /jobs/{id} does not leak AI connection or Redis XADD errors", func(t *testing.T) {
		assertNoInfraLeak := func(t *testing.T, msg string) {
			t.Helper()
			lower := strings.ToLower(msg)
			for _, forbidden := range []string{
				"127.0.0.1", "http://", "dial tcp", "connection refused",
				"/internal/ai/", "xadd", "verify_jobs", "judge_jobs", "ai-service",
			} {
				if strings.Contains(lower, forbidden) {
					t.Fatalf("job error_message leaked internal detail %q: %q", forbidden, msg)
				}
			}
		}

		// 1) AI connection refused during background problem generation.
		env1 := newOrchTestEnv(t, 0)
		env1.aiServer.Close()

		genRec := doJSONRequest(t, env1.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env1.teacherJWT})
		if genRec.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d: %s", genRec.Code, genRec.Body.String())
		}
		var genAcc service.AcceptedJobResult
		_ = json.Unmarshal(genRec.Body.Bytes(), &genAcc)
		env1.orch.WaitBackgroundJobs()

		jobRec1 := doJSONRequest(t, env1.router, http.MethodGet, "/api/v1/jobs/"+genAcc.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env1.teacherJWT,
		})
		var job1 struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(jobRec1.Body.Bytes(), &job1)
		if job1.Status != "FAILED" || job1.ErrorCode == nil || *job1.ErrorCode != "UPSTREAM_UNAVAILABLE" || job1.ErrorMessage == nil || *job1.ErrorMessage == "" {
			t.Fatalf("expected FAILED UPSTREAM_UNAVAILABLE with public message, got %+v", job1)
		}
		assertNoInfraLeak(t, *job1.ErrorMessage)

		// 2) Redis XADD verify_jobs failure during background problem generation.
		env2 := newOrchTestEnv(t, 0)
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		env2.setAIGate(started, release)

		genRec2 := doJSONRequest(t, env2.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags":       []string{"dp"},
			"difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env2.teacherJWT})
		var genAcc2 service.AcceptedJobResult
		_ = json.Unmarshal(genRec2.Body.Bytes(), &genAcc2)
		<-started
		env2.mr.Close()
		close(release)
		env2.orch.WaitBackgroundJobs()

		jobRec2 := doJSONRequest(t, env2.router, http.MethodGet, "/api/v1/jobs/"+genAcc2.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env2.teacherJWT,
		})
		var job2 struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(jobRec2.Body.Bytes(), &job2)
		if job2.Status != "FAILED" || job2.ErrorCode == nil || *job2.ErrorCode != "BROKER_ENQUEUE_FAILED" || job2.ErrorMessage == nil || *job2.ErrorMessage == "" {
			t.Fatalf("expected FAILED BROKER_ENQUEUE_FAILED with public message, got %+v", job2)
		}
		assertNoInfraLeak(t, *job2.ErrorMessage)

		// 3) Redis XADD judge_jobs failure on POST /api/v1/submissions.
		subRec := doJSONRequest(t, env2.router, http.MethodPost, "/api/v1/submissions", map[string]any{
			"problem_id": env2.problem1ID, "language": "cpp20", "source_code": "int main(){return 0;}",
		}, map[string]string{"Authorization": "Bearer " + env2.studentJWT})
		assertErrorEnvelope(t, subRec, http.StatusInternalServerError, handler.ErrCodeInternalError)

		var subJobID string
		for id, j := range env2.store.jobs {
			if j.Type == "SUBMISSION_JUDGE" {
				subJobID = id
				break
			}
		}
		if subJobID == "" {
			t.Fatal("expected SUBMISSION_JUDGE job created before XADD failure")
		}
		jobRec3 := doJSONRequest(t, env2.router, http.MethodGet, "/api/v1/jobs/"+subJobID, nil, map[string]string{
			"Authorization": "Bearer " + env2.studentJWT,
		})
		var job3 struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(jobRec3.Body.Bytes(), &job3)
		if job3.Status != "FAILED" || job3.ErrorCode == nil || *job3.ErrorCode != "BROKER_ENQUEUE_FAILED" || job3.ErrorMessage == nil || *job3.ErrorMessage == "" {
			t.Fatalf("expected FAILED BROKER_ENQUEUE_FAILED on submission job, got %+v", job3)
		}
		assertNoInfraLeak(t, *job3.ErrorMessage)
	})

	t.Run("Raw upstream body and sensitive envelope data do not appear in logs or public API", func(t *testing.T) {
		logCap := &lockedLogBuffer{}
		prevOut := log.Writer()
		log.SetOutput(logCap)
		defer log.SetOutput(prevOut)

		env := newOrchTestEnv(t, 0)
		subID := uuid.NewString()
		env.store.submissions[subID] = &repo.SubmissionDetail{
			SubmissionSummary: repo.SubmissionSummary{
				ID: subID, ProblemID: env.problem1ID, StudentID: env.studentID,
				Language: "cpp20", Status: "TLE", Score: 50, CreatedAt: time.Now().UTC(),
			},
			SourceCode:     "int main(){return 0;}",
			SubtaskTimings: []repo.SubtaskTiming{{Tier: 1, MaxN: 100, Status: "AC", TimeMS: 2, MemoryKB: 1024, PassedCases: 3, TotalCases: 3}},
			Version:        1,
		}

		// 1) Raw non-JSON upstream body on 503 analyze -> neither public 429 nor logs contain raw body.
		env.setCustomAIResponse(http.StatusServiceUnavailable, "11", "RAW_UPSTREAM_BODY_SECRET_TOKEN_999")
		rec429 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+subID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
			"X-Request-ID":  "req-log-429",
		})
		assertErrorEnvelope(t, rec429, http.StatusTooManyRequests, handler.ErrCodeRateLimited)
		if strings.Contains(rec429.Body.String(), "RAW_UPSTREAM_BODY_SECRET_TOKEN_999") {
			t.Fatalf("public 429 leaked raw upstream body: %s", rec429.Body.String())
		}

		// 2) Raw non-JSON upstream body on 502 generate -> neither job nor logs contain raw body.
		env.setCustomAIResponse(http.StatusBadGateway, "", "RAW_UPSTREAM_BODY_SECRET_TOKEN_502")
		recGen502 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags": []string{"dp"}, "difficulty": 1600,
		}, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
			"X-Request-ID":  "req-log-502",
		})
		var acc502 service.AcceptedJobResult
		_ = json.Unmarshal(recGen502.Body.Bytes(), &acc502)
		env.orch.WaitBackgroundJobs()
		job502Rec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+acc502.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		if strings.Contains(job502Rec.Body.String(), "RAW_UPSTREAM_BODY_SECRET_TOKEN_502") {
			t.Fatalf("public job detail leaked raw upstream body: %s", job502Rec.Body.String())
		}

		// 3) Valid upstream JSON envelope containing sensitive prompt/key -> neither public API nor logs contain sensitive strings.
		env.setCustomAIResponse(http.StatusServiceUnavailable, "12", `{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Bearer sk-sensitive-prompt-111","details":[{"field":"prompt","reason":"sensitive-detail-222"}],"request_id":"ai-env-503","retryable":true}}`)
		recEnv429 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/submissions/"+subID+"/analyze", nil, map[string]string{
			"Authorization": "Bearer " + env.studentJWT,
			"X-Request-ID":  "req-env-429",
		})
		assertErrorEnvelope(t, recEnv429, http.StatusTooManyRequests, handler.ErrCodeRateLimited)
		if strings.Contains(recEnv429.Body.String(), "sk-sensitive-prompt-111") || strings.Contains(recEnv429.Body.String(), "sensitive-detail-222") {
			t.Fatalf("public 429 leaked sensitive envelope fields: %s", recEnv429.Body.String())
		}

		env.setCustomAIResponse(http.StatusUnprocessableEntity, "", `{"error":{"code":"UNSATISFIABLE_REQUEST","message":"Bearer sk-sensitive-prompt-333","details":[{"field":"prompt","reason":"sensitive-detail-444"}],"request_id":"ai-env-422","retryable":false}}`)
		recEnv422 := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags": []string{"dp"}, "difficulty": 1600,
		}, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
			"X-Request-ID":  "req-env-422",
		})
		var acc422 service.AcceptedJobResult
		_ = json.Unmarshal(recEnv422.Body.Bytes(), &acc422)
		env.orch.WaitBackgroundJobs()
		job422Rec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+acc422.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		if strings.Contains(job422Rec.Body.String(), "sk-sensitive-prompt-333") || strings.Contains(job422Rec.Body.String(), "sensitive-detail-444") {
			t.Fatalf("public job detail leaked sensitive envelope fields: %s", job422Rec.Body.String())
		}

		logs := logCap.String()
		for _, forbidden := range []string{
			"RAW_UPSTREAM_BODY_SECRET_TOKEN_999",
			"RAW_UPSTREAM_BODY_SECRET_TOKEN_502",
			"sk-sensitive-prompt-111",
			"sensitive-detail-222",
			"sk-sensitive-prompt-333",
			"sensitive-detail-444",
		} {
			if strings.Contains(logs, forbidden) {
				t.Fatalf("server logs leaked upstream body/sensitive field %q:\n%s", forbidden, logs)
			}
		}
		for _, expectedMeta := range []string{
			"req-log-429", "HTTP 503",
			"req-log-502", "HTTP 502", "INVALID_MODEL_OUTPUT",
			"req-env-429", "ai_request_id=ai-env-503", "UPSTREAM_RATE_LIMITED",
			"req-env-422", "ai_request_id=ai-env-422", "HTTP 422", "UNSATISFIABLE_REQUEST",
		} {
			if !strings.Contains(logs, expectedMeta) {
				t.Fatalf("expected controlled metadata %q in server logs:\n%s", expectedMeta, logs)
			}
		}
	})

	t.Run("Public job boundary sanitizes legacy FAILED jobs, Verify paths, UNSATISFIABLE_REQUEST, and unknown codes", func(t *testing.T) {
		env := newOrchTestEnv(t, 0)
		now := time.Now().UTC()
		resType := "PROBLEM"

		// 1) Legacy FAILED job already stored in DB with raw infrastructure error.
		legacyID := uuid.NewString()
		legacyCode := "BROKER_ENQUEUE_FAILED"
		legacyRawMsg := "xadd verify_jobs: dial tcp 172.18.0.3:6379: connect: connection refused"
		env.store.jobs[legacyID] = &repo.Job{
			ID: legacyID, Type: "PROBLEM_GENERATE", Status: "FAILED", RequestedBy: env.teacherID,
			ResourceType: &resType, ErrorCode: &legacyCode, ErrorMessage: &legacyRawMsg,
			CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
		}
		legacyRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+legacyID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		if legacyRec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", legacyRec.Code)
		}
		var legacyBody struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(legacyRec.Body.Bytes(), &legacyBody)
		if legacyBody.Status != "FAILED" || legacyBody.ErrorCode == nil || *legacyBody.ErrorCode != "BROKER_ENQUEUE_FAILED" || legacyBody.ErrorMessage == nil {
			t.Fatalf("unexpected legacy job response: %+v", legacyBody)
		}
		for _, forbidden := range []string{"172.18.0.3", "6379", "dial tcp", "xadd", "verify_jobs"} {
			if strings.Contains(*legacyBody.ErrorMessage, forbidden) {
				t.Fatalf("legacy job response leaked %q: %q", forbidden, *legacyBody.ErrorMessage)
			}
		}

		// 2) Verify Worker failure containing internal paths.
		genRec := doJSONRequest(t, env.router, http.MethodPost, "/api/v1/problems/generate", map[string]any{
			"tags": []string{"dp"}, "difficulty": 1600,
		}, map[string]string{"Authorization": "Bearer " + env.teacherJWT})
		var genAcc service.AcceptedJobResult
		_ = json.Unmarshal(genRec.Body.Bytes(), &genAcc)
		env.orch.WaitBackgroundJobs()

		genJob, _ := env.store.GetJobByID(context.Background(), genAcc.JobID)
		vCode := "STORAGE_WRITE_ERROR"
		vMsg := "promote staged dir /data/problems/3333/init.yml from /tmp/algobloom-verify-999: permission denied"
		if err := env.orch.HandleVerifyResult(context.Background(), gwredis.VerifyResultMessage{
			JobID: genAcc.JobID, ProblemID: *genJob.ResourceID, Verified: false,
			ErrorCode: &vCode, ErrorMessage: &vMsg, CompletedAt: "2026-12-01T15:09:00Z",
		}); err != nil {
			t.Fatalf("HandleVerifyResult failure: %v", err)
		}
		verifyFailRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+genAcc.JobID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		var verifyBody struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(verifyFailRec.Body.Bytes(), &verifyBody)
		if verifyBody.Status != "FAILED" || verifyBody.ErrorCode == nil || *verifyBody.ErrorCode != "STORAGE_WRITE_ERROR" || verifyBody.ErrorMessage == nil {
			t.Fatalf("unexpected verify failure job response: %+v", verifyBody)
		}
		for _, forbidden := range []string{"/data/problems", "/tmp/algobloom-verify", "init.yml", "permission denied"} {
			if strings.Contains(*verifyBody.ErrorMessage, forbidden) {
				t.Fatalf("verify failure job response leaked %q: %q", forbidden, *verifyBody.ErrorMessage)
			}
		}

		// 3) UNSATISFIABLE_REQUEST in DB with raw sensitive message -> safe mapped message.
		unsatID := uuid.NewString()
		unsatCode := "UNSATISFIABLE_REQUEST"
		unsatRaw := "internal leaked prompt /etc/passwd"
		env.store.jobs[unsatID] = &repo.Job{
			ID: unsatID, Type: "PROBLEM_GENERATE", Status: "FAILED", RequestedBy: env.teacherID,
			ResourceType: &resType, ErrorCode: &unsatCode, ErrorMessage: &unsatRaw,
			CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
		}
		unsatRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+unsatID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		var unsatBody struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(unsatRec.Body.Bytes(), &unsatBody)
		if unsatBody.Status != "FAILED" || unsatBody.ErrorCode == nil || *unsatBody.ErrorCode != "UNSATISFIABLE_REQUEST" || unsatBody.ErrorMessage == nil {
			t.Fatalf("unexpected UNSATISFIABLE_REQUEST job response: %+v", unsatBody)
		}
		if strings.Contains(*unsatBody.ErrorMessage, "/etc/passwd") || strings.Contains(*unsatBody.ErrorMessage, "leaked prompt") {
			t.Fatalf("UNSATISFIABLE_REQUEST leaked raw DB message: %q", *unsatBody.ErrorMessage)
		}

		// 4) Unknown future error_code -> fallback safe message while preserving status & error_code.
		unkID := uuid.NewString()
		unkCode := "UNKNOWN_FUTURE_CODE"
		unkRaw := "panic stack /app/internal/secret.go:42"
		env.store.jobs[unkID] = &repo.Job{
			ID: unkID, Type: "PROBLEM_GENERATE", Status: "FAILED", RequestedBy: env.teacherID,
			ResourceType: &resType, ErrorCode: &unkCode, ErrorMessage: &unkRaw,
			CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
		}
		unkRec := doJSONRequest(t, env.router, http.MethodGet, "/api/v1/jobs/"+unkID, nil, map[string]string{
			"Authorization": "Bearer " + env.teacherJWT,
		})
		var unkBody struct {
			Status       string  `json:"status"`
			ErrorCode    *string `json:"error_code"`
			ErrorMessage *string `json:"error_message"`
		}
		_ = json.Unmarshal(unkRec.Body.Bytes(), &unkBody)
		if unkBody.Status != "FAILED" || unkBody.ErrorCode == nil || *unkBody.ErrorCode != "UNKNOWN_FUTURE_CODE" || unkBody.ErrorMessage == nil || *unkBody.ErrorMessage != "Job failed to complete. Please retry." {
			t.Fatalf("unexpected unknown error_code job response: %+v", unkBody)
		}
	})
}

type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLogBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLogBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}
