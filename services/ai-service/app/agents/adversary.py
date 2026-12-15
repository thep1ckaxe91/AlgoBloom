"""Wrong, slow and independent correct programs for a generated problem (test-strength check)."""

from typing import Any

from app import schemas
from app.agents import prompts
from app.agents.base import Agent, output_schema
from app.llm_client import LLMRequest

TASK = "adversarial_solutions"


class AdversarialSolver(Agent):
    async def run(self, problem: dict[str, Any], time_limit_ms: int) -> dict[str, Any]:
        data = await self.ask_json(
            LLMRequest(
                task=TASK,
                system=prompts.ADVERSARY_SYSTEM,
                user=prompts.adversary_user(problem, time_limit_ms),
                output_schema=output_schema(schemas.ADVERSARIAL_RESPONSE, ("model_version",)),
            )
        )
        data["model_version"] = self.llm.model_version
        self.check(schemas.ADVERSARIAL_RESPONSE, data, schemas.adversarial_business_rules)
        return data
