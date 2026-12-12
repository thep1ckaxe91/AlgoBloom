from app.metrics import Metrics
from tests.conftest import ANALYZE_REQUEST, AUTH, GENERATE_REQUEST

GEN = "/internal/ai/generate-problem"
ANA = "/internal/ai/analyze-complexity"


def _scrape(client) -> str:
    r = client.get("/metrics", headers=AUTH)
    assert r.status_code == 200
    assert r.headers["content-type"].startswith("text/plain; version=0.0.4")
    return r.text


def test_metrics_need_the_api_key(client):
    r = client.get("/metrics")
    assert r.status_code == 401
    assert r.json()["error"]["code"] == "UNAUTHORIZED"


def test_metrics_count_requests_errors_and_durations(client):
    client.post(GEN, headers=AUTH, json=GENERATE_REQUEST)
    client.post(ANA, headers=AUTH, json=ANALYZE_REQUEST)
    client.post(ANA, headers=AUTH, json={})  # 422
    client.post(ANA, json=ANALYZE_REQUEST)  # 401
    client.get("/health")  # not counted
    text = _scrape(client)
    assert f'ai_http_requests_total{{path="{GEN}",method="POST",status="200"}} 1' in text
    assert f'ai_http_requests_total{{path="{ANA}",method="POST",status="200"}} 1' in text
    assert f'ai_http_requests_total{{path="{ANA}",method="POST",status="422"}} 1' in text
    assert f'ai_http_requests_total{{path="{ANA}",method="POST",status="401"}} 1' in text
    assert f'ai_http_request_duration_seconds_count{{path="{ANA}"}} 3' in text
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="+Inf"}} 3' in text
    assert 'path="/health"' not in text and 'path="/metrics"' not in text
    assert "ai_http_requests_in_flight 0" in text


def test_unknown_paths_share_one_label(client):
    for i in range(5):
        client.get(f"/scan/{i}", headers=AUTH)
    text = _scrape(client)
    assert 'ai_http_requests_total{path="other",method="GET",status="404"} 5' in text
    assert "/scan/" not in text


def test_histogram_buckets_are_cumulative():
    m = Metrics()
    for seconds in (0.2, 3.0, 50.0, 400.0):
        m.observe(ANA, "POST", 200, seconds)
    text = m.render()
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="0.5"}} 1' in text
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="5.0"}} 2' in text
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="60.0"}} 3' in text
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="300.0"}} 3' in text
    assert f'ai_http_request_duration_seconds_bucket{{path="{ANA}",le="+Inf"}} 4' in text
    assert f'ai_http_request_duration_seconds_sum{{path="{ANA}"}} 453.200' in text


def test_empty_metrics_render():
    assert "ai_http_requests_in_flight 0" in Metrics().render()
