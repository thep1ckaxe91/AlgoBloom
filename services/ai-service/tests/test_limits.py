import asyncio
from datetime import UTC, datetime

import pytest

from app.errors import AIErrorCode, AIServiceError
from app.limits import BUSY_RETRY_AFTER_S, BudgetedLLM, Limits
from app.llm_client import LLMRequest
from tests.conftest import ANALYZE_REQUEST, AUTH, FixedLLM

ANA = "/internal/ai/analyze-complexity"
GEN = "/internal/ai/generate-problem"


def _at(text: str) -> float:
    return datetime.fromisoformat(text).replace(tzinfo=UTC).timestamp()


class Clock:
    def __init__(self, text: str):
        self.now = _at(text)

    def __call__(self) -> float:
        return self.now


def _request() -> LLMRequest:
    return LLMRequest(task="t", system="s", user="u", output_schema={})


def test_busy_rejects_the_extra_request_and_frees_the_slot():
    limits = Limits(max_concurrent=1, daily_budget=0)

    async def scenario():
        async with limits.slot():
            with pytest.raises(AIServiceError) as exc:
                async with limits.slot():
                    pass
            assert exc.value.code is AIErrorCode.SERVICE_BUSY
            assert exc.value.status_code == 503 and exc.value.retry_after_s == BUSY_RETRY_AFTER_S
        async with limits.slot():  # freed again, also after an error inside
            pass
        with pytest.raises(RuntimeError):
            async with limits.slot():
                raise RuntimeError
        assert limits.in_flight == 0

    asyncio.run(scenario())
    assert limits.rejected == {"busy": 1, "budget": 0}


def test_zero_means_no_limit():
    limits = Limits(max_concurrent=0, daily_budget=0)
    for _ in range(1000):
        limits.spend_call()
    assert limits.calls_today == 1000


def test_budget_refuses_calls_until_midnight_utc():
    clock = Clock("2026-12-12T22:00:00")
    limits = Limits(max_concurrent=0, daily_budget=2, clock=clock)
    limits.spend_call()
    limits.spend_call()
    with pytest.raises(AIServiceError) as exc:
        limits.spend_call()
    assert exc.value.code is AIErrorCode.DAILY_BUDGET_EXHAUSTED
    assert exc.value.retry_after_s == 2 * 3600
    clock.now = _at("2026-12-13T00:00:01")  # a new UTC day
    limits.spend_call()
    assert limits.calls_today == 1 and limits.rejected["budget"] == 1


def test_budgeted_llm_counts_before_calling():
    limits = Limits(max_concurrent=0, daily_budget=1)
    llm = BudgetedLLM(FixedLLM("{}"), limits)
    assert llm.model_version == "fixed-test"
    assert asyncio.run(llm.complete_json(_request())) == "{}"
    with pytest.raises(AIServiceError):
        asyncio.run(llm.complete_json(_request()))


def test_budget_exhausted_is_a_503_with_retry_after(make_client):
    client = make_client(llm=FixedLLM("{}"), daily_llm_call_budget=1)
    client.app.state.limits.calls_today = 1
    r = client.post(ANA, headers=AUTH, json=ANALYZE_REQUEST)
    assert r.status_code == 503
    assert r.json()["error"]["code"] == "DAILY_BUDGET_EXHAUSTED"
    assert r.json()["error"]["retryable"] is True
    assert 1 <= int(r.headers["Retry-After"]) <= 86400


@pytest.mark.parametrize("path", [ANA, GEN])
def test_busy_is_a_503_before_the_body_is_read(make_client, path):
    client = make_client(max_concurrent_requests=1)
    client.app.state.limits.in_flight = 1  # one request already running
    r = client.post(path, headers=AUTH, content=b"not json")
    assert r.status_code == 503
    assert r.json()["error"]["code"] == "SERVICE_BUSY"
    assert r.headers["Retry-After"] == str(BUSY_RETRY_AFTER_S)


def test_every_call_is_counted_and_shown_in_metrics(make_client, settings):
    client = make_client(daily_llm_call_budget=50)
    assert client.post(ANA, headers=AUTH, json=ANALYZE_REQUEST).status_code == 200
    text = client.get("/metrics", headers=AUTH).text
    assert "ai_llm_calls_today 1" in text
    assert "ai_llm_daily_budget 50" in text
    assert 'ai_requests_rejected_total{reason="busy"} 0' in text
    assert client.app.state.limits.in_flight == 0


@pytest.mark.parametrize(("name", "value"), [("max_concurrent_requests", -1), ("daily_llm_call_budget", -5)])
def test_negative_limits_are_rejected(settings, name, value):
    with pytest.raises(ValueError):
        type(settings)(internal_api_key="k", _env_file=None, **{name: value})
