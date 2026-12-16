package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// MergeJobPayload merges keys into jobs.payload (JSONB ||), used by the oracle and revision steps.
// An empty patch is a no-op; a missing or malformed job id gives ErrNotFound, like GetJobPayload.
func (s *Store) MergeJobPayload(ctx context.Context, jobID string, patch map[string]any) error {
	if len(patch) == 0 {
		return nil
	}
	// Always a JSON object: `payload || 'null'` would turn the column into an array.
	raw, err := marshalJSONObject(patch)
	if err != nil {
		return fmt.Errorf("marshal job payload patch: %w", err)
	}
	const q = `UPDATE jobs SET payload = payload || $2::jsonb, updated_at = NOW() WHERE id = $1`
	tag, err := s.pool.Exec(ctx, q, jobID, string(raw))
	if err != nil {
		if isInvalidUUIDErr(err) {
			return ErrNotFound
		}
		return fmt.Errorf("merge job payload: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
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
