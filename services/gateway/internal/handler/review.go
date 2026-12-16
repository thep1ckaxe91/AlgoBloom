package handler

import (
	"context"
	"net/http"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/auth"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/service"
)

// ReviewService lists and decides generated problems waiting for a teacher (PENDING_REVIEW).
type ReviewService interface {
	ListProblemsForReview(ctx context.Context, viewerRole auth.Role) ([]repo.ReviewItem, error)
	DecideProblemReview(ctx context.Context, viewerRole auth.Role, problemID, decision string) (*service.ReviewDecisionResult, error)
}

type reviewDecisionRequest struct {
	Decision string `json:"decision"`
}

type reviewQueueResponse struct {
	Items []repo.ReviewItem `json:"items"`
}

func (h *APIHandler) registerReviewRoutes(mux *http.ServeMux, requireAuth, requireTeacher func(http.Handler) http.Handler) {
	rs, ok := h.orch.(ReviewService)
	if !ok {
		return
	}
	mux.Handle("GET /api/v1/problems/review-queue", requireAuth(requireTeacher(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := auth.ClaimsFromContext(r.Context())
		items, err := rs.ListProblemsForReview(r.Context(), claims.Role)
		if err != nil {
			h.writeOrchestrationError(w, r, "list review queue", err)
			return
		}
		WriteJSON(w, http.StatusOK, reviewQueueResponse{Items: items})
	}))))
	mux.Handle("POST /api/v1/problems/{problemId}/review", requireAuth(requireTeacher(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := auth.ClaimsFromContext(r.Context())
		problemID, details := parseUUID(r.PathValue("problemId"), "problemId")
		if len(details) > 0 {
			WriteError(w, r, http.StatusBadRequest, ErrCodeBadRequest, "Invalid path parameter.", details)
			return
		}
		var req reviewDecisionRequest
		if err := decodeJSON(w, r, &req, maxJSONBodyBytes); err != nil {
			WriteError(w, r, http.StatusBadRequest, ErrCodeBadRequest, "Malformed JSON payload.", nil)
			return
		}
		res, err := rs.DecideProblemReview(r.Context(), claims.Role, problemID, req.Decision)
		if err != nil {
			h.writeOrchestrationError(w, r, "decide problem review", err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}))))
}
