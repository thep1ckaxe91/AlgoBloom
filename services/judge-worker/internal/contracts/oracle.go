package contracts

import (
	"fmt"
	"strings"
)

// OutputKind is verify_jobs.oracle.output_kind.
type OutputKind string

const (
	OutputExact    OutputKind = "exact"
	OutputFloat    OutputKind = "float"
	OutputAnyValid OutputKind = "any_valid"
)

// OracleStatus is verify_results.oracle_status.
type OracleStatus string

const (
	OracleChecked  OracleStatus = "checked"
	OracleUnusable OracleStatus = "unusable"
	OracleError    OracleStatus = "error"
)

// OracleFlagCode is verify_results.oracle_flags[].code.
type OracleFlagCode string

const (
	FlagInputInvalid           OracleFlagCode = "INPUT_INVALID"
	FlagOracleMismatch         OracleFlagCode = "ORACLE_MISMATCH"
	FlagOracleRejectsReference OracleFlagCode = "ORACLE_REJECTS_REFERENCE"
)

// Bounds from contracts/redis-schemas.json (verify_jobs.attempt and verify_jobs.oracle).
const (
	MaxVerifyAttempt  = 2
	MaxOracleSmallN   = 1000
	MaxFloatPrecision = 12
)

// OraclePayload matches verify_jobs.oracle (POST /internal/ai/test-oracle output). Optional.
type OraclePayload struct {
	ValidatorPy    string     `json:"validator_py"`
	SmallMaxN      int        `json:"small_max_n"`
	OutputKind     OutputKind `json:"output_kind"`
	FloatPrecision int        `json:"float_precision,omitempty"`
	BruteCPP       string     `json:"brute_cpp,omitempty"`
	ValidPy        string     `json:"valid_py,omitempty"`
}

// Validate checks the oracle at ingress, so the judge never runs a half-specified oracle.
// float_precision is optional in the contract: 0 means absent (the judge then uses 6).
func (o OraclePayload) Validate() error {
	if strings.TrimSpace(o.ValidatorPy) == "" {
		return fmt.Errorf("oracle.validator_py is required")
	}
	if o.SmallMaxN < 1 || o.SmallMaxN > MaxOracleSmallN {
		return fmt.Errorf("oracle.small_max_n must be in 1..%d, got %d", MaxOracleSmallN, o.SmallMaxN)
	}
	if o.FloatPrecision < 0 || o.FloatPrecision > MaxFloatPrecision {
		return fmt.Errorf("oracle.float_precision must be in 1..%d, got %d", MaxFloatPrecision, o.FloatPrecision)
	}
	switch o.OutputKind {
	case OutputExact, OutputFloat:
		if strings.TrimSpace(o.BruteCPP) == "" {
			return fmt.Errorf("oracle.brute_cpp is required for output_kind %q", o.OutputKind)
		}
	case OutputAnyValid:
		if strings.TrimSpace(o.ValidPy) == "" {
			return fmt.Errorf("oracle.valid_py is required for output_kind %q", o.OutputKind)
		}
	default:
		return fmt.Errorf("oracle.output_kind %q is not one of exact, float, any_valid", o.OutputKind)
	}
	return nil
}

// OracleFlag matches verify_results.oracle_flags[].
type OracleFlag struct {
	Code OracleFlagCode `json:"code"`
	Note string         `json:"note"`
}
