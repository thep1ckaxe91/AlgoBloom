package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
)

// Limits follow the R10 referee (services/ai-service/evaluation/research_r10.py).
const (
	oracleSmallTests   = 30
	oracleRefLimit     = 2 * time.Second
	oracleBruteLimit   = 5 * time.Second
	oraclePythonLimit  = 10 * time.Second
	oracleBudget       = 2 * time.Minute
	oracleNoteInput    = 180
	oracleNoteOutput   = 90
	oracleNoteMax      = 500
	defaultFloatDigits = 6
)

// ScriptResult is the outcome of one Python run: exit code 0 accept, 1 reject, anything else unknown.
type ScriptResult struct {
	Stdout   []byte
	ExitCode int
	TimedOut bool
}

// ScriptRunner runs oracle Python scripts (validator.py, valid.py). LocalTestCaseBuilder implements it.
type ScriptRunner interface {
	RunPython(ctx context.Context, scriptPath string, args []string, stdin []byte, timeout time.Duration) (ScriptResult, error)
}

// oracleCheck runs the optional test oracle next to self-verification. It only adds flags; it never
// changes `verified`. A nil *oracleCheck is a no-op, so jobs without `oracle` behave as before.
type oracleCheck struct {
	spec    contracts.OraclePayload
	builder TestCaseBuilder
	scripts ScriptRunner
	dir     string

	validatorPath string
	rejected      []byte
	rejectedWhy   string
}

func newOracleCheck(job contracts.VerifyJobMessage, builder TestCaseBuilder, scripts ScriptRunner, workDir string) *oracleCheck {
	if job.Oracle == nil || scripts == nil || builder == nil {
		return nil
	}
	oc := &oracleCheck{spec: *job.Oracle, builder: builder, scripts: scripts, dir: workDir}
	if strings.TrimSpace(oc.spec.ValidatorPy) != "" {
		path := filepath.Join(workDir, "validator.py")
		if err := os.WriteFile(path, []byte(oc.spec.ValidatorPy), 0o600); err == nil {
			oc.validatorPath = path
		}
	}
	return oc
}

// validate runs validator.py on one generated input and keeps the smallest rejected one.
func (oc *oracleCheck) validate(ctx context.Context, input []byte) {
	if oc == nil || oc.validatorPath == "" {
		return
	}
	res, err := oc.scripts.RunPython(ctx, oc.validatorPath, nil, input, oraclePythonLimit)
	if err != nil || res.TimedOut || res.ExitCode != 1 {
		return
	}
	if oc.rejected == nil || len(input) < len(oc.rejected) {
		oc.rejected = append([]byte(nil), input...)
		oc.rejectedWhy = string(res.Stdout)
	}
}

// finish runs the small-test comparison after the reference passed and returns oracle_status and flags.
func (oc *oracleCheck) finish(ctx context.Context, genPath, refBin string, tiers []contracts.SubtaskTierPayload) (string, []contracts.OracleFlag) {
	if oc == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, oracleBudget)
	defer cancel()

	small := oc.smallInputs(ctx, genPath, tiers)
	for _, in := range small {
		oc.validate(ctx, in)
	}

	var flags []contracts.OracleFlag
	if oc.rejected != nil {
		flags = append(flags, contracts.OracleFlag{Code: contracts.FlagInputInvalid, Note: clipNote(fmt.Sprintf(
			"The generator printed an input that breaks the statement's constraints. Input: %s | validator says: %s",
			clip(oc.rejected, oracleNoteInput), clip([]byte(oc.rejectedWhy), oracleNoteOutput)))})
	}

	status := contracts.OracleChecked
	var flag *contracts.OracleFlag
	switch {
	case oc.spec.OutputKind == "any_valid" && strings.TrimSpace(oc.spec.ValidPy) != "":
		status, flag = oc.compareAnyValid(ctx, refBin, small)
	case oc.spec.OutputKind != "any_valid" && strings.TrimSpace(oc.spec.BruteCPP) != "":
		status, flag = oc.compareBrute(ctx, refBin, small)
	}
	if flag != nil {
		flags = append(flags, *flag)
	}
	return status, flags
}

func (oc *oracleCheck) smallInputs(ctx context.Context, genPath string, tiers []contracts.SubtaskTierPayload) [][]byte {
	n := oc.spec.SmallMaxN
	for _, t := range tiers {
		if t.MaxN > 0 && t.MaxN < n {
			n = t.MaxN
		}
	}
	if n < 1 {
		n = 1
	}
	var out [][]byte
	for seed := 1; seed <= oracleSmallTests && ctx.Err() == nil; seed++ {
		in, err := oc.builder.GenerateInput(ctx, genPath, n, seed)
		if err == nil && len(bytes.TrimSpace(in)) > 0 {
			out = append(out, in)
		}
	}
	return out
}

