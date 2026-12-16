"""R10 referee: the AI Service's test oracle (app/agents/oracle.py), used by the R10/R11 harness.

R10 ran this prompt and per-kind schema from this file before they moved into the service unchanged
(only the provider task name changed, from "oracle" to "test_oracle").
"""

from app.agents.oracle import MAX_SMALL_N, SHOWN_FIELDS, SYSTEM, TestOracle, schema, user

OracleWriter = TestOracle
__all__ = ["MAX_SMALL_N", "SHOWN_FIELDS", "SYSTEM", "OracleWriter", "schema", "user"]
