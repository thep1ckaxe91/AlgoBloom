package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RevisionSource is a generated problem as the revision step needs it (statement, samples, tiers and code).
type RevisionSource struct {
	ID                   string
	Slug                 string
	Title                string
	StatementMD          string
	InputFormatMD        string
	OutputFormatMD       string
	ConstraintsMD        string
	TargetComplexity     string
	TimeLimitMS          int
	MemoryLimitMB        int
	SampleCases          []SampleCase
	SubtaskTiers         []SubtaskTier
	GeneratorCode        string
	ReferenceSolutionCPP string
	Status               string
}

// BeginRevision moves jobs.payload.attempt from fromAttempt to fromAttempt+1 for a job still in progress.
// False means another handler already did it (duplicate verify_results delivery) or the job is final.
func (s *Store) BeginRevision(ctx context.Context, jobID string, fromAttempt int) (bool, error) {
	const q = `
		UPDATE jobs
		SET payload = jsonb_set(payload, '{attempt}', to_jsonb($2::int + 1)), updated_at = NOW()
		WHERE id = $1
		  AND status NOT IN ('COMPLETED', 'FAILED')
		  AND COALESCE((payload->>'attempt')::int, 0) = $2
	`
	tag, err := s.pool.Exec(ctx, q, jobID, fromAttempt)
	if err != nil {
		if isInvalidUUIDErr(err) {
			return false, nil
		}
		return false, fmt.Errorf("begin revision: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetProblemForRevision loads the problem a revision starts from.
func (s *Store) GetProblemForRevision(ctx context.Context, problemID string) (*RevisionSource, error) {
	const q = `
		SELECT id::text, slug, title, statement_md, input_format_md, output_format_md, constraints_md,
		       target_complexity, time_limit_ms, memory_limit_mb, sample_cases, subtask_tiers,
		       generator_code, reference_solution_cpp, status
		FROM problems WHERE id = $1
	`
	var (
		p              RevisionSource
		samples, tiers []byte
	)
	err := s.pool.QueryRow(ctx, q, problemID).Scan(&p.ID, &p.Slug, &p.Title, &p.StatementMD, &p.InputFormatMD,
		&p.OutputFormatMD, &p.ConstraintsMD, &p.TargetComplexity, &p.TimeLimitMS, &p.MemoryLimitMB,
		&samples, &tiers, &p.GeneratorCode, &p.ReferenceSolutionCPP, &p.Status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get problem for revision: %w", err)
	}
	if err := json.Unmarshal(samples, &p.SampleCases); err != nil {
		return nil, fmt.Errorf("unmarshal sample_cases: %w", err)
	}
	if err := json.Unmarshal(tiers, &p.SubtaskTiers); err != nil {
		return nil, fmt.Errorf("unmarshal subtask_tiers: %w", err)
	}
	return &p, nil
}

// ReplaceProblemCode swaps in a revision's generator and reference while the problem is still VERIFYING.
// Statement, samples and tiers never change here: the revision step rejects revisions that change them.
func (s *Store) ReplaceProblemCode(ctx context.Context, problemID, generatorCode, referenceCPP string) error {
	const q = `
		UPDATE problems
		SET generator_code = $2, reference_solution_cpp = $3, version = version + 1, updated_at = NOW()
		WHERE id = $1 AND status = 'VERIFYING'
	`
	tag, err := s.pool.Exec(ctx, q, problemID, generatorCode, referenceCPP)
	if err != nil {
		if isInvalidUUIDErr(err) {
			return ErrNotFound
		}
		return fmt.Errorf("replace problem code: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
