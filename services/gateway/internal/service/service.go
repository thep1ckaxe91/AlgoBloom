package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

type requestIDContextKey struct{}

// WithRequestID attaches a correlation X-Request-ID to ctx for downstream internal AI calls.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	trimmed := strings.TrimSpace(requestID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDContextKey{}, trimmed)
}

// RequestIDFromContext returns the X-Request-ID attached to ctx, or "" if absent.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if reqID, ok := ctx.Value(requestIDContextKey{}).(string); ok {
		return reqID
	}
	return ""
}

// DefaultMaxConcurrentGenerations caps concurrent in-flight background problem generations.
const DefaultMaxConcurrentGenerations = 4

var (
	ErrNotFound    = errors.New("resource not found")
	ErrForbidden   = errors.New("forbidden")
	ErrValidation  = errors.New("validation error")
	ErrRateLimited = errors.New("rate limited")
)

// ValidationIssue represents a field-level validation failure mapped to 422 VALIDATION_ERROR.
type ValidationIssue struct {
	Field  string
	Reason string
}

// ValidationError carries structured field errors wrapping ErrValidation.
type ValidationError struct {
	Message string
	Issues  []ValidationIssue
}

func (e *ValidationError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return ErrValidation.Error()
}

func (e *ValidationError) Unwrap() error {
	return ErrValidation
}

// RateLimitError carries Retry-After metadata wrapping ErrRateLimited.
type RateLimitError struct {
	RetryAfterSeconds int
	Message           string
	UpstreamCode      string
	Err               error
}

func (e *RateLimitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return ErrRateLimited.Error()
}

func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// ReadStore defines the repository queries required by Orchestrator read paths.
type ReadStore interface {
	GetUserByID(ctx context.Context, id string) (*repo.User, error)
	ListTags(ctx context.Context, category string) ([]repo.Tag, error)
	GetStudentWeaknessAggregates(ctx context.Context, studentID string) ([]repo.WeakTagAggregate, repo.StudentDifficultyStats, error)
	ListProblems(ctx context.Context, filter repo.ProblemListFilter) ([]repo.ProblemSummary, int, error)
	GetProblemByID(ctx context.Context, id string) (*repo.ProblemDetail, error)
	ListSubmissions(ctx context.Context, filter repo.SubmissionListFilter) ([]repo.SubmissionSummary, int, error)
	GetSubmissionByID(ctx context.Context, id string) (*repo.SubmissionDetail, error)
}

// OrchestrationStore defines write, job, and ai_cache persistence methods.
type OrchestrationStore interface {
	ResolveTagsBySlugs(ctx context.Context, slugs []string) ([]repo.Tag, error)
	CreatePendingProblemGenerateJob(ctx context.Context, requestedBy string, payload map[string]any) (jobID string, err error)
	MarkJobRunning(ctx context.Context, jobID string) error
	CreateGeneratedProblemForJob(ctx context.Context, jobID string, params repo.CreateGeneratedProblemParams) (problemID string, err error)
	GetProblemForJudging(ctx context.Context, problemID string) (*repo.ProblemForJudging, error)
	CreateSubmissionAndJob(ctx context.Context, params repo.CreateSubmissionAndJobParams) (submissionID, jobID string, err error)
	GetJobByID(ctx context.Context, jobID string) (*repo.Job, error)
	MarkJobFailed(ctx context.Context, jobID, errorCode, errorMessage string) error
	MarkProblemAndJobFailed(ctx context.Context, jobID, problemID, errorCode, errorMessage string) error
	ApplyVerifyResult(ctx context.Context, params repo.ApplyVerifyResultParams) error
	ApplyJudgeResult(ctx context.Context, params repo.ApplyJudgeResultParams) error
	GetSubmissionForAnalysis(ctx context.Context, submissionID string) (*repo.SubmissionForAnalysis, error)
	GetAICache(ctx context.Context, problemID, sha256Hex string) (*repo.AICacheEntry, error)
	InsertAICache(ctx context.Context, entry repo.AICacheEntry) error
	MergeJobPayload(ctx context.Context, jobID string, patch map[string]any) error
	GetJobPayload(ctx context.Context, jobID string) (map[string]any, error)
}

