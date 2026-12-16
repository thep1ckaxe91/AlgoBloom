package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

const (
	// DefaultAIGenerateTimeout matches live gemini-3.8-flash p95 (~250s) + margin.
	DefaultAIGenerateTimeout = 320 * time.Second
	// DefaultAIAnalyzeTimeout matches live gemini-3.8-flash analyze max (~46s) + margin.
	DefaultAIAnalyzeTimeout = 60 * time.Second

	publicRateLimitMessage       = "Upstream AI service is temporarily rate limited or unavailable. Retry after backoff."
	publicAIUnavailableMessage   = "AI service is temporarily unavailable. Please retry later."
	publicAITimeoutMessage       = "AI service request timed out. Please retry later."
	publicAIInvalidOutputMessage = "AI service returned an invalid response. Please retry."
	publicAIUnsatisfiableMessage = "AI service could not generate a problem matching the requested constraints."
	publicAIGenericErrorMessage  = "AI service failed to process the request."
)

// AIError represents a structured or transport error returned by services/ai-service.
type AIError struct {
	StatusCode        int
	Code              string
	Message           string
	Retryable         bool
	RetryAfterSeconds int
	Err               error
}

func (e *AIError) Error() string {
	if e.Message != "" && e.Code != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "internal AI service error"
}

func (e *AIError) Unwrap() error {
	return e.Err
}

type aiErrorEnvelope struct {
	Error *struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
		Retryable bool   `json:"retryable"`
	} `json:"error"`
}

// AIStudentWeaknessContext matches generate-problem.request.schema.json student_weakness_context.
type AIStudentWeaknessContext struct {
	WeakTags              []string `json:"weak_tags"`
	RecommendedDifficulty int      `json:"recommended_difficulty"`
}

// AIGenerateProblemRequest matches services/ai-service/schemas/generate-problem.request.schema.json.
type AIGenerateProblemRequest struct {
	Tags                   []string                  `json:"tags"`
	Difficulty             int                       `json:"difficulty"`
	TimeLimitMS            int                       `json:"time_limit_ms"`
	MemoryLimitMB          int                       `json:"memory_limit_mb"`
	StudentWeaknessContext *AIStudentWeaknessContext `json:"student_weakness_context,omitempty"`
	Revision               *AIRevision               `json:"revision,omitempty"`
}

// AIGenerateProblemResponse matches services/ai-service/schemas/generate-problem.response.schema.json.
type AIGenerateProblemResponse struct {
	Slug                 string             `json:"slug"`
	Title                string             `json:"title"`
	StatementMD          string             `json:"statement_md"`
	InputFormatMD        string             `json:"input_format_md"`
	OutputFormatMD       string             `json:"output_format_md"`
	ConstraintsMD        string             `json:"constraints_md"`
	TargetComplexity     string             `json:"target_complexity"`
	SampleCases          []repo.SampleCase  `json:"sample_cases"`
	SubtaskTiers         []repo.SubtaskTier `json:"subtask_tiers"`
	GeneratorCode        string             `json:"generator_code"`
	ReferenceSolutionCPP string             `json:"reference_solution_cpp"`
	ModelVersion         string             `json:"model_version"`
}

// AISubtaskTimingInput matches analyze-complexity.request.schema.json subtask_timings[].
type AISubtaskTimingInput struct {
	Tier     int    `json:"tier"`
	MaxN     int    `json:"max_n"`
	Status   string `json:"status"`
	TimeMS   int    `json:"time_ms"`
	MemoryKB int    `json:"memory_kb"`
}

// AIAnalyzeComplexityRequest matches services/ai-service/schemas/analyze-complexity.request.schema.json.
type AIAnalyzeComplexityRequest struct {
	ProblemTitle     string                 `json:"problem_title"`
	TargetComplexity string                 `json:"target_complexity"`
	Language         string                 `json:"language"`
	SourceCode       string                 `json:"source_code"`
	Verdict          string                 `json:"verdict"`
	SubtaskTimings   []AISubtaskTimingInput `json:"subtask_timings"`
}

// AIAnalyzeComplexityResponse matches services/ai-service/schemas/analyze-complexity.response.schema.json.
type AIAnalyzeComplexityResponse struct {
	DetectedComplexity string   `json:"detected_complexity"`
	TargetComplexity   string   `json:"target_complexity"`
	BottleneckSummary  string   `json:"bottleneck_summary"`
	SocraticHint       string   `json:"socratic_hint"`
	GuidingQuestions   []string `json:"guiding_questions"`
	ModelVersion       string   `json:"model_version"`
}

// AIClient defines internal HTTP calls to services/ai-service.
type AIClient interface {
	GenerateProblem(ctx context.Context, req AIGenerateProblemRequest) (*AIGenerateProblemResponse, error)
	AnalyzeComplexity(ctx context.Context, req AIAnalyzeComplexityRequest) (*AIAnalyzeComplexityResponse, error)
	TestOracle(ctx context.Context, req AITestOracleRequest) (*AITestOracleResponse, error)
}

// HTTPAIClient communicates with the internal AI Pedagogical Service using X-Internal-API-Key.
type HTTPAIClient struct {
	baseURL         string
	apiKey          string
	generateTimeout time.Duration
	analyzeTimeout  time.Duration
	httpClient      *http.Client
}

// NewHTTPAIClient constructs an internal AI service client with separate per-endpoint timeouts.
func NewHTTPAIClient(baseURL, apiKey string, generateTimeout, analyzeTimeout time.Duration) *HTTPAIClient {
	if generateTimeout <= 0 {
		generateTimeout = DefaultAIGenerateTimeout
	}
	if analyzeTimeout <= 0 {
		analyzeTimeout = DefaultAIAnalyzeTimeout
	}
	return &HTTPAIClient{
		baseURL:         strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:          apiKey,
		generateTimeout: generateTimeout,
		analyzeTimeout:  analyzeTimeout,
		httpClient:      &http.Client{},
	}
}

