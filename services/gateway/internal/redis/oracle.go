package redis

// OraclePayload matches verify_jobs.oracle in contracts/redis-schemas.json (optional).
type OraclePayload struct {
	ValidatorPy    string `json:"validator_py"`
	SmallMaxN      int    `json:"small_max_n"`
	OutputKind     string `json:"output_kind"`
	FloatPrecision int    `json:"float_precision,omitempty"`
	BruteCPP       string `json:"brute_cpp,omitempty"`
	ValidPy        string `json:"valid_py,omitempty"`
}

// OracleFlag matches verify_results.oracle_flags[] (optional).
type OracleFlag struct {
	Code string `json:"code"`
	Note string `json:"note"`
}
