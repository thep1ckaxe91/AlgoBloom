"""Capacity limits that protect the model quota and the bill.

MAX_CONCURRENT_REQUESTS caps AI requests being processed at once; one more is answered at once
with 503 SERVICE_BUSY instead of queueing behind slow model calls. DAILY_LLM_CALL_BUDGET caps
provider calls per UTC day (retries, hint reviews and rewrites each count, since each is billed);
past it every call fails with 503 DAILY_BUDGET_EXHAUSTED until midnight UTC. 0 disables a limit.

Both counters live in this process: with WEB_CONCURRENCY > 1 each worker has its own, and a
restart resets the daily count. Gateway turns any AI 503 into a public 429 with Retry-After.
"""

import time
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from datetime import UTC, datetime, timedelta

from app.errors import AIErrorCode, AIServiceError
from app.llm_client import LLMClient, LLMRequest

BUSY_RETRY_AFTER_S = 5


class Limits:
    def __init__(self, max_concurrent: int, daily_budget: int, clock: Callable[[], float] = time.time):
        self.max_concurrent = max_concurrent
        self.daily_budget = daily_budget
        self.clock = clock
        self.in_flight = 0
        self.calls_today = 0
        self._day = self._today()
        self.rejected = {"busy": 0, "budget": 0}

    def _today(self) -> str:
        return datetime.fromtimestamp(self.clock(), UTC).date().isoformat()

    def _seconds_to_midnight(self) -> int:
        now = datetime.fromtimestamp(self.clock(), UTC)
        midnight = datetime(now.year, now.month, now.day, tzinfo=UTC) + timedelta(days=1)
        return max(1, int((midnight - now).total_seconds()))

    @asynccontextmanager
    async def slot(self) -> AsyncIterator[None]:
        """One AI request. Rejects at once when MAX_CONCURRENT_REQUESTS are already running."""
        if self.max_concurrent and self.in_flight >= self.max_concurrent:
            self.rejected["busy"] += 1
            raise AIServiceError(
                AIErrorCode.SERVICE_BUSY,
                "Too many AI requests are running; try again shortly.",
                retry_after_s=BUSY_RETRY_AFTER_S,
            )
        self.in_flight += 1
        try:
            yield
        finally:
            self.in_flight -= 1

    def spend_call(self) -> None:
        """Count one provider call, or refuse it when today's budget is used up."""
        today = self._today()
        if today != self._day:
            self._day, self.calls_today = today, 0
        if self.daily_budget and self.calls_today >= self.daily_budget:
            self.rejected["budget"] += 1
            raise AIServiceError(
                AIErrorCode.DAILY_BUDGET_EXHAUSTED,
                "Today's model call budget is used up.",
                retry_after_s=self._seconds_to_midnight(),
            )
        self.calls_today += 1

    def render(self) -> str:
        """Prometheus lines appended to /metrics."""
        return "\n".join([
            "# HELP ai_llm_calls_today Provider calls made today (UTC), retries included.",
            "# TYPE ai_llm_calls_today gauge",
            f"ai_llm_calls_today {self.calls_today}",
            "# HELP ai_llm_daily_budget DAILY_LLM_CALL_BUDGET; 0 means no limit.",
            "# TYPE ai_llm_daily_budget gauge",
            f"ai_llm_daily_budget {self.daily_budget}",
            "# HELP ai_requests_rejected_total Requests refused by a capacity limit.",
            "# TYPE ai_requests_rejected_total counter",
            f'ai_requests_rejected_total{{reason="busy"}} {self.rejected["busy"]}',
            f'ai_requests_rejected_total{{reason="budget"}} {self.rejected["budget"]}',
        ]) + "\n"


class BudgetedLLM:
    """LLMClient that counts every call against the daily budget before making it."""

    def __init__(self, inner: LLMClient, limits: Limits):
        self.inner = inner
        self.limits = limits

    @property
    def model_version(self) -> str:
        return self.inner.model_version

    async def complete_json(self, request: LLMRequest) -> str:
        self.limits.spend_call()
        return await self.inner.complete_json(request)
