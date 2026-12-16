package service

import (
	"context"
	"log"
	"strings"
	"time"

	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

// DefaultAIOracleTimeout bounds POST /internal/ai/test-oracle (one model call, like generate but shorter output).
const DefaultAIOracleTimeout = 180 * time.Second

// Job payload keys written by the oracle and revision steps (jobs.payload JSONB).
const (
	payloadKeyAIRequest = "ai_request"
	payloadKeyOracle    = "oracle"
)

// AITestOracleProblem is the part of a generated problem sent to POST /internal/ai/test-oracle.
// The reference solution and generator are never sent. Sample cases go whole (the request schema
// requires sample_cases[].output); the AI service strips the outputs before the model sees them.
type AITestOracleProblem struct {
	Title            string            `json:"title"`
	StatementMD      string            `json:"statement_md"`
	InputFormatMD    string            `json:"input_format_md"`
	OutputFormatMD   string            `json:"output_format_md"`
	ConstraintsMD    string            `json:"constraints_md"`
	TargetComplexity string            `json:"target_complexity,omitempty"`
	SampleCases      []repo.SampleCase `json:"sample_cases"`
}

// AITestOracleRequest matches services/ai-service/schemas/test-oracle.request.schema.json.
type AITestOracleRequest struct {
	Problem AITestOracleProblem `json:"problem"`
}

// AITestOracleResponse matches services/ai-service/schemas/test-oracle.response.schema.json.
type AITestOracleResponse struct {
	ValidatorPy  string `json:"validator_py"`
	SmallMaxN    int    `json:"small_max_n"`
	Approach     string `json:"approach"`
	BruteCPP     string `json:"brute_cpp,omitempty"`
	ValidPy      string `json:"valid_py,omitempty"`
	OutputKind   string `json:"output_kind"`
	ModelVersion string `json:"model_version"`
}

// TestOracle invokes POST /internal/ai/test-oracle. The caller's deadline wins; without one the
// call is bounded by DefaultAIOracleTimeout (the HTTP client itself has no timeout).
func (c *HTTPAIClient) TestOracle(ctx context.Context, req AITestOracleRequest) (*AITestOracleResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultAIOracleTimeout)
		defer cancel()
	}
	var out AITestOracleResponse
	if err := c.postJSON(ctx, "/internal/ai/test-oracle", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type oracleConfig struct {
	enabled bool
	timeout time.Duration
}

// WithOracle turns on the test-oracle call after generate-problem (off by default: verify behaves as before).
// The call runs inside the generation slot (AI_MAX_CONCURRENT_GENERATIONS), so with the oracle on a
// slot is held for up to the generate timeout plus this timeout. That keeps backpressure on the AI
// service but lowers generation throughput.
func (o *Orchestrator) WithOracle(enabled bool, timeout time.Duration) *Orchestrator {
	o.oracle.enabled = enabled
	if timeout <= 0 {
		timeout = DefaultAIOracleTimeout
	}
	o.oracle.timeout = timeout
	return o
}

// toVerifyOracle keeps only a usable oracle; anything else means verify runs without one.
// maxOracleSmallN matches verify_jobs.oracle.small_max_n; the judge rejects larger values at ingress.
const maxOracleSmallN = 1000

func toVerifyOracle(resp *AITestOracleResponse) *gwredis.OraclePayload {
	if resp == nil || strings.TrimSpace(resp.ValidatorPy) == "" || resp.SmallMaxN < 1 || resp.SmallMaxN > maxOracleSmallN {
		return nil
	}
	out := &gwredis.OraclePayload{
		ValidatorPy: resp.ValidatorPy,
		SmallMaxN:   resp.SmallMaxN,
		OutputKind:  resp.OutputKind,
	}
	// Only the program for this output kind goes on: the other one is never run.
	switch resp.OutputKind {
	case "exact", "float":
		if strings.TrimSpace(resp.BruteCPP) == "" {
			return nil
		}
		out.BruteCPP = resp.BruteCPP
	case "any_valid":
		if strings.TrimSpace(resp.ValidPy) == "" {
			return nil
		}
		out.ValidPy = resp.ValidPy
	default:
		return nil
	}
	return out
}

// fetchOracle calls test-oracle for a freshly generated problem. Errors and timeouts only log:
// generation never fails because of the oracle.
func (o *Orchestrator) fetchOracle(bgCtx context.Context, reqID, jobID string, generated *AIGenerateProblemResponse) *gwredis.OraclePayload {
	if !o.oracle.enabled || generated == nil {
		return nil
	}
	timeout := o.oracle.timeout
	if timeout <= 0 {
		timeout = DefaultAIOracleTimeout
	}
	ctx, cancel := context.WithTimeout(WithRequestID(bgCtx, reqID), timeout)
	defer cancel()
	resp, err := o.aiClient.TestOracle(ctx, AITestOracleRequest{Problem: AITestOracleProblem{
		Title:            generated.Title,
		StatementMD:      generated.StatementMD,
		InputFormatMD:    generated.InputFormatMD,
		OutputFormatMD:   generated.OutputFormatMD,
		ConstraintsMD:    generated.ConstraintsMD,
		TargetComplexity: generated.TargetComplexity,
		SampleCases:      nonNilSamples(generated.SampleCases),
	}})
	if err != nil {
		log.Printf("[orchestration] test-oracle for job %s skipped (request_id=%s): %v", jobID, reqID, internalErrorDetail(err))
		return nil
	}
	oracle := toVerifyOracle(resp)
	if oracle == nil {
		kind := ""
		if resp != nil {
			kind = resp.OutputKind
		}
		log.Printf("[orchestration] test-oracle for job %s returned no usable oracle (kind=%q)", jobID, kind)
	}
	return oracle
}

// nonNilSamples sends sample_cases as [] rather than null.
func nonNilSamples(cases []repo.SampleCase) []repo.SampleCase {
	if cases == nil {
		return []repo.SampleCase{}
	}
	return cases
}

// withVerifyState returns the job payload plus what later steps need (re-verify after a revision).
// It is written in the transaction that saves the generated problem.
func withVerifyState(jobPayload map[string]any, aiReq AIGenerateProblemRequest, oracle *gwredis.OraclePayload) map[string]any {
	out := make(map[string]any, len(jobPayload)+2)
	for k, v := range jobPayload {
		out[k] = v
	}
	out[payloadKeyAIRequest] = aiReq
	if oracle != nil {
		out[payloadKeyOracle] = oracle
	}
	return out
}
