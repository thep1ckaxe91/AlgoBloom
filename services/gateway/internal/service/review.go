package service

import (
	"context"
	"errors"
	"strings"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/auth"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

// ReviewStore lists and decides problems waiting for a teacher. *repo.Store implements it.
type ReviewStore interface {
	ListProblemsForReview(ctx context.Context, limit int) ([]repo.ReviewItem, error)
	DecideProblemReview(ctx context.Context, problemID string, approve bool) (string, error)
}

type reviewConfig struct {
	store   ReviewStore
	enabled bool
}

// ReviewDecisionResult is the response of POST /api/v1/problems/{problemId}/review.
type ReviewDecisionResult struct {
	ProblemID string `json:"problem_id"`
	Status    string `json:"status"`
}

// WithProblemReview sends yellow-tier problems (oracle flags, or fixed by a revision) to PENDING_REVIEW
// instead of PUBLISHED when enabled. The review endpoints work either way.
func (o *Orchestrator) WithProblemReview(store ReviewStore, enabled bool) *Orchestrator {
	o.review = reviewConfig{store: store, enabled: enabled}
	return o
}

// ListProblemsForReview returns PENDING_REVIEW problems with their verify result (teachers only).
func (o *Orchestrator) ListProblemsForReview(ctx context.Context, viewerRole auth.Role) ([]repo.ReviewItem, error) {
	if viewerRole != auth.RoleTeacher {
		return nil, ErrForbidden
	}
	if o.review.store == nil {
		return []repo.ReviewItem{}, nil
	}
	return o.review.store.ListProblemsForReview(ctx, 100)
}

// DecideProblemReview applies APPROVE (-> PUBLISHED) or REJECT (-> FAILED) to a PENDING_REVIEW problem.
func (o *Orchestrator) DecideProblemReview(ctx context.Context, viewerRole auth.Role, problemID, decision string) (*ReviewDecisionResult, error) {
	if viewerRole != auth.RoleTeacher {
		return nil, ErrForbidden
	}
	var approve bool
	switch strings.ToUpper(strings.TrimSpace(decision)) {
	case "APPROVE":
		approve = true
	case "REJECT":
	default:
		return nil, &ValidationError{
			Message: "One or more fields failed validation.",
			Issues:  []ValidationIssue{{Field: "decision", Reason: "must be APPROVE or REJECT"}},
		}
	}
	if o.review.store == nil {
		return nil, ErrNotFound
	}
	status, err := o.review.store.DecideProblemReview(ctx, problemID, approve)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return nil, ErrNotFound
	case errors.Is(err, repo.ErrNotPendingReview):
		return nil, &ValidationError{
			Message: "Problem is not waiting for review.",
			Issues:  []ValidationIssue{{Field: "problemId", Reason: "problem status is not PENDING_REVIEW"}},
		}
	case err != nil:
		return nil, err
	}
	return &ReviewDecisionResult{ProblemID: problemID, Status: status}, nil
}
