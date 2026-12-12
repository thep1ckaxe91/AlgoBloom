"""AIErrorResponse envelope and error codes (services/ai-service/openapi.yaml)."""

from dataclasses import dataclass, field
from enum import StrEnum

from fastapi import Request
from fastapi.responses import JSONResponse


class AIErrorCode(StrEnum):
    UNAUTHORIZED = "UNAUTHORIZED"
    NOT_FOUND = "NOT_FOUND"
    METHOD_NOT_ALLOWED = "METHOD_NOT_ALLOWED"
    VALIDATION_ERROR = "VALIDATION_ERROR"
    PAYLOAD_TOO_LARGE = "PAYLOAD_TOO_LARGE"
    UNSATISFIABLE_REQUEST = "UNSATISFIABLE_REQUEST"
    UPSTREAM_RATE_LIMITED = "UPSTREAM_RATE_LIMITED"
    UPSTREAM_UNAVAILABLE = "UPSTREAM_UNAVAILABLE"
    UPSTREAM_TIMEOUT = "UPSTREAM_TIMEOUT"
    SERVICE_BUSY = "SERVICE_BUSY"
    DAILY_BUDGET_EXHAUSTED = "DAILY_BUDGET_EXHAUSTED"
    INVALID_MODEL_OUTPUT = "INVALID_MODEL_OUTPUT"
    INTERNAL_ERROR = "INTERNAL_ERROR"


# Raised by routing (unknown path, wrong method), never by an operation.
ROUTING_CODES = frozenset({AIErrorCode.NOT_FOUND, AIErrorCode.METHOD_NOT_ALLOWED})

# code -> (HTTP status, retryable)
_ERROR_TABLE: dict[AIErrorCode, tuple[int, bool]] = {
    AIErrorCode.UNAUTHORIZED: (401, False),
    AIErrorCode.NOT_FOUND: (404, False),
    AIErrorCode.METHOD_NOT_ALLOWED: (405, False),
    AIErrorCode.VALIDATION_ERROR: (422, False),
    AIErrorCode.PAYLOAD_TOO_LARGE: (413, False),
    AIErrorCode.UNSATISFIABLE_REQUEST: (422, False),
    AIErrorCode.INVALID_MODEL_OUTPUT: (502, True),
    AIErrorCode.UPSTREAM_RATE_LIMITED: (503, True),
    AIErrorCode.UPSTREAM_UNAVAILABLE: (503, True),
    AIErrorCode.UPSTREAM_TIMEOUT: (504, True),
    AIErrorCode.SERVICE_BUSY: (503, True),
    AIErrorCode.DAILY_BUDGET_EXHAUSTED: (503, True),
    AIErrorCode.INTERNAL_ERROR: (500, False),
}


@dataclass
class ErrorDetail:
    field: str
    reason: str


@dataclass
class AIServiceError(Exception):
    """Raised anywhere in the service; rendered as AIErrorResponse by the app handler."""

    code: AIErrorCode
    message: str
    details: list[ErrorDetail] = field(default_factory=list)
    retry_after_s: int | None = None

    @property
    def status_code(self) -> int:
        return _ERROR_TABLE[self.code][0]

    @property
    def retryable(self) -> bool:
        return _ERROR_TABLE[self.code][1]


def error_response(
    err: AIServiceError, request_id: str, extra_headers: dict[str, str] | None = None
) -> JSONResponse:
    body = {
        "error": {
            "code": err.code.value,
            "message": err.message,
            "details": [{"field": d.field, "reason": d.reason} for d in err.details],
            "request_id": request_id,
            "retryable": err.retryable,
        }
    }
    headers = {**(extra_headers or {}), "X-Request-ID": request_id}
    if err.retry_after_s is not None and err.status_code == 503:
        headers["Retry-After"] = str(max(1, err.retry_after_s))
    return JSONResponse(status_code=err.status_code, content=body, headers=headers)


def request_id_of(request: Request) -> str:
    return getattr(request.state, "request_id", "unknown")