// compareBrute: exact and float problems. Reference and brute force must agree on every small test
// where both finish; fewer than half usable tests means the oracle is unusable and raises no flag.
func (oc *oracleCheck) compareBrute(ctx context.Context, refBin string, small [][]byte) (string, *contracts.OracleFlag) {
	src := filepath.Join(oc.dir, "brute.cpp")
	bin := filepath.Join(oc.dir, "brute_bin")
	if err := os.WriteFile(src, []byte(oc.spec.BruteCPP), 0o600); err != nil {
		return contracts.OracleError, nil
	}
	if err := oc.builder.CompileReference(ctx, src, bin); err != nil {
		return contracts.OracleUnusable, nil
	}
	precision := oc.spec.FloatPrecision
	if precision <= 0 {
		precision = defaultFloatDigits
	}
	usable, worst := 0, -1
	var refOut, bruteOut []byte
	for i, in := range small {
		ref, errRef := oc.builder.RunReference(ctx, refBin, in, oracleRefLimit)
		brute, errBrute := oc.builder.RunReference(ctx, bin, in, oracleBruteLimit)
		if errRef != nil || errBrute != nil {
			continue
		}
		usable++
		same := sameTokens(ref, brute)
		if oc.spec.OutputKind == "float" {
			same = floatsMatch(ref, brute, precision)
		}
		if !same && (worst < 0 || len(in) < len(small[worst])) {
			worst, refOut, bruteOut = i, ref, brute
		}
	}
	if usable == 0 || usable*2 < len(small) {
		return contracts.OracleUnusable, nil
	}
	if worst < 0 {
		return contracts.OracleChecked, nil
	}
	return contracts.OracleChecked, &contracts.OracleFlag{Code: contracts.FlagOracleMismatch, Note: clipNote(fmt.Sprintf(
		"On a small generated test the reference solution's output differs from an independent brute force "+
			"written from the statement. Input: %s | reference prints: %s | brute force prints: %s",
		clip(small[worst], oracleNoteInput), clip(refOut, oracleNoteOutput), clip(bruteOut, oracleNoteOutput)))}
}

// compareAnyValid: valid.py must accept the reference output on every small test where it decides.
func (oc *oracleCheck) compareAnyValid(ctx context.Context, refBin string, small [][]byte) (string, *contracts.OracleFlag) {
	script := filepath.Join(oc.dir, "valid.py")
	if err := os.WriteFile(script, []byte(oc.spec.ValidPy), 0o600); err != nil {
		return contracts.OracleError, nil
	}
	decided, worst := 0, -1
	var worstOut []byte
	for i, in := range small {
		out, err := oc.builder.RunReference(ctx, refBin, in, oracleRefLimit)
		if err != nil {
			continue
		}
		inPath := filepath.Join(oc.dir, "small.in")
		outPath := filepath.Join(oc.dir, "small.out")
		if os.WriteFile(inPath, in, 0o600) != nil || os.WriteFile(outPath, out, 0o600) != nil {
			return contracts.OracleError, nil
		}
		res, err := oc.scripts.RunPython(ctx, script, []string{inPath, outPath}, nil, oraclePythonLimit)
		if err != nil || res.TimedOut || (res.ExitCode != 0 && res.ExitCode != 1) {
			continue
		}
		decided++
		if res.ExitCode == 1 && (worst < 0 || len(in) < len(small[worst])) {
			worst, worstOut = i, out
		}
	}
	if decided == 0 || decided*2 < len(small) {
		return contracts.OracleUnusable, nil
	}
	if worst < 0 {
		return contracts.OracleChecked, nil
	}
	return contracts.OracleChecked, &contracts.OracleFlag{Code: contracts.FlagOracleRejectsReference, Note: clipNote(fmt.Sprintf(
		"On a small generated test an independent answer checker written from the statement rejects the "+
			"reference solution's output. Input: %s | reference prints: %s",
		clip(small[worst], oracleNoteInput), clip(worstOut, oracleNoteOutput)))}
}

func sameTokens(a, b []byte) bool {
	fa, fb := bytes.Fields(a), bytes.Fields(b)
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		if !bytes.Equal(fa[i], fb[i]) {
			return false
		}
	}
	return true
}

// floatsMatch mirrors DMOJ `floats` (absolute or relative error up to 10^-precision, empty lines ignored).
func floatsMatch(output, answer []byte, precision int) bool {
	lines := func(b []byte) [][]byte {
		var out [][]byte
		for _, l := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(l)) > 0 {
				out = append(out, l)
			}
		}
		return out
	}
	outLines, ansLines := lines(output), lines(answer)
	if len(outLines) != len(ansLines) {
		return false
	}
	eps := math.Pow(10, -float64(precision))
	for i := range outLines {
		got, want := bytes.Fields(outLines[i]), bytes.Fields(ansLines[i])
		if len(got) != len(want) {
			return false
		}
		for j := range got {
			w, errW := strconv.ParseFloat(string(want[j]), 64)
			if errW != nil {
				if !bytes.Equal(got[j], want[j]) {
					return false
				}
				continue
			}
			g, errG := strconv.ParseFloat(string(got[j]), 64)
			if errG != nil || math.IsNaN(g) {
				return false
			}
			if !(math.Abs(g-w) <= eps || (math.Abs(w) >= eps && math.Abs(1-g/w) <= eps)) {
				return false
			}
		}
	}
	return true
}

func clip(b []byte, limit int) string {
	s := strings.ToValidUTF8(string(b), "?")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "…"
}

func clipNote(s string) string {
	if utf8.RuneCountInString(s) <= oracleNoteMax {
		return s
	}
	return string([]rune(s)[:oracleNoteMax])
}

// RunPython runs `python3 -I script args...` with stdin and a wall-clock limit.
func (b *LocalTestCaseBuilder) RunPython(ctx context.Context, scriptPath string, args []string, stdin []byte, timeout time.Duration) (ScriptResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, b.PythonBin, append([]string{"-I", scriptPath}, args...)...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &stdout, max: 8192}
	err := cmd.Run()
	if runCtx.Err() != nil {
		return ScriptResult{TimedOut: true}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ScriptResult{Stdout: stdout.Bytes(), ExitCode: exitErr.ExitCode()}, nil
	}
	if err != nil {
		return ScriptResult{}, err
	}
	return ScriptResult{Stdout: stdout.Bytes()}, nil
}
