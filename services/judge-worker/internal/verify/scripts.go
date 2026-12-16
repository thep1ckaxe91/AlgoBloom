package verify

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
)

// ScriptVerdict is the decision of one oracle Python script (validator.py, valid.py).
type ScriptVerdict uint8

const (
	// ScriptUnknown: crashed, timed out or exited with a code other than 0 and 1; no decision.
	ScriptUnknown ScriptVerdict = iota
	// ScriptAccept: exit code 0.
	ScriptAccept
	// ScriptReject: exit code 1.
	ScriptReject
)

func verdictFromExit(code int) ScriptVerdict {
	switch code {
	case 0:
		return ScriptAccept
	case 1:
		return ScriptReject
	default:
		return ScriptUnknown
	}
}

// ScriptResult is the outcome of one Python run. TimedOut means the script's own limit ran out.
type ScriptResult struct {
	Stdout   []byte
	Verdict  ScriptVerdict
	TimedOut bool
}

// ScriptRunner runs oracle Python scripts. LocalTestCaseBuilder implements it.
type ScriptRunner interface {
	RunPython(ctx context.Context, scriptPath string, args []string, stdin []byte, timeout time.Duration) (ScriptResult, error)
}

// RunPython runs `python3 -I script args...` with stdin and a wall-clock limit. Reaching the limit is
// a result (TimedOut); a cancelled or expired parent ctx is an error, so shutdown is not read as a timeout.
func (b *LocalTestCaseBuilder) RunPython(ctx context.Context, scriptPath string, args []string, stdin []byte, timeout time.Duration) (ScriptResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, b.PythonBin, append([]string{"-I", scriptPath}, args...)...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &stdout, max: 8192}
	err := cmd.Run()
	if ctx.Err() != nil {
		return ScriptResult{}, ctx.Err()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return ScriptResult{Verdict: ScriptUnknown, TimedOut: true}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ScriptResult{Stdout: stdout.Bytes(), Verdict: verdictFromExit(exitErr.ExitCode())}, nil
	}
	if err != nil {
		return ScriptResult{}, err
	}
	return ScriptResult{Stdout: stdout.Bytes(), Verdict: ScriptAccept}, nil
}