// GenerateProblem invokes POST /internal/ai/generate-problem.
func (c *HTTPAIClient) GenerateProblem(ctx context.Context, req AIGenerateProblemRequest) (*AIGenerateProblemResponse, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.generateTimeout)
	defer cancel()

	var out AIGenerateProblemResponse
	if err := c.postJSON(callCtx, "/internal/ai/generate-problem", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnalyzeComplexity invokes POST /internal/ai/analyze-complexity.
func (c *HTTPAIClient) AnalyzeComplexity(ctx context.Context, req AIAnalyzeComplexityRequest) (*AIAnalyzeComplexityResponse, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.analyzeTimeout)
	defer cancel()

	var out AIAnalyzeComplexityResponse
	if err := c.postJSON(callCtx, "/internal/ai/analyze-complexity", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *HTTPAIClient) postJSON(ctx context.Context, path string, reqBody, respBody any) error {
	if c.baseURL == "" {
		return fmt.Errorf("ai service URL is not configured")
	}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal internal AI request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("build internal AI request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		httpReq.Header.Set("X-Internal-API-Key", c.apiKey)
	}
	if reqID := RequestIDFromContext(ctx); reqID != "" {
		httpReq.Header.Set("X-Request-ID", reqID)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &AIError{
				Code:      "UPSTREAM_TIMEOUT",
				Message:   publicAITimeoutMessage,
				Retryable: true,
				Err:       err,
			}
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return &AIError{
				Code:      "UPSTREAM_TIMEOUT",
				Message:   publicAITimeoutMessage,
				Retryable: true,
				Err:       err,
			}
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return fmt.Errorf("call internal AI service %s: %w", path, err)
		}
		return &AIError{
			Code:      "UPSTREAM_UNAVAILABLE",
			Message:   publicAIUnavailableMessage,
			Retryable: true,
			Err:       err,
		}
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read internal AI response: %w", err)
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		aiErr := parseAIErrorResponse(path, resp.StatusCode, resp.Header.Get("Retry-After"), rawBody)
		retryAfter := aiErr.RetryAfterSeconds
		if retryAfter <= 0 {
			retryAfter = 15
		}
		return &RateLimitError{
			RetryAfterSeconds: retryAfter,
			Message:           publicRateLimitMessage,
			UpstreamCode:      aiErr.Code,
			Err:               aiErr.Err,
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAIErrorResponse(path, resp.StatusCode, resp.Header.Get("Retry-After"), rawBody)
	}

	if err := json.Unmarshal(rawBody, respBody); err != nil {
		return fmt.Errorf("decode internal AI response from %s: %w", path, err)
	}
	return nil
}

func parseAIErrorResponse(path string, statusCode int, retryAfterHdr string, rawBody []byte) *AIError {
	retryAfter := 0
	if hdr := strings.TrimSpace(retryAfterHdr); hdr != "" {
		if parsed, convErr := strconv.Atoi(hdr); convErr == nil && parsed > 0 {
			retryAfter = parsed
		}
	}

	code := ""
	aiReqID := "none"
	retryable := false
	var env aiErrorEnvelope
	if err := json.Unmarshal(rawBody, &env); err == nil && env.Error != nil {
		if sanitizedCode := sanitizeSafeLogToken(env.Error.Code); sanitizedCode != "none" {
			code = sanitizedCode
		}
		aiReqID = sanitizeSafeLogToken(env.Error.RequestID)
		retryable = env.Error.Retryable
	}

	if code == "" {
		code = fallbackAIErrorCode(statusCode)
	}

	msg := publicAIMessageForCode(code)
	internalErr := fmt.Errorf("internal AI %s HTTP %d (code=%s ai_request_id=%s retryable=%t)", path, statusCode, code, aiReqID, retryable)

	return &AIError{
		StatusCode:        statusCode,
		Code:              code,
		Message:           msg,
		Retryable:         retryable,
		RetryAfterSeconds: retryAfter,
		Err:               internalErr,
	}
}

func sanitizeSafeLogToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 128 {
		return "none"
	}
	for i := 0; i < len(trimmed); i++ {
		b := trimmed[i]
		isAlphaNum := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
		if !isAlphaNum && b != '.' && b != '_' && b != ':' && b != '-' {
			return "none"
		}
	}
	return trimmed
}

func publicAIMessageForCode(code string) string {
	switch code {
	case "UPSTREAM_RATE_LIMITED":
		return publicRateLimitMessage
	case "UPSTREAM_UNAVAILABLE":
		return publicAIUnavailableMessage
	case "UPSTREAM_TIMEOUT":
		return publicAITimeoutMessage
	case "INVALID_MODEL_OUTPUT":
		return publicAIInvalidOutputMessage
	case "UNSATISFIABLE_REQUEST":
		return publicAIUnsatisfiableMessage
	default:
		return publicAIGenericErrorMessage
	}
}

func fallbackAIErrorCode(statusCode int) string {
	switch statusCode {
	case http.StatusTooManyRequests:
		return "UPSTREAM_RATE_LIMITED"
	case http.StatusGatewayTimeout:
		return "UPSTREAM_TIMEOUT"
	case http.StatusServiceUnavailable:
		return "UPSTREAM_UNAVAILABLE"
	case http.StatusBadGateway:
		return "INVALID_MODEL_OUTPUT"
	case http.StatusUnprocessableEntity:
		return "VALIDATION_ERROR"
	case http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case http.StatusRequestEntityTooLarge:
		return "PAYLOAD_TOO_LARGE"
	default:
		return "INTERNAL_ERROR"
	}
}
