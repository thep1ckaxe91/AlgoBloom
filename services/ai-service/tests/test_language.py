"""HINT_LANGUAGE / PROBLEM_LANGUAGE: prompts and wiring. Guard terms: test_guards_vi.py."""

import asyncio
import json

import pytest

from app.agents import ComplexityAnalyzer, ProblemGenerator, prompts
from app.agents.complexity_analyzer import REVIEW_TASK, TASK
from app.config import Settings
from app.llm_client import RetryPolicy
from app.llm_client.mock import _fixture
from app.main import create_app
from tests.conftest import ANALYZE_REQUEST, GENERATE_REQUEST

SAFE = json.dumps({"reveals_solution": False, "reason": "ok"})
REVEALS = json.dumps({"reveals_solution": True, "reason": "names it"})


class Scripted:
    model_version = "scripted"

    def __init__(self, **answers):
        self.answers = {k: list(v) for k, v in answers.items()}
        self.requests = []

    async def complete_json(self, request):
        self.requests.append(request)
        return self.answers[request.task].pop(0)


def _analysis(hint: str) -> str:
    data = json.loads(_fixture("analyze_complexity"))
    data.pop("model_version", None)
    data.pop("target_complexity", None)
    data["socratic_hint"] = hint
    return json.dumps(data, ensure_ascii=False)


VI_HINT = _analysis("Phần nào của chương trình chạy nhiều nhất khi N tăng gấp đôi?")


def _policy():
    return RetryPolicy(max_retries=0, base_backoff_ms=1)


def test_english_prompts_are_unchanged():
    # en must stay exactly the prompts evaluated on 30/11.
    assert prompts.analyze_system() == prompts.ANALYZE_SYSTEM
    assert prompts.hint_review_system("en") == prompts.HINT_REVIEW_SYSTEM
    assert prompts.generate_system("en") == prompts.GENERATE_SYSTEM
    assert prompts.rewrite_note("en") == prompts.REWRITE_NOTE


def test_vietnamese_prompts_add_one_rule():
    assert prompts.analyze_system("vi").startswith(prompts.ANALYZE_SYSTEM)
    assert "in Vietnamese" in prompts.analyze_system("vi")
    assert "tìm kiếm nhị phân" in prompts.analyze_system("vi")
    assert "in Vietnamese" in prompts.hint_review_system("vi")
    assert "in Vietnamese" in prompts.generate_system("vi") and "slug" in prompts.generate_system("vi")
    assert prompts.rewrite_note("vi").endswith("Keep writing in Vietnamese.")


def test_analyzer_sends_vietnamese_prompts_to_both_calls():
    llm = Scripted(**{TASK: [VI_HINT, VI_HINT], REVIEW_TASK: [REVEALS, SAFE]})
    agent = ComplexityAnalyzer(llm, _policy(), 25_000, review_hints=True, language="vi")
    out = asyncio.run(agent.run(ANALYZE_REQUEST))
    assert out["socratic_hint"].startswith("Phần nào")
    analyse, review, rewrite, _ = llm.requests
    assert analyse.system == prompts.analyze_system("vi")
    assert review.system == prompts.hint_review_system("vi")
    assert rewrite.user.endswith(prompts.rewrite_note("vi"))


def test_generator_sends_the_vietnamese_prompt():
    llm = Scripted(**{"generate_problem": [_fixture("generate_problem")]})
    asyncio.run(ProblemGenerator(llm, _policy(), 90_000, language="vi").run(GENERATE_REQUEST))
    assert llm.requests[0].system == prompts.generate_system("vi")


@pytest.mark.parametrize("value", ["fr", "VI", ""])
def test_languages_are_validated(value):
    with pytest.raises(ValueError):
        Settings(internal_api_key="k", hint_language=value, _env_file=None)
    with pytest.raises(ValueError):
        Settings(internal_api_key="k", problem_language=value, _env_file=None)


def test_settings_reach_the_agents():
    s = Settings(internal_api_key="k", hint_language="vi", problem_language="vi", _env_file=None)
    app = create_app(s)
    assert app.state.complexity_analyzer.language == "vi"
    assert app.state.problem_generator.language == "vi"
    default = create_app(Settings(internal_api_key="k", _env_file=None))
    assert default.state.complexity_analyzer.language == "en"
    assert default.state.problem_generator.language == "en"
