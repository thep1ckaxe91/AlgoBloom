"""RED metrics (rate, errors, duration) in the Prometheus text format, without a client library.

Counts are per process: with WEB_CONCURRENCY > 1 each worker keeps its own numbers. Only the two
AI endpoints are labelled by path; anything else is "other", so a scanner cannot grow the label set.
/health and /metrics are not counted (probes and scrapes would drown the real traffic).
"""

from collections import defaultdict

AI_PATHS = ("/internal/ai/generate-problem", "/internal/ai/analyze-complexity", "/internal/ai/adversarial-solutions",
            "/internal/ai/coverage-report")
NOT_COUNTED = frozenset({"/health", "/metrics"})

# Seconds. Analyze has a 45 s deadline, generate 300 s.
BUCKETS = (0.5, 1.0, 2.5, 5.0, 10.0, 20.0, 30.0, 45.0, 60.0, 120.0, 300.0)

CONTENT_TYPE = "text/plain; version=0.0.4; charset=utf-8"


class Metrics:
    def __init__(self) -> None:
        self.requests: dict[tuple[str, str, int], int] = defaultdict(int)
        self.bucket_counts: dict[str, list[int]] = {}
        self.duration_sum: dict[str, float] = defaultdict(float)
        self.duration_count: dict[str, int] = defaultdict(int)
        self.in_flight = 0

    @staticmethod
    def label_path(path: str) -> str | None:
        if path in NOT_COUNTED:
            return None
        return path if path in AI_PATHS else "other"

    def observe(self, path: str, method: str, status: int, seconds: float) -> None:
        label = self.label_path(path)
        if label is None:
            return
        self.requests[(label, method, status)] += 1
        counts = self.bucket_counts.setdefault(label, [0] * len(BUCKETS))
        for i, bound in enumerate(BUCKETS):
            if seconds <= bound:
                counts[i] += 1
        self.duration_sum[label] += seconds
        self.duration_count[label] += 1

    def render(self) -> str:
        lines = [
            "# HELP ai_http_requests_total Requests answered, by path, method and status.",
            "# TYPE ai_http_requests_total counter",
        ]
        for (path, method, status), n in sorted(self.requests.items()):
            lines.append(f'ai_http_requests_total{{path="{path}",method="{method}",status="{status}"}} {n}')
        lines += [
            "# HELP ai_http_request_duration_seconds Time from request to response, retries included.",
            "# TYPE ai_http_request_duration_seconds histogram",
        ]
        for path in sorted(self.duration_count):
            for bound, n in zip(BUCKETS, self.bucket_counts[path], strict=True):
                lines.append(f'ai_http_request_duration_seconds_bucket{{path="{path}",le="{bound}"}} {n}')
            total = self.duration_count[path]
            lines.append(f'ai_http_request_duration_seconds_bucket{{path="{path}",le="+Inf"}} {total}')
            lines.append(f'ai_http_request_duration_seconds_sum{{path="{path}"}} {self.duration_sum[path]:.3f}')
            lines.append(f'ai_http_request_duration_seconds_count{{path="{path}"}} {total}')
        lines += [
            "# HELP ai_http_requests_in_flight Requests being processed now.",
            "# TYPE ai_http_requests_in_flight gauge",
            f"ai_http_requests_in_flight {self.in_flight}",
        ]
        return "\n".join(lines) + "\n"
