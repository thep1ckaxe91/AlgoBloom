package contracts

import (
	"strings"
	"testing"
)

func validVerifyJob() VerifyJobMessage {
	return VerifyJobMessage{
		JobID: "j", ProblemID: "p", GeneratorCode: "print(1)", ReferenceSolutionCPP: "int main(){}",
		SubtaskTiers: []SubtaskTierPayload{{Tier: 1, MaxN: 10, Points: 100}},
	}
}

func TestVerifyJobValidateOracle(t *testing.T) {
	exact := OraclePayload{ValidatorPy: "v", SmallMaxN: 8, OutputKind: OutputExact, BruteCPP: "b"}
	cases := []struct {
		name    string
		mutate  func(*VerifyJobMessage)
		wantErr string
	}{
		{"no oracle", func(*VerifyJobMessage) {}, ""},
		{"exact", func(m *VerifyJobMessage) { o := exact; m.Oracle = &o }, ""},
		{"float without precision", func(m *VerifyJobMessage) { o := exact; o.OutputKind = OutputFloat; m.Oracle = &o }, ""},
		{"any_valid", func(m *VerifyJobMessage) {
			m.Oracle = &OraclePayload{ValidatorPy: "v", SmallMaxN: 1000, OutputKind: OutputAnyValid, ValidPy: "c"}
		}, ""},
		{"attempt 2", func(m *VerifyJobMessage) { m.Attempt = 2 }, ""},
		{"attempt 3", func(m *VerifyJobMessage) { m.Attempt = 3 }, "attempt"},
		{"attempt -1", func(m *VerifyJobMessage) { m.Attempt = -1 }, "attempt"},
		{"no validator", func(m *VerifyJobMessage) { o := exact; o.ValidatorPy = " "; m.Oracle = &o }, "validator_py"},
		{"small_max_n 0", func(m *VerifyJobMessage) { o := exact; o.SmallMaxN = 0; m.Oracle = &o }, "small_max_n"},
		{"small_max_n 1001", func(m *VerifyJobMessage) { o := exact; o.SmallMaxN = 1001; m.Oracle = &o }, "small_max_n"},
		{"precision 13", func(m *VerifyJobMessage) {
			o := exact
			o.OutputKind, o.FloatPrecision = OutputFloat, 13
			m.Oracle = &o
		}, "float_precision"},
		{"unknown kind", func(m *VerifyJobMessage) { o := exact; o.OutputKind = "interactive"; m.Oracle = &o }, "output_kind"},
		{"exact without brute", func(m *VerifyJobMessage) { o := exact; o.BruteCPP = ""; m.Oracle = &o }, "brute_cpp"},
		{"any_valid without valid_py", func(m *VerifyJobMessage) {
			m.Oracle = &OraclePayload{ValidatorPy: "v", SmallMaxN: 5, OutputKind: OutputAnyValid, BruteCPP: "b"}
		}, "valid_py"},
	}
	for _, c := range cases {
		m := validVerifyJob()
		c.mutate(&m)
		err := m.Validate()
		if c.wantErr == "" && err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
		}
		if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: want error about %q, got %v", c.name, c.wantErr, err)
		}
	}
}

func TestVerifyJobDedupKey(t *testing.T) {
	m := validVerifyJob()
	if m.DedupKey() != "j" || m.GetJobID() != "j" {
		t.Fatalf("attempt 0: %q %q", m.DedupKey(), m.GetJobID())
	}
	m.Attempt = 2
	if m.DedupKey() != "j:attempt:2" || m.GetJobID() != "j" {
		t.Fatalf("attempt 2: %q %q", m.DedupKey(), m.GetJobID())
	}
}
