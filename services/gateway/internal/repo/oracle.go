package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// MergeJobPayload merges keys into jobs.payload (JSONB ||), used by the oracle and revision steps.
func (s *Store) MergeJobPayload(ctx context.Context, jobID string, patch map[string]any) error {
	raw, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("marshal job payload patch: %w", err)
	}
	const q = `UPDATE jobs SET payload = payload || $2::jsonb, updated_at = NOW() WHERE id = $1`
	if _, err := s.pool.Exec(ctx, q, jobID, string(raw)); err != nil {
		return fmt.Errorf("merge job payload: %w", err)
	}
	return nil
}

// GetJobPayload returns jobs.payload, or ErrNotFound.
func (s *Store) GetJobPayload(ctx context.Context, jobID string) (map[string]any, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT payload FROM jobs WHERE id = $1`, jobID).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get job payload: %w", err)
	}
	out := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("unmarshal job payload: %w", err)
		}
	}
	return out, nil
}
