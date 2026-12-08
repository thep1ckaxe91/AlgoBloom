package service_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

func TestHTTPAIClient_SplitTimeoutsAndRequestID(t *testing.T) {
	var seenReqID atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenReqID.Store(r.Header.Get("X-Request-ID"))
		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"slug":"s","title":"T","statement_md":"S","input_format_md":"I","output_format_md":"O","constraints_md":"C","target_complexity":"O(N)","sample_cases":[],"subtask_tiers":[],"generator_code":"g","reference_solution_cpp":"r","model_version":"m"}`))
	}))
	defer srv.Close()

	client := service.NewHTTPAIClient(srv.URL, "secret", 400*time.Millisecond, 60*time.Millisecond)

	// AnalyzeComplexity must time out at 60ms and classify as UPSTREAM_TIMEOUT.
	ctx := service.WithRequestID(context.Background(), "req-split-1")
	_, err := client.AnalyzeComplexity(ctx, service.AIAnalyzeComplexityRequest{ProblemTitle: "P"})
	var aiErr *service.AIError
	if !errors.As(err, &aiErr) || aiErr.Code != "UPSTREAM_TIMEOUT" {
		t.Fatalf("expected AIError UPSTREAM_TIMEOUT on analyze timeout, got %v", err)
	}
	if got, _ := seenReqID.Load().(string); got != "req-split-1" {
		t.Fatalf("expected X-Request-ID req-split-1, got %q", got)
	}

	// GenerateProblem uses separate 400ms timeout and succeeds despite 150ms server delay.
	genCtx := service.WithRequestID(context.Background(), "req-split-2")
	resp, err := client.GenerateProblem(genCtx, service.AIGenerateProblemRequest{Tags: []string{"dp"}, Difficulty: 1600})
	if err != nil {
		t.Fatalf("expected GenerateProblem to succeed under 400ms timeout, got %v", err)
	}
	if got, _ := seenReqID.Load().(string); resp.Slug != "s" || got != "req-split-2" {
		t.Fatalf("unexpected response=%+v seenReqID=%q", resp, got)
	}
}

func TestHTTPAIClient_ErrorEnvelopeAnd503Mapping(t *testing.T) {
	tests := []struct {
		name           string
		status         int
		retryAfter     string
		body           string
		wantRateLimit  bool
		wantCode       string
		wantRetryAfter int
	}{
		{
			name:           "503 UPSTREAM_RATE_LIMITED with Retry-After",
			status:         http.StatusServiceUnavailable,
			retryAfter:     "18",
			body:           `{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Quota hit","details":[],"request_id":"r1","retryable":true}}`,
			wantRateLimit:  true,
			wantCode:       "UPSTREAM_RATE_LIMITED",
			wantRetryAfter: 18,
		},
		{
			name:           "503 UPSTREAM_UNAVAILABLE defaults Retry-After to 15",
			status:         http.StatusServiceUnavailable,
			body:           `{"error":{"code":"UPSTREAM_UNAVAILABLE","message":"Provider 503","details":[],"request_id":"r2","retryable":true}}`,
			wantRateLimit:  true,
			wantCode:       "UPSTREAM_UNAVAILABLE",
			wantRetryAfter: 15,
		},
		{
			name:           "429 maps to RateLimitError",
			status:         http.StatusTooManyRequests,
			retryAfter:     "9",
			body:           `{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Slow down","details":[],"request_id":"r3","retryable":true}}`,
			wantRateLimit:  true,
			wantCode:       "UPSTREAM_RATE_LIMITED",
			wantRetryAfter: 9,
		},
		{
			name:     "422 UNSATISFIABLE_REQUEST parses AIError",
			status:   http.StatusUnprocessableEntity,
			body:     `{"error":{"code":"UNSATISFIABLE_REQUEST","message":"Impossible constraints","details":[],"request_id":"r4","retryable":false}}`,
			wantCode: "UNSATISFIABLE_REQUEST",
		},
		{
			name:     "504 UPSTREAM_TIMEOUT parses AIError",
			status:   http.StatusGatewayTimeout,
			body:     `{"error":{"code":"UPSTREAM_TIMEOUT","message":"Timed out","details":[],"request_id":"r5","retryable":true}}`,
			wantCode: "UPSTREAM_TIMEOUT",
		},
		{
			name:     "502 non-JSON falls back by status",
			status:   http.StatusBadGateway,
			body:     "bad gateway upstream",
			wantCode: "INVALID_MODEL_OUTPUT",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := service.NewHTTPAIClient(srv.URL, "secret", time.Second, time.Second)
			_, err := client.GenerateProblem(context.Background(), service.AIGenerateProblemRequest{Tags: []string{"dp"}, Difficulty: 1600})
			if err == nil {
				t.Fatal("expected error, got nil")
			}

			if tc.wantRateLimit {
				var rateErr *service.RateLimitError
				if !errors.As(err, &rateErr) {
					t.Fatalf("expected *RateLimitError, got %T: %v", err, err)
				}
				if rateErr.UpstreamCode != tc.wantCode || rateErr.RetryAfterSeconds != tc.wantRetryAfter {
					t.Fatalf("unexpected RateLimitError: %+v", rateErr)
				}
				return
			}

			var aiErr *service.AIError
			if !errors.As(err, &aiErr) {
				t.Fatalf("expected *AIError, got %T: %v", err, err)
			}
			if aiErr.Code != tc.wantCode {
				t.Fatalf("expected code %q, got %q (err=%v)", tc.wantCode, aiErr.Code, aiErr)
			}
		})
	}
}
