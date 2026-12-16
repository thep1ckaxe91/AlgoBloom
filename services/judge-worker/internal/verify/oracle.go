package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/thep1ckaxe91/AlgoBloom/services/judge-worker/internal/contracts"
)

// OracleConfig holds the oracle limits. Defaults follow the R10 referee
// (services/ai-service/evaluation/research_r10.py).
type OracleConfig struct {
	SmallTests  int           // small tests compared against the brute force or valid.py
	RefLimit    time.Duration // reference on one small test
	BruteLimit  time.Duration // brute force on one small test
	PythonLimit time.Duration // validator.py or valid.py on one input
	// Budget is shared by both phases: validating the tier inputs during generation and the
	// small-test comparison after the reference passed. Only time spent in the oracle counts.
	Budget time.Duration
}

// DefaultOracleConfig returns the production limits.
func DefaultOracleConfig() OracleConfig {
	return OracleConfig{
		SmallTests:  30,
		RefLimit:    2 * time.Second,
		BruteLimit:  5 * time.Second,
		PythonLimit: 10 * time.Second,
		Budget:      2 * time.Minute,
	}
}

func (c OracleConfig) normalized() OracleConfig {
	d := DefaultOracleConfig()
	if c.SmallTests <= 0 {
		c.SmallTests = d.SmallTests
	}
	if c.RefLimit <= 0 {
		c.RefLimit = d.RefLimit
	}
	if c.BruteLimit <= 0 {
		c.BruteLimit = d.BruteLimit
	}
	if c.PythonLimit <= 0 {
		c.PythonLimit = d.PythonLimit
	}
	if c.Budget <= 0 {
		c.Budget = d.Budget
	}
	return c
}

var errOracleNotWired = errors.New("verify handler has no ScriptRunner for the oracle")

// oracleCheck runs the optional test oracle next to self-verification. It only adds flags; it never
// changes `verified`. A nil *oracleCheck is a no-op, so jobs without `oracle` behave as before.
// The spec was checked by VerifyJobMessage.Validate at ingress.
type oracleCheck struct {
	jobID   string
	spec    contracts.OraclePayload
	cfg     OracleConfig
	builder TestCaseBuilder
	scripts ScriptRunner
	dir     string

	remaining time.Duration // shared budget left
	failed    error         // wiring or setup problem: the result is oracle_status "error"

	validatorPath string
	brutePath     string
	validPath     string

	rejected    []byte
	rejectedWhy string
}

func newOracleCheck(job contracts.VerifyJobMessage, cfg OracleConfig, builder TestCaseBuilder, scripts ScriptRunner, workDir string) *oracleCheck {
	if job.Oracle == nil {
		return nil
	}
	cfg = cfg.normalized()
	oc := &oracleCheck{jobID: job.JobID, spec: *job.Oracle, cfg: cfg, builder: builder, scripts: scripts,
		dir: workDir, remaining: cfg.Budget}
	if scripts == nil || builder == nil {
		oc.failed = errOracleNotWired
	}
	return oc
}

// prepare writes the oracle scripts into the work dir. A write error turns the oracle into "error".
func (oc *oracleCheck) prepare() {
	if oc == nil || oc.failed != nil {
		return
	}
	write := func(name, body string) string {
		if oc.failed != nil {
			return ""
		}
		path := filepath.Join(oc.dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			oc.failed = fmt.Errorf("write %s: %w", name, err)
			return ""
		}
		return path
	}
	oc.validatorPath = write("validator.py", oc.spec.ValidatorPy)
	switch oc.spec.OutputKind {
	case contracts.OutputAnyValid:
		oc.validPath = write("valid.py", oc.spec.ValidPy)
	default:
		oc.brutePath = write("brute.cpp", oc.spec.BruteCPP)
	}
}

// phase bounds ctx by the budget left and charges the elapsed time when done is called.
func (oc *oracleCheck) phase(ctx context.Context) (context.Context, func()) {
	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, oc.remaining)
	return pctx, func() {
		cancel()
		if oc.remaining -= time.Since(start); oc.remaining < 0 {
			oc.remaining = 0
		}
	}
}

// validate runs validator.py on one generated tier input (generation phase, shared budget).
func (oc *oracleCheck) validate(ctx context.Context, input []byte) {
	if oc == nil || oc.failed != nil || oc.remaining <= 0 {
		return
	}
	pctx, done := oc.phase(ctx)
	defer done()
	oc.runValidator(pctx, input)
}

// runValidator keeps the smallest input that validator.py rejects.
func (oc *oracleCheck) runValidator(ctx context.Context, input []byte) {
	if ctx.Err() != nil {
		return
	}
	res, err := oc.scripts.RunPython(ctx, oc.validatorPath, nil, input, oc.cfg.PythonLimit)
	if err != nil || res.Verdict != ScriptReject {
		return
	}
	if oc.rejected == nil || len(input) < len(oc.rejected) {
		oc.rejected = append([]byte(nil), input...)
		oc.rejectedWhy = string(res.Stdout)
	}
}