// JobPublisher enqueues async verification and judging tasks onto Redis Streams.
type JobPublisher interface {
	PublishVerifyJob(ctx context.Context, msg gwredis.VerifyJobMessage) (string, error)
	PublishJudgeJob(ctx context.Context, msg gwredis.JudgeJobMessage) (string, error)
}

// Orchestrator coordinates PostgreSQL state, internal AI Service calls (X-Internal-API-Key),
// and Redis Streams job dispatch (`verify_jobs`, `judge_jobs`).
type Orchestrator struct {
	store            ReadStore
	orchStore        OrchestrationStore
	broker           JobPublisher
	aiClient         AIClient
	analyzeGroup     singleflight.Group
	generateTimeout  time.Duration
	analyzeTimeout   time.Duration
	allowMockAICache bool
	bypassAICache    bool
	bgMu             sync.Mutex
	bgCtx            context.Context
	bgCancel         context.CancelFunc
	bgClosed         bool
	bgWG             sync.WaitGroup
	genSem           chan struct{}
	now              func() time.Time
	oracle           oracleConfig
	revision         revisionConfig
	review           reviewConfig
}

// NewOrchestrator creates an Orchestrator backed by ReadStore.
func NewOrchestrator(store ReadStore) *Orchestrator {
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Orchestrator{
		store:            store,
		generateTimeout:  DefaultAIGenerateTimeout,
		analyzeTimeout:   DefaultAIAnalyzeTimeout,
		allowMockAICache: true,
		bgCtx:            bgCtx,
		bgCancel:         bgCancel,
		genSem:           make(chan struct{}, DefaultMaxConcurrentGenerations),
		now:              time.Now,
	}
}

// WithOrchestration attaches write/job persistence, Redis Streams broker, and AI client.
func (o *Orchestrator) WithOrchestration(orchStore OrchestrationStore, broker JobPublisher, aiClient AIClient) *Orchestrator {
	o.orchStore = orchStore
	o.broker = broker
	o.aiClient = aiClient
	return o
}

// WithAITimeouts configures per-endpoint AI HTTP call timeouts for generation and complexity analysis.
func (o *Orchestrator) WithAITimeouts(generateTimeout, analyzeTimeout time.Duration) *Orchestrator {
	if generateTimeout > 0 {
		o.generateTimeout = generateTimeout
	}
	if analyzeTimeout > 0 {
		o.analyzeTimeout = analyzeTimeout
	}
	return o
}

// WithMaxConcurrentGenerations overrides the bounded concurrency cap for background problem generation.
func (o *Orchestrator) WithMaxConcurrentGenerations(limit int) *Orchestrator {
	if limit > 0 {
		o.genSem = make(chan struct{}, limit)
	}
	return o
}

// WithAllowMockAICache controls whether mock-* ai_cache entries can be served/stored (disable for live acceptance).
func (o *Orchestrator) WithAllowMockAICache(allow bool) *Orchestrator {
	o.allowMockAICache = allow
	return o
}

// WithBypassAICache forces AnalyzeSubmission to skip ai_cache reads and writes when true.
func (o *Orchestrator) WithBypassAICache(bypass bool) *Orchestrator {
	o.bypassAICache = bypass
	return o
}

// Shutdown cancels in-flight background generation jobs and waits for them to finish or ctx to expire.
func (o *Orchestrator) Shutdown(ctx context.Context) error {
	o.bgMu.Lock()
	if !o.bgClosed {
		o.bgClosed = true
		o.bgCancel()
	}
	o.bgMu.Unlock()

	done := make(chan struct{})
	go func() {
		o.bgWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitBackgroundJobs waits for all currently queued/running background generation jobs without cancelling them.
func (o *Orchestrator) WaitBackgroundJobs() {
	o.bgWG.Wait()
}

// SetClock overrides the wall clock (intended for deterministic unit tests).
func (o *Orchestrator) SetClock(fn func() time.Time) {
	if fn != nil {
		o.now = fn
	}
}
