package service_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestHTTPAIClient_SanitizesRawUpstreamAndTransportErrors(t *testing.T) {
	// 1) Non-JSON 503/429 raw body must NOT leak into RateLimitError.Message.
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "14")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("<html>nginx 503 http://ai-service:8001/internal/ai/analyze-complexity secret-upstream-trace</html>"))
		}))
		client := service.NewHTTPAIClient(srv.URL, "secret", time.Second, time.Second)
		_, err := client.AnalyzeComplexity(context.Background(), service.AIAnalyzeComplexityRequest{ProblemTitle: "P"})
		srv.Close()

		var rateErr *service.RateLimitError
		if !errors.As(err, &rateErr) {
			t.Fatalf("status %d: expected *RateLimitError, got %T: %v", status, err, err)
		}
		for _, forbidden := range []string{"<html>", "nginx", "http://", "/internal/ai/", "secret-upstream-trace"} {
			if strings.Contains(rateErr.Error(), forbidden) {
				t.Fatalf("status %d: RateLimitError.Error() leaked %q: %q", status, forbidden, rateErr.Error())
			}
		}
		if rateErr.RetryAfterSeconds != 14 || rateErr.Err == nil {
			t.Fatalf("expected RetryAfterSeconds=14 and internal Err preserved, got %+v", rateErr)
		}
		for _, forbidden := range []string{"<html>", "nginx", "secret-upstream-trace"} {
			if strings.Contains(rateErr.Err.Error(), forbidden) {
				t.Fatalf("status %d: internal RateLimitError.Err leaked raw upstream body %q: %q", status, forbidden, rateErr.Err.Error())
			}
		}
	}

	// 2) Non-JSON 502/500 raw body must NOT leak into AIError.Message or AIError.Err.
	srv502 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("proxy trace: http://10.0.0.5:8001/internal/ai/generate-problem raw-stack"))
	}))
	client502 := service.NewHTTPAIClient(srv502.URL, "secret", time.Second, time.Second)
	_, err502 := client502.GenerateProblem(context.Background(), service.AIGenerateProblemRequest{Tags: []string{"dp"}, Difficulty: 1600})
	srv502.Close()

	var aiErr502 *service.AIError
	if !errors.As(err502, &aiErr502) || aiErr502.Code != "INVALID_MODEL_OUTPUT" {
		t.Fatalf("expected AIError INVALID_MODEL_OUTPUT, got %v", err502)
	}
	for _, forbidden := range []string{"proxy trace", "10.0.0.5", "http://", "/internal/ai/", "raw-stack"} {
		if strings.Contains(aiErr502.Message, forbidden) {
			t.Fatalf("AIError.Message leaked %q: %q", forbidden, aiErr502.Message)
		}
	}
	for _, forbidden := range []string{"proxy trace", "10.0.0.5", "raw-stack"} {
		if strings.Contains(aiErr502.Err.Error(), forbidden) {
			t.Fatalf("AIError.Err leaked raw upstream body %q: %q", forbidden, aiErr502.Err.Error())
		}
	}

	// 3) Transport connection refused must NOT expose host:port or dial tcp error in AIError.Message.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	clientDown := service.NewHTTPAIClient(closedURL, "secret", time.Second, time.Second)
	_, errDown := clientDown.GenerateProblem(context.Background(), service.AIGenerateProblemRequest{Tags: []string{"dp"}, Difficulty: 1600})
	var aiErrDown *service.AIError
	if !errors.As(errDown, &aiErrDown) || aiErrDown.Code != "UPSTREAM_UNAVAILABLE" {
		t.Fatalf("expected AIError UPSTREAM_UNAVAILABLE, got %v", errDown)
	}
	for _, forbidden := range []string{"127.0.0.1", "http://", "dial tcp", "connection refused", "/internal/ai/"} {
		if strings.Contains(aiErrDown.Message, forbidden) {
			t.Fatalf("AIError.Message leaked transport detail %q: %q", forbidden, aiErrDown.Message)
		}
	}
	if aiErrDown.Err == nil {
		t.Fatal("expected internal Err preserved on transport error for server logs")
	}

	// 4) Valid JSON envelope UNSATISFIABLE_REQUEST with sensitive payload uses static safe Message and logs only controlled metadata.
	srv422 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"code":"UNSATISFIABLE_REQUEST","message":"Bearer sk-live-secret-999 prompt leak","details":[{"field":"prompt","reason":"sensitive-999"}],"request_id":"ai-req-422","retryable":false}}`))
	}))
	defer srv422.Close()
	client422 := service.NewHTTPAIClient(srv422.URL, "secret", time.Second, time.Second)
	_, err422 := client422.GenerateProblem(context.Background(), service.AIGenerateProblemRequest{Tags: []string{"dp"}, Difficulty: 1600})
	var aiErr422 *service.AIError
	if !errors.As(err422, &aiErr422) || aiErr422.Code != "UNSATISFIABLE_REQUEST" {
		t.Fatalf("expected AIError UNSATISFIABLE_REQUEST, got %v", err422)
	}
	for _, forbidden := range []string{"sk-live-secret-999", "sensitive-999", "prompt leak"} {
		if strings.Contains(aiErr422.Message, forbidden) || strings.Contains(aiErr422.Err.Error(), forbidden) {
			t.Fatalf("UNSATISFIABLE_REQUEST leaked sensitive envelope data %q (msg=%q err=%q)", forbidden, aiErr422.Message, aiErr422.Err.Error())
		}
	}
	if !strings.Contains(aiErr422.Err.Error(), "ai_request_id=ai-req-422") || !strings.Contains(aiErr422.Err.Error(), "HTTP 422") {
		t.Fatalf("expected controlled metadata in internal Err, got %q", aiErr422.Err.Error())
	}
}
