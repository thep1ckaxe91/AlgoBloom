package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewResultKeepsOnlyReviewFields(t *testing.T) {
	var in map[string]any
	if err := json.Unmarshal([]byte(`{
		"verified": true, "tiers_passed": 4, "review_tier": "yellow", "problem_status": "PENDING_REVIEW",
		"oracle_status": "checked", "subtask_benchmarks": [{"tier": 1}],
		"oracle_flags": [{"code": "ORACLE_MISMATCH", "note": "Input: 3", "stderr": "/tmp/verify-1/brute.cpp"}],
		"revisions": [{"attempt": 1, "outcome": "reverify", "trigger": ["REFERENCE_COMPILE_ERROR"],
			"raw": "g++: /tmp/verify-1/reference.cpp", "failures": [{"check": "reference_compile_error", "stderr": "g++"}]}]
	}`), &in); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(reviewResult(in))
	got := string(raw)
	for _, leaked := range []string{"subtask_benchmarks", "stderr", "/tmp/", "g++", "raw"} {
		if strings.Contains(got, leaked) {
			t.Errorf("review result leaks %q: %s", leaked, got)
		}
	}
	for _, kept := range []string{`"review_tier":"yellow"`, `"problem_status":"PENDING_REVIEW"`, `"note":"Input: 3"`,
		`"check":"reference_compile_error"`, `"outcome":"reverify"`, `"tiers_passed":4`} {
		if !strings.Contains(got, kept) {
			t.Errorf("review result drops %s: %s", kept, got)
		}
	}
	if reviewResult(nil) != nil {
		t.Error("nil result stays nil")
	}
}
