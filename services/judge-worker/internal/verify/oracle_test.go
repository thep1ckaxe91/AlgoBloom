package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/runner"
)

// oracleBuilder: inputs are "<maxN> <seed>"; the reference echoes the input, the brute force runs bruteFn.
type oracleBuilder struct {
	fakeBuilder
	bruteCompileErr error
	bruteFn         func(in []byte) ([]byte, error)
}

func (b *oracleBuilder) CompileReference(ctx context.Context, src, bin string) error {
	if strings.HasSuffix(src, "brute.cpp") && b.bruteCompileErr != nil {
		return b.bruteCompileErr
	}
	return b.fakeBuilder.CompileReference(ctx, src, bin)
}

func (b *oracleBuilder) RunReference(ctx context.Context, bin string, in []byte, limit time.Duration) ([]byte, error) {
	if strings.HasSuffix(bin, "brute_bin") && b.bruteFn != nil {
		return b.bruteFn(in)
	}
	return b.fakeBuilder.RunReference(ctx, bin, in, limit)
}

// fakeScripts: validator.py rejects inputs whose first number exceeds maxValid; valid.py runs validFn.
type fakeScripts struct {
	maxValid int
	validFn  func(out []byte) int
	calls    int
}

func (s *fakeScripts) RunPython(_ context.Context, script string, args []string, stdin []byte, _ time.Duration) (ScriptResult, error) {
	s.calls++
	if strings.HasSuffix(script, "valid.py") {
		out, err := os.ReadFile(args[1])
		if err != nil {
			return ScriptResult{}, err
		}
		return ScriptResult{ExitCode: s.validFn(out)}, nil
	}
	var n int
	_, _ = fmt.Sscan(string(stdin), &n)
	if s.maxValid > 0 && n > s.maxValid {
		return ScriptResult{ExitCode: 1, Stdout: []byte("N too large")}, nil
	}
	return ScriptResult{}, nil
}

func acGrader() *fakeGrader {
	return &fakeGrader{result: runner.ParsedRun{Status: "AC", Score: 100, SubtaskTimings: []contracts.SubtaskTimingPayload{
		{Tier: 1, MaxN: 100, Status: "AC", TotalCases: 2}, {Tier: 2, MaxN: 1000, Status: "AC", TotalCases: 2},
		{Tier: 3, MaxN: 10000, Status: "AC", TotalCases: 2}, {Tier: 4, MaxN: 100000, Status: "AC", TotalCases: 2},
	}}}
}

func oracleJob(o contracts.OraclePayload) contracts.VerifyJobMessage {
	job := sampleVerifyJob()
	job.Attempt = 1
	job.Oracle = &o
	return job
}

func runOracle(t *testing.T, b *oracleBuilder, s *fakeScripts, g *fakeGrader, job contracts.VerifyJobMessage) contracts.VerifyResultMessage {
	t.Helper()
	h := &Handler{ProblemsDir: t.TempDir(), CasesPerTier: 2, Builder: b, Grader: g, Scripts: s,
		Now: func() time.Time { return time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC) }}
	return h.Handle(context.Background(), job)
}

func exactOracle() contracts.OraclePayload {
	return contracts.OraclePayload{ValidatorPy: "import sys\n", SmallMaxN: 8, OutputKind: "exact", BruteCPP: "int main(){}"}
}

func TestOracle_AbsentKeepsOldResult(t *testing.T) {
	res := runOracle(t, &oracleBuilder{}, &fakeScripts{}, acGrader(), sampleVerifyJob())
	if !res.Verified || res.OracleStatus != "" || res.OracleFlags != nil || res.Attempt != 0 {
		t.Fatalf("job without oracle must not carry oracle fields: %+v", res)
	}
}

func TestOracle_AgreementNoFlags(t *testing.T) {
	b := &oracleBuilder{bruteFn: func(in []byte) ([]byte, error) { return in, nil }}
	s := &fakeScripts{}
	res := runOracle(t, b, s, acGrader(), oracleJob(exactOracle()))
	if !res.Verified || res.OracleStatus != contracts.OracleChecked || len(res.OracleFlags) != 0 || res.Attempt != 1 {
		t.Fatalf("expected checked without flags, attempt echoed: %+v", res)
	}
	// 8 tier inputs + 30 small inputs through the validator.
	if s.calls != 8+oracleSmallTests {
		t.Fatalf("validator calls = %d", s.calls)
	}
}

func TestOracle_MismatchFlagsSmallestInput(t *testing.T) {
	b := &oracleBuilder{bruteFn: func(in []byte) ([]byte, error) {
		var n, seed int
		_, _ = fmt.Sscan(string(in), &n, &seed)
		if seed >= 7 {
			return []byte("wrong"), nil
		}
		return in, nil
	}}
	res := runOracle(t, b, &fakeScripts{}, acGrader(), oracleJob(exactOracle()))
	if !res.Verified || len(res.OracleFlags) != 1 || res.OracleFlags[0].Code != contracts.FlagOracleMismatch {
		t.Fatalf("expected one ORACLE_MISMATCH: %+v", res)
	}
	note := res.OracleFlags[0].Note
	if !strings.Contains(note, "Input: 8 7") || !strings.Contains(note, "brute force prints: wrong") {
		t.Fatalf("note should show the smallest mismatching test (seed 7): %q", note)
	}
}

