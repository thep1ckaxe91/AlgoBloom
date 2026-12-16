package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrNotPendingReview: the problem exists but is not waiting for a teacher decision.
var ErrNotPendingReview = errors.New("problem is not pending review")

// ReviewItem is one problem waiting for a teacher, with the verify result of its generation job.
type ReviewItem struct {
	ProblemID  string         `json:"problem_id"`
	Slug       string         `json:"slug"`
	Title      string         `json:"title"`
	Difficulty int            `json:"difficulty"`
	CreatedBy  string         `json:"created_by"`
	UpdatedAt  time.Time      `json:"updated_at"`
	JobID      *string        `json:"job_id"`
	Result     map[string]any `json:"result"`
}

// ListProblemsForReview returns PENDING_REVIEW problems, oldest first, with their latest generation job result.
func (s *Store) ListProblemsForReview(ctx context.Context, limit int) ([]ReviewItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	const q = `
		SELECT p.id::text, p.slug, p.title, p.difficulty, p.created_by::text, p.updated_at, j.id::text, j.result
		FROM problems p
		LEFT JOIN LATERAL (
			SELECT id, result FROM jobs
			WHERE resource_id = p.id AND type = 'PROBLEM_GENERATE'
			ORDER BY created_at DESC LIMIT 1
		) j ON TRUE
		WHERE p.status = 'PENDING_REVIEW'
		ORDER BY p.updated_at ASC
		LIMIT $1
	`
	rows, err := s.pool.Query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list problems for review: %w", err)
	}
	defer rows.Close()
	items := []ReviewItem{}
	for rows.Next() {
		var (
			it  ReviewItem
			raw []byte
		)
		if err := rows.Scan(&it.ProblemID, &it.Slug, &it.Title, &it.Difficulty, &it.CreatedBy, &it.UpdatedAt, &it.JobID, &raw); err != nil {
			return nil, fmt.Errorf("scan review item: %w", err)
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &it.Result); err != nil {
				return nil, fmt.Errorf("unmarshal review job result: %w", err)
			}
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// DecideProblemReview publishes (approve) or fails (reject) a PENDING_REVIEW problem and returns the new status.
func (s *Store) DecideProblemReview(ctx context.Context, problemID string, approve bool) (string, error) {
	status := "FAILED"
	if approve {
		status = "PUBLISHED"
	}
	const q = `
		UPDATE problems SET status = $2, version = version + 1, updated_at = NOW()
		WHERE id = $1 AND status = 'PENDING_REVIEW'
	`
	tag, err := s.pool.Exec(ctx, q, problemID, status)
	if err != nil {
		if isInvalidUUIDErr(err) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("decide problem review: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return status, nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM problems WHERE id = $1)`, problemID).Scan(&exists); err != nil {
		return "", fmt.Errorf("check problem exists: %w", err)
	}
	if !exists {
		return "", ErrNotFound
	}
	return "", ErrNotPendingReview
}
