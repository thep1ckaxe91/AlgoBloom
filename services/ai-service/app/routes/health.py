from fastapi import APIRouter, Request, Response

from app import metrics

router = APIRouter()


@router.get("/health")
async def health(request: Request) -> dict[str, object]:
    # Liveness only: no configuration, model name or secrets are exposed.
    return {"status": "ok", "service": "algobloom-ai-service", "mock_ai": request.app.state.settings.mock_ai}


@router.get("/metrics")
async def get_metrics(request: Request) -> Response:
    # Needs X-Internal-API-Key like /internal/ai/*: only the internal scraper should read it.
    text = request.app.state.metrics.render() + request.app.state.limits.render()
    return Response(text, media_type=metrics.CONTENT_TYPE)
