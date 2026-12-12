import json
import logging

import pytest

from app import logs
from app.config import Settings
from tests.conftest import API_KEY, AUTH, GENERATE_REQUEST


def _record(**extra) -> logging.LogRecord:
    record = logging.LogRecord("algobloom.ai.access", logging.INFO, __file__, 1, "GET /x -> %d", (200,), None)
    for name, value in extra.items():
        setattr(record, name, value)
    return record


def test_json_line_keeps_msg_and_whitelisted_fields():
    line = logs.JsonFormatter().format(_record(request_id="req-1", status=200, duration_ms=12, secret="x"))
    entry = json.loads(line)
    assert entry["msg"] == "GET /x -> 200"
    assert entry["level"] == "INFO" and entry["logger"] == "algobloom.ai.access"
    assert entry["request_id"] == "req-1" and entry["status"] == 200 and entry["duration_ms"] == 12
    assert "secret" not in entry
    assert entry["ts"].endswith("+00:00")


def test_json_line_carries_the_traceback():
    try:
        raise ValueError("boom")
    except ValueError:
        import sys

        record = logging.LogRecord("algobloom.ai", logging.ERROR, __file__, 1, "failed", (), sys.exc_info())
    entry = json.loads(logs.JsonFormatter().format(record))
    assert "ValueError: boom" in entry["exc"]


@pytest.mark.parametrize(("fmt", "formatter"), [("json", logs.JsonFormatter), ("text", logging.Formatter)])
def test_configure_installs_one_handler(fmt, formatter):
    root = logging.getLogger()
    saved = root.handlers[:], root.level
    try:
        logs.configure(fmt)
        assert len(root.handlers) == 1
        assert type(root.handlers[0].formatter) is formatter
    finally:
        root.handlers[:], level = saved
        root.setLevel(level)


def test_log_format_is_validated():
    with pytest.raises(ValueError):
        Settings(internal_api_key=API_KEY, log_format="xml")


def test_access_log_has_structured_fields_and_no_key(client, caplog):
    caplog.set_level(logging.INFO, logger="algobloom.ai.access")
    client.post("/internal/ai/generate-problem?token=abc", headers={**AUTH, "X-Request-ID": "req-gw-7"},
                json=GENERATE_REQUEST)
    (record,) = [r for r in caplog.records if r.name == "algobloom.ai.access"]
    assert (record.method, record.path, record.status, record.request_id) == (
        "POST", "/internal/ai/generate-problem", 200, "req-gw-7")
    assert isinstance(record.duration_ms, int)
    line = logs.JsonFormatter().format(record)
    assert API_KEY not in line and "token=abc" not in line