func TestOracle_BruteCompileErrorIsUnusableWithoutFlags(t *testing.T) {
	b := &oracleBuilder{bruteCompileErr: errors.New("g++ failed")}
	res := runOracle(t, b, &fakeScripts{}, acGrader(), oracleJob(exactOracle()))
	if !res.Verified || res.OracleStatus != contracts.OracleUnusable || len(res.OracleFlags) != 0 {
		t.Fatalf("broken brute force must not flag the problem: %+v", res)
	}
}

func TestOracle_BruteFailingMostTestsIsUnusable(t *testing.T) {
	b := &oracleBuilder{bruteFn: func([]byte) ([]byte, error) { return nil, errors.New("TLE") }}
	res := runOracle(t, b, &fakeScripts{}, acGrader(), oracleJob(exactOracle()))
	if res.OracleStatus != contracts.OracleUnusable || len(res.OracleFlags) != 0 {
		t.Fatalf("expected unusable without flags: %+v", res)
	}
}

func TestOracle_ValidatorRejectsGeneratedInput(t *testing.T) {
	b := &oracleBuilder{bruteFn: func(in []byte) ([]byte, error) { return in, nil }}
	res := runOracle(t, b, &fakeScripts{maxValid: 5000}, acGrader(), oracleJob(exactOracle()))
	if len(res.OracleFlags) != 1 || res.OracleFlags[0].Code != contracts.FlagInputInvalid {
		t.Fatalf("expected INPUT_INVALID: %+v", res)
	}
	if note := res.OracleFlags[0].Note; !strings.Contains(note, "Input: 10000 3001") || !strings.Contains(note, "N too large") {
		t.Fatalf("note should show the smallest rejected input: %q", note)
	}
}

func TestOracle_AnyValidRejectsReference(t *testing.T) {
	o := contracts.OraclePayload{ValidatorPy: "import sys\n", SmallMaxN: 8, OutputKind: "any_valid", ValidPy: "import sys\n"}
	s := &fakeScripts{validFn: func(out []byte) int {
		if bytes.HasSuffix(bytes.TrimSpace(out), []byte(" 4")) {
			return 1
		}
		return 0
	}}
	res := runOracle(t, &oracleBuilder{}, s, acGrader(), oracleJob(o))
	if len(res.OracleFlags) != 1 || res.OracleFlags[0].Code != contracts.FlagOracleRejectsReference ||
		!strings.Contains(res.OracleFlags[0].Note, "Input: 8 4") {
		t.Fatalf("expected ORACLE_REJECTS_REFERENCE on seed 4: %+v", res)
	}
}

func TestOracle_SkippedWhenReferenceFails(t *testing.T) {
	g := &fakeGrader{result: runner.ParsedRun{Status: "TLE"}}
	res := runOracle(t, &oracleBuilder{}, &fakeScripts{}, g, oracleJob(exactOracle()))
	if res.Verified || res.OracleStatus != "" || res.OracleFlags != nil || res.Attempt != 1 {
		t.Fatalf("failed verification carries no oracle result but echoes attempt: %+v", res)
	}
}

func TestFloatsMatch(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.0000001\n", "1.0\n", true},
		{"1.1\n", "1.0\n", false},
		{"3 2.5\n\n", "3 2.5000004", true},
		{"3 2.5", "3 2.5 1", false},
		{"abc", "abc", true},
		{"nan", "1.0", false},
		{"1000000.5", "1000000.0", true},
	}
	for _, c := range cases {
		if got := floatsMatch([]byte(c.a), []byte(c.b), 6); got != c.want {
			t.Errorf("floatsMatch(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestLocalRunPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "v.py")
	code := "import sys\nn=int(sys.stdin.read())\nprint('bad' if n>5 else 'ok')\nsys.exit(1 if n>5 else 0)\n"
	if err := os.WriteFile(script, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	b := &LocalTestCaseBuilder{PythonBin: py}
	ok, err := b.RunPython(context.Background(), script, nil, []byte("3"), 5*time.Second)
	if err != nil || ok.ExitCode != 0 || ok.TimedOut {
		t.Fatalf("accept: %+v %v", ok, err)
	}
	bad, err := b.RunPython(context.Background(), script, nil, []byte("9"), 5*time.Second)
	if err != nil || bad.ExitCode != 1 || strings.TrimSpace(string(bad.Stdout)) != "bad" {
		t.Fatalf("reject: %+v %v", bad, err)
	}
	if err := os.WriteFile(script, []byte("while True: pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	slow, err := b.RunPython(context.Background(), script, nil, nil, 300*time.Millisecond)
	if err != nil || !slow.TimedOut {
		t.Fatalf("timeout: %+v %v", slow, err)
	}
}
