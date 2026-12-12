"""Log setup: one JSON object per line (default) or the plain text format.

JSON lines keep the human-readable `msg`, so `grep ' -> 5'` on `docker logs` still works, and add
the access-log fields as keys for a log tool. Only whitelisted `extra` fields are emitted: never
headers, bodies or settings.
"""

import json
import logging
from datetime import UTC, datetime

# Fields that app code passes with `extra=`; anything else on the record is ignored.
EXTRA_FIELDS = ("request_id", "method", "path", "status", "duration_ms")

TEXT_FORMAT = "%(asctime)s %(levelname)s %(name)s %(message)s"


class JsonFormatter(logging.Formatter):
    def format(self, record: logging.LogRecord) -> str:
        entry: dict[str, object] = {
            "ts": datetime.fromtimestamp(record.created, UTC).isoformat(timespec="milliseconds"),
            "level": record.levelname,
            "logger": record.name,
            "msg": record.getMessage(),
        }
        for name in EXTRA_FIELDS:
            if hasattr(record, name):
                entry[name] = getattr(record, name)
        if record.exc_info:
            entry["exc"] = self.formatException(record.exc_info)
        return json.dumps(entry, ensure_ascii=False, default=str)


def configure(fmt: str) -> None:
    """Install one stderr handler on the root logger (replacing any earlier ones)."""
    handler = logging.StreamHandler()
    handler.setFormatter(logging.Formatter(TEXT_FORMAT) if fmt == "text" else JsonFormatter())
    root = logging.getLogger()
    root.handlers[:] = [handler]
    root.setLevel(logging.INFO)