// finish runs the small-test comparison after the reference passed and returns oracle_status and flags.
// A cancelled ctx (worker shutdown) or a setup error gives "error" without flags.
func (oc *oracleCheck) finish(ctx context.Context, genPath, refBin string, tiers []contracts.SubtaskTierPayload) (contracts.OracleStatus, []contracts.OracleFlag) {
	if oc == nil {
		return "", nil
	}
	if oc.failed != nil {
		log.Printf("[verify] job %s: oracle skipped: %v", oc.jobID, oc.failed)
		return contracts.OracleError, nil
	}
	pctx, done := oc.phase(ctx)
	defer done()

	small := oc.smallInputs(pctx, genPath, smallTestN(oc.spec.SmallMaxN, tiers))
	for _, in := range small {
		oc.runValidator(pctx, in)
	}

	var status contracts.OracleStatus
	var flag *contracts.OracleFlag
	if oc.spec.OutputKind == contracts.OutputAnyValid {
		status, flag = oc.compareAnyValid(pctx, refBin, small)
	} else {
		status, flag = oc.compareBrute(pctx, refBin, small)
	}
	if ctx.Err() != nil {
		return contracts.OracleError, nil
	}
	if oc.failed != nil {
		log.Printf("[verify] job %s: oracle failed: %v", oc.jobID, oc.failed)
		return contracts.OracleError, nil
	}

	var flags []contracts.OracleFlag
	if oc.rejected != nil {
		flags = append(flags, inputInvalidFlag(oc.rejected, oc.rejectedWhy))
	}
	if flag != nil {
		flags = append(flags, *flag)
	}
	return status, flags
}

func (oc *oracleCheck) smallInputs(ctx context.Context, genPath string, n int) [][]byte {
	var out [][]byte
	for seed := 1; seed <= oc.cfg.SmallTests && ctx.Err() == nil; seed++ {
		in, err := oc.builder.GenerateInput(ctx, genPath, n, seed)
		if err == nil && len(bytes.TrimSpace(in)) > 0 {
			out = append(out, in)
		}
	}
	return out
}

// compareBrute: exact and float problems. Reference and brute force must agree on every small test
// where both finish; fewer than half usable tests means the oracle is unusable and raises no flag.
func (oc *oracleCheck) compareBrute(ctx context.Context, refBin string, small [][]byte) (contracts.OracleStatus, *contracts.OracleFlag) {
	bin := filepath.Join(oc.dir, "brute_bin")
	if err := oc.builder.CompileReference(ctx, oc.brutePath, bin); err != nil {
		return contracts.OracleUnusable, nil
	}
	decided, worst := 0, -1
	var refOut, bruteOut []byte
	for i, in := range small {
		if ctx.Err() != nil {
			break
		}
		ref, errRef := oc.builder.RunReference(ctx, refBin, in, oc.cfg.RefLimit)
		brute, errBrute := oc.builder.RunReference(ctx, bin, in, oc.cfg.BruteLimit)
		if errRef != nil || errBrute != nil {
			continue
		}
		decided++
		if !outputsAgree(oc.spec.OutputKind, oc.spec.FloatPrecision, ref, brute) && (worst < 0 || len(in) < len(small[worst])) {
			worst, refOut, bruteOut = i, ref, brute
		}
	}
	if !oracleUsable(decided, len(small)) {
		return contracts.OracleUnusable, nil
	}
	if worst < 0 {
		return contracts.OracleChecked, nil
	}
	f := mismatchFlag(small[worst], refOut, bruteOut)
	return contracts.OracleChecked, &f
}

// compareAnyValid: valid.py must accept the reference output on every small test where it decides.
func (oc *oracleCheck) compareAnyValid(ctx context.Context, refBin string, small [][]byte) (contracts.OracleStatus, *contracts.OracleFlag) {
	inPath := filepath.Join(oc.dir, "small.in")
	outPath := filepath.Join(oc.dir, "small.out")
	decided, worst := 0, -1
	var worstOut []byte
	for i, in := range small {
		if ctx.Err() != nil {
			break
		}
		out, err := oc.builder.RunReference(ctx, refBin, in, oc.cfg.RefLimit)
		if err != nil {
			continue
		}
		if err := os.WriteFile(inPath, in, 0o600); err != nil {
			oc.failed = fmt.Errorf("write small.in: %w", err)
			return contracts.OracleError, nil
		}
		if err := os.WriteFile(outPath, out, 0o600); err != nil {
			oc.failed = fmt.Errorf("write small.out: %w", err)
			return contracts.OracleError, nil
		}
		res, err := oc.scripts.RunPython(ctx, oc.validPath, []string{inPath, outPath}, nil, oc.cfg.PythonLimit)
		if err != nil || res.Verdict == ScriptUnknown {
			continue
		}
		decided++
		if res.Verdict == ScriptReject && (worst < 0 || len(in) < len(small[worst])) {
			worst, worstOut = i, out
		}
	}
	if !oracleUsable(decided, len(small)) {
		return contracts.OracleUnusable, nil
	}
	if worst < 0 {
		return contracts.OracleChecked, nil
	}
	f := rejectsReferenceFlag(small[worst], worstOut)
	return contracts.OracleChecked, &f
}
