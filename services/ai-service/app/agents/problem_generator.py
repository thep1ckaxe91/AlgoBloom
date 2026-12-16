import copy
import re
from functools import cache
from typing import Any

from jsonschema import Draft202012Validator

from app import schemas
from app.agents import prompts
from app.agents.prompts import REFUSAL_FIELDS
from app.agents.base import Agent, invalid_output, output_schema
from app.errors import AIErrorCode, AIServiceError, ErrorDetail
from app.llm_client import LLMClient, LLMRequest, RetryPolicy

TASK = "generate_problem"
_SERVICE_OWNED = ("model_version",)

UNSATISFIABLE_MESSAGE = "The requested combination cannot be honoured without changing it."

# The model may refuse instead of silently changing the teacher's constraints (422 UNSATISFIABLE_REQUEST).
UNSATISFIABLE_SCHEMA: dict[str, Any] = {
    "type": "object",
    "required": ["unsatisfiable"],
    "additionalProperties": False,
    "properties": {
        "unsatisfiable": {
            "type": "object",
            "required": ["field", "reason"],
            "additionalProperties": False,
            "properties": {
                "field": {"type": "string", "enum": list(REFUSAL_FIELDS)},
                "reason": {"type": "string", "minLength": 5, "maxLength": 300},
            },
        }
    },
}
_UNSATISFIABLE = Draft202012Validator(UNSATISFIABLE_SCHEMA)
_CONTROL_RE = re.compile(r"[\x00-\x1f\x7f]+")


def _plain(reason: str) -> str:
    """Model-written text for Gateway: one line, no control characters."""
    return " ".join(_CONTROL_RE.sub(" ", reason).split())


_KIND_FIELDS = {"float": "float_precision", "any_valid": "checker_code"}
_KIND_ONLY = ("output_kind", "float_precision", "checker_code")


def _allowed_kinds(request: dict[str, Any]) -> tuple[str, ...]:
    return tuple(k for k in ("exact", "any_valid", "float") if k in (request.get("output_kinds") or ["exact"]))


@cache
def _model_output_schema(kinds: tuple[str, ...] = ("exact",)) -> dict[str, Any]:
    """What the model may return: a problem or a refusal. Shared, read-only.

    With exact only (the default) the model sees the schema as before 0.6.0: no output_kind fields.
    Otherwise one problem variant per allowed kind, each requiring its own field (R9b: a declared
    any_valid without checker_code or float without float_precision was the remaining invalid output).
    """
    base = output_schema(schemas.GENERATE_RESPONSE, _SERVICE_OWNED + _KIND_ONLY)
    if kinds == ("exact",):
        return {"anyOf": [base, UNSATISFIABLE_SCHEMA]}
    fields = schemas.load(schemas.GENERATE_RESPONSE)["properties"]
    variants = []
    for kind in kinds:
        variant = copy.deepcopy(base)
        variant["properties"]["output_kind"] = dict(fields["output_kind"], enum=[kind])
        variant["required"] = [*variant["required"], "output_kind"]
        if field := _KIND_FIELDS.get(kind):
            variant["properties"][field] = fields[field]
            variant["required"].append(field)
        variants.append(variant)
    return {"anyOf": [*variants, UNSATISFIABLE_SCHEMA]}


def _kind_allowed(problem: dict[str, Any], allowed: tuple[str, ...]) -> list[ErrorDetail]:
    """The judge grades only the kinds the caller listed (default exact)."""
    kind = problem.get("output_kind", "exact")
    if kind in allowed:
        return []
    return [ErrorDetail("output_kind", f"{kind} is not in the request's output_kinds")]


class ProblemGenerator(Agent):
    def __init__(self, llm: LLMClient, policy: RetryPolicy, deadline_ms: int, *, language: str = "en"):
        super().__init__(llm, policy, deadline_ms)
        self.language = language

    async def run(self, request: dict[str, Any]) -> dict[str, Any]:
        return await self._ask(request, prompts.generate_user(request))

    async def revise(
        self, request: dict[str, Any], previous: dict[str, Any], failures: list[dict[str, str]],
        hints: list[dict[str, str]] | None = None,
    ) -> dict[str, Any]:
        """One more attempt after the sandbox checks failed; same output rules as run()."""
        return await self._ask(request, prompts.revise_user(request, previous, failures, hints))

    async def _ask(self, request: dict[str, Any], user: str) -> dict[str, Any]:
        kinds = _allowed_kinds(request)
        data = await self.ask_json(
            LLMRequest(
                task=TASK,
                system=prompts.generate_system(self.language, kinds),
                user=user,
                output_schema=_model_output_schema(kinds),
            )
        )
        if data.get("unsatisfiable") is not None:
            self._refuse(data)
        data["model_version"] = self.llm.model_version
        self.check(schemas.GENERATE_RESPONSE, data,
                   lambda problem: schemas.generate_business_rules(problem) + _kind_allowed(problem, kinds))
        return data

    @staticmethod
    def _refuse(data: dict[str, Any]) -> None:
        reason = data["unsatisfiable"].get("reason") if isinstance(data["unsatisfiable"], dict) else None
        if not _UNSATISFIABLE.is_valid(data) or len(_plain(reason)) < 5:
            raise invalid_output([ErrorDetail("unsatisfiable", "refusal does not match the expected shape")])
        refusal = data["unsatisfiable"]
        raise AIServiceError(
            AIErrorCode.UNSATISFIABLE_REQUEST, UNSATISFIABLE_MESSAGE, [ErrorDetail(refusal["field"], _plain(reason))]
        )
