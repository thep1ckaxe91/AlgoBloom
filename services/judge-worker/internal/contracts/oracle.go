package contracts

// Oracle flag codes in verify_results.oracle_flags[].code.
const (
	FlagInputInvalid           = "INPUT_INVALID"
	FlagOracleMismatch         = "ORACLE_MISMATCH"
	FlagOracleRejectsReference = "ORACLE_REJECTS_REFERENCE"

	OracleChecked  = "checked"
	OracleUnusable = "unusable"
	OracleError    = "error"
)

// OraclePayload matches verify_jobs.oracle (POST /internal/ai/test-oracle output). Optional.
type OraclePayload struct {
	ValidatorPy    string `json:"validator_py"`
	SmallMaxN      int    `json:"small_max_n"`
	OutputKind     string `json:"output_kind"`
	FloatPrecision int    `json:"float_precision,omitempty"`
	BruteCPP       string `json:"brute_cpp,omitempty"`
	ValidPy        string `json:"valid_py,omitempty"`
}

// OracleFlag matches verify_results.oracle_flags[].
type OracleFlag struct {
	Code string `json:"code"`
	Note string `json:"note"`
}
