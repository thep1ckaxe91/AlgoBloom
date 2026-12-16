package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// toVerifyOracle forwards only oracles the judge accepts at ingress (verify_jobs.oracle bounds).
func TestToVerifyOracleBounds(t *testing.T) {
	base := func() *AITestOracleResponse {
		return &AITestOracleResponse{ValidatorPy: "v", SmallMaxN: 8, OutputKind: "exact", BruteCPP: "b"}
	}
	cases := []struct {
		name   string
		mutate func(*AITestOracleResponse)
		keep   bool
	}{
		{"exact", func(*AITestOracleResponse) {}, true},
		{"small_max_n 1000", func(r *AITestOracleResponse) { r.SmallMaxN = 1000 }, true},
		{"small_max_n 1001", func(r *AITestOracleResponse) { r.SmallMaxN = 1001 }, false},
		{"small_max_n 0", func(r *AITestOracleResponse) { r.SmallMaxN = 0 }, false},
		{"small_max_n negative", func(r *AITestOracleResponse) { r.SmallMaxN = -5 }, false},
		{"float", func(r *AITestOracleResponse) { r.OutputKind = "float" }, true},
		{"float without brute", func(r *AITestOracleResponse) { r.OutputKind, r.BruteCPP = "float", "" }, false},
		{"float with only valid_py", func(r *AITestOracleResponse) { r.OutputKind, r.BruteCPP, r.ValidPy = "float", "", "c" }, false},
		{"no validator", func(r *AITestOracleResponse) { r.ValidatorPy = " " }, false},
		{"exact without brute", func(r *AITestOracleResponse) { r.BruteCPP = "" }, false},
		{"any_valid", func(r *AITestOracleResponse) { r.OutputKind, r.BruteCPP, r.ValidPy = "any_valid", "", "c" }, true},
		{"any_valid without valid_py", func(r *AITestOracleResponse) { r.OutputKind = "any_valid" }, false},
		{"unknown kind", func(r *AITestOracleResponse) { r.OutputKind = "interactive" }, false},
	}
	for _, c := range cases {
		r := base()
		c.mutate(r)
		if got := toVerifyOracle(r) != nil; got != c.keep {
			t.Errorf("%s: forwarded=%v, want %v", c.name, got, c.keep)
		}
	}
	if toVerifyOracle(nil) != nil {
		t.Error("nil response must give no oracle")
	}
}

// When the model returns both programs, only the one for output_kind is forwarded.
func TestToVerifyOracleKeepsOnlyKindProgram(t *testing.T) {
	both := func(kind string) *AITestOracleResponse {
		return &AITestOracleResponse{ValidatorPy: "v", SmallMaxN: 8, OutputKind: kind, BruteCPP: "b", ValidPy: "c"}
	}
	for _, kind := range []string{"exact", "float"} {
		got := toVerifyOracle(both(kind))
		if got == nil || got.BruteCPP != "b" || got.ValidPy != "" || got.OutputKind != kind {
			t.Errorf("%s: %+v", kind, got)
		}
	}
	got := toVerifyOracle(both("any_valid"))
	if got == nil || got.ValidPy != "c" || got.BruteCPP != "" {
		t.Errorf("any_valid: %+v", got)
	}
}

type captureOracleAI struct {
	AIClient
	req AITestOracleRequest
}

func (c *captureOracleAI) TestOracle(_ context.Context, req AITestOracleRequest) (*AITestOracleResponse, error) {
	c.req = req
	return nil, nil
}

// A generated problem without samples is sent as "sample_cases": [] (the schema wants an array).
func TestFetchOracleSendsEmptySampleArray(t *testing.T) {
	ai := &captureOracleAI{}
	o := &Orchestrator{aiClient: ai}
	o.WithOracle(true, time.Second)
	o.fetchOracle(context.Background(), "req", "job", &AIGenerateProblemResponse{Title: "t"})
	raw, err := json.Marshal(ai.req)
	if err != nil || !strings.Contains(string(raw), `"sample_cases":[]`) {
		t.Fatalf("request body %s (%v)", raw, err)
	}
}

type nilOracleAI struct{ AIClient }

func (nilOracleAI) TestOracle(context.Context, AITestOracleRequest) (*AITestOracleResponse, error) {
	return nil, nil
}

// A client that answers (nil, nil) must not panic: the oracle never fails generation.
func TestFetchOracleNilResponse(t *testing.T) {
	o := &Orchestrator{aiClient: nilOracleAI{}}
	o.WithOracle(true, time.Second)
	if got := o.fetchOracle(context.Background(), "req", "job", &AIGenerateProblemResponse{}); got != nil {
		t.Fatalf("expected no oracle, got %+v", got)
	}
}
