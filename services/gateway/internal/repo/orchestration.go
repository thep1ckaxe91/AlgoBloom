package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ProblemForJudging holds internal problem fields needed for dispatching judge_jobs and AI analysis.
type ProblemForJudging struct {
	ID               string
	Title            string
	TargetComplexity string
	TimeLimitMS      int
	MemoryLimitMB    int
	StoragePath      string
	Status           string
	SubtaskTiers     []SubtaskTier
}

// SubmissionForAnalysis holds submission detail plus server-computed canonical SHA-256.
type SubmissionForAnalysis struct {
	SubmissionDetail
	SourceCodeSHA256 string
}

// Job models a row in the PostgreSQL jobs table.
type Job struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Status       string         `json:"status"`
	RequestedBy  string         `json:"-"`
	ResourceType *string        `json:"resource_type"`
	ResourceID   *string        `json:"resource_id"`
	Result       map[string]any `json:"result"`
	ErrorCode    *string        `json:"error_code"`
	ErrorMessage *string        `json:"error_message"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	CompletedAt  *time.Time     `json:"completed_at"`
}

// AICacheEntry models a cached complexity diagnosis in ai_cache.
type AICacheEntry struct {
	ProblemID          string
	SourceCodeSHA256   string
	Language           string
	DetectedComplexity string
	TargetComplexity   string
	BottleneckSummary  string
	SocraticHint       string
	GuidingQuestions   []string
	ModelVersion       string
}

// CreateGeneratedProblemParams defines inputs for persisting an AI-generated problem and its verify job.
type CreateGeneratedProblemParams struct {
	Slug                 string
	Title                string
	StatementMD          string
	InputFormatMD        string
	OutputFormatMD       string
	ConstraintsMD        string
	Difficulty           int
	TimeLimitMS          int
	MemoryLimitMB        int
	TargetComplexity     string
	SampleCases          []SampleCase
	SubtaskTiers         []SubtaskTier
	GeneratorCode        string
	ReferenceSolutionCPP string
	CreatedBy            string
	TagIDs               []string
	JobPayload           map[string]any // merged into jobs.payload (JSONB ||) when the problem is attached
}

// CreateSubmissionAndJobParams defines inputs for persisting a student submission and its judge job.
type CreateSubmissionAndJobParams struct {
	ProblemID        string
	StudentID        string
	Language         string
	SourceCode       string
	SourceCodeSHA256 string
	JobPayload       map[string]any
}

// ApplyVerifyResultParams defines inputs for processing a verify_results stream event.
type ApplyVerifyResultParams struct {
	JobID        string
	ProblemID    string
	Verified     bool
	StoragePath  string
	Result       map[string]any
	ErrorCode    *string
	ErrorMessage *string
	CompletedAt  time.Time
	// NeedsReview sends a verified problem to PENDING_REVIEW instead of PUBLISHED (job still COMPLETED).
	NeedsReview bool
}

// ApplyJudgeResultParams defines inputs for processing a judge_results stream event.
type ApplyJudgeResultParams struct {
	JobID          string
	SubmissionID   string
	ProblemID      string
	Status         string
	Score          int
	MaxTimeMS      int
	MaxMemoryKB    int
	SubtaskTimings []SubtaskTiming
	CompilerOutput *string
	Result         map[string]any
	CompletedAt    time.Time
}

// ResolveTagsBySlugs fetches tags matching the provided slugs.
func (s *Store) ResolveTagsBySlugs(ctx context.Context, slugs []string) ([]Tag, error) {
	const query = `
		SELECT id::text, slug, name, category
		FROM tags
		WHERE slug = ANY($1::text[])
		ORDER BY slug ASC
	`
	rows, err := s.pool.Query(ctx, query, slugs)
	if err != nil {
		return nil, fmt.Errorf("resolve tags by slugs: %w", err)
	}
	defer rows.Close()

	tags := make([]Tag, 0, len(slugs))
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Category); err != nil {
			return nil, fmt.Errorf("scan resolved tag: %w", err)
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resolved tags: %w", err)
	}
	return tags, nil
}

// CreatePendingProblemGenerateJob inserts an initial PENDING PROBLEM_GENERATE job with resource_id = NULL.
func (s *Store) CreatePendingProblemGenerateJob(ctx context.Context, requestedBy string, payload map[string]any) (string, error) {
	jobID := uuid.NewString()
	payloadJSON, err := marshalJSONObject(payload)
	if err != nil {
		return "", fmt.Errorf("marshal job payload: %w", err)
	}

	const insertJobSQL = `
		INSERT INTO jobs (id, type, status, requested_by, resource_type, resource_id, payload)
		VALUES ($1, 'PROBLEM_GENERATE', 'PENDING', $2, 'PROBLEM', NULL, $3::jsonb)
	`
	if _, err := s.pool.Exec(ctx, insertJobSQL, jobID, requestedBy, string(payloadJSON)); err != nil {
		return "", fmt.Errorf("insert pending problem generation job: %w", err)
	}
	return jobID, nil
}

// MarkJobRunning transitions a PENDING job to RUNNING when background execution begins.
func (s *Store) MarkJobRunning(ctx context.Context, jobID string) error {
	const query = `
		UPDATE jobs
		SET status = 'RUNNING', updated_at = NOW()
		WHERE id = $1 AND status = 'PENDING'
	`
	if _, err := s.pool.Exec(ctx, query, jobID); err != nil {
		return fmt.Errorf("mark job running: %w", err)
	}
	return nil
}

// CreateGeneratedProblemForJob inserts a VERIFYING problem + problem_tags and attaches jobs.resource_id atomically.
func (s *Store) CreateGeneratedProblemForJob(ctx context.Context, jobID string, params CreateGeneratedProblemParams) (string, error) {
	problemID := uuid.NewString()
	storagePath := "/data/problems/" + problemID

	samplesJSON, err := json.Marshal(nonNilSampleCases(params.SampleCases))
	if err != nil {
		return "", fmt.Errorf("marshal sample_cases: %w", err)
	}
	tiersJSON, err := json.Marshal(nonNilSubtaskTiers(params.SubtaskTiers))
	if err != nil {
		return "", fmt.Errorf("marshal subtask_tiers: %w", err)
	}
	payloadJSON, err := marshalJSONObject(params.JobPayload)
	if err != nil {
		return "", fmt.Errorf("marshal job payload: %w", err)
	}

	slug := params.Slug
	for attempt := 0; attempt < 2; attempt++ {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return "", fmt.Errorf("begin create generated problem tx: %w", err)
		}

		var currentStatus string
		err = tx.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1 FOR UPDATE`, jobID).Scan(&currentStatus)
		if err != nil {
			_ = tx.Rollback(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				return "", fmt.Errorf("problem generation job %s not found: %w", jobID, ErrNotFound)
			}
			return "", fmt.Errorf("lock problem generation job %s: %w", jobID, err)
		}
		if currentStatus == "COMPLETED" || currentStatus == "FAILED" {
			_ = tx.Rollback(ctx)
			return "", fmt.Errorf("problem generation job %s is already %s", jobID, currentStatus)
		}

		const insertProblemSQL = `
			INSERT INTO problems (
				id, slug, title, statement_md, input_format_md, output_format_md, constraints_md,
				difficulty, time_limit_ms, memory_limit_mb, target_complexity,
				sample_cases, subtask_tiers, generator_code, reference_solution_cpp, storage_path,
				status, created_by
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13::jsonb, $14, $15, $16, 'VERIFYING', $17)
		`
		_, err = tx.Exec(ctx, insertProblemSQL,
			problemID, slug, params.Title, params.StatementMD, params.InputFormatMD, params.OutputFormatMD, params.ConstraintsMD,
			params.Difficulty, params.TimeLimitMS, params.MemoryLimitMB, params.TargetComplexity,
			string(samplesJSON), string(tiersJSON), params.GeneratorCode, params.ReferenceSolutionCPP, storagePath,
			params.CreatedBy,
		)
		if err != nil {
			_ = tx.Rollback(ctx)
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" && attempt == 0 {
				slug = fmt.Sprintf("%s-%s", params.Slug, problemID[:8])
				continue
			}
			return "", fmt.Errorf("insert problem: %w", err)
		}

		for _, tagID := range params.TagIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO problem_tags (problem_id, tag_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, problemID, tagID); err != nil {
				_ = tx.Rollback(ctx)
				return "", fmt.Errorf("insert problem_tag: %w", err)
			}
		}

		// JobPayload keys are merged into jobs.payload in the same transaction.
		const updateJobSQL = `
			UPDATE jobs
			SET resource_type = 'PROBLEM', resource_id = $2, payload = payload || $3::jsonb, updated_at = NOW()
			WHERE id = $1
		`
		if _, err := tx.Exec(ctx, updateJobSQL, jobID, problemID, string(payloadJSON)); err != nil {
			_ = tx.Rollback(ctx)
			return "", fmt.Errorf("attach problem to job: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return "", fmt.Errorf("commit generated problem tx: %w", err)
		}
		return problemID, nil
	}

	return "", fmt.Errorf("failed to insert problem after slug retry")
}

// GetProblemForJudging loads internal problem metadata needed for submission dispatch and Big-O analysis.
func (s *Store) GetProblemForJudging(ctx context.Context, problemID string) (*ProblemForJudging, error) {
	const query = `
		SELECT id::text, title, target_complexity, time_limit_ms, memory_limit_mb, storage_path, status, subtask_tiers
		FROM problems
		WHERE id = $1
	`

	var (
		p          ProblemForJudging
		tiersBytes []byte
	)
	err := s.pool.QueryRow(ctx, query, problemID).Scan(
		&p.ID, &p.Title, &p.TargetComplexity, &p.TimeLimitMS, &p.MemoryLimitMB, &p.StoragePath, &p.Status, &tiersBytes,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get problem for judging: %w", err)
	}

	p.SubtaskTiers = []SubtaskTier{}
	if len(tiersBytes) > 0 {
		if err := json.Unmarshal(tiersBytes, &p.SubtaskTiers); err != nil {
			return nil, fmt.Errorf("unmarshal subtask_tiers: %w", err)
		}
	}
	return &p, nil
}

// CreateSubmissionAndJob inserts a PENDING submission and a PENDING SUBMISSION_JUDGE job atomically.
func (s *Store) CreateSubmissionAndJob(ctx context.Context, params CreateSubmissionAndJobParams) (string, string, error) {
	submissionID := uuid.NewString()
	jobID := uuid.NewString()

	payloadJSON, err := marshalJSONObject(params.JobPayload)
	if err != nil {
		return "", "", fmt.Errorf("marshal job payload: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", "", fmt.Errorf("begin create submission tx: %w", err)
	}

	const insertSubmissionSQL = `
		INSERT INTO submissions (id, problem_id, student_id, language, source_code, source_code_sha256, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'PENDING')
	`
	if _, err := tx.Exec(ctx, insertSubmissionSQL,
		submissionID, params.ProblemID, params.StudentID, params.Language, params.SourceCode, params.SourceCodeSHA256,
	); err != nil {
		_ = tx.Rollback(ctx)
		return "", "", fmt.Errorf("insert submission: %w", err)
	}

	const insertJobSQL = `
		INSERT INTO jobs (id, type, status, requested_by, resource_type, resource_id, payload)
		VALUES ($1, 'SUBMISSION_JUDGE', 'PENDING', $2, 'SUBMISSION', $3, $4::jsonb)
	`
	if _, err := tx.Exec(ctx, insertJobSQL, jobID, params.StudentID, submissionID, string(payloadJSON)); err != nil {
		_ = tx.Rollback(ctx)
		return "", "", fmt.Errorf("insert submission judge job: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", fmt.Errorf("commit submission tx: %w", err)
	}
	return submissionID, jobID, nil
}

// GetJobByID retrieves an async job by UUID.
func (s *Store) GetJobByID(ctx context.Context, jobID string) (*Job, error) {
	const query = `
		SELECT id::text, type, status, requested_by::text, resource_type, resource_id::text,
		       result, error_code, error_message, created_at, updated_at, completed_at
		FROM jobs
		WHERE id = $1
	`

	var (
		j           Job
		resultBytes []byte
	)
	err := s.pool.QueryRow(ctx, query, jobID).Scan(
		&j.ID, &j.Type, &j.Status, &j.RequestedBy, &j.ResourceType, &j.ResourceID,
		&resultBytes, &j.ErrorCode, &j.ErrorMessage, &j.CreatedAt, &j.UpdatedAt, &j.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get job by id: %w", err)
	}

	if len(resultBytes) > 0 {
		if err := json.Unmarshal(resultBytes, &j.Result); err != nil {
			return nil, fmt.Errorf("unmarshal job result: %w", err)
		}
	}
	return &j, nil
}

// MarkJobFailed marks a non-terminal job as FAILED (e.g. if AI generation or stream enqueue fails).
func (s *Store) MarkJobFailed(ctx context.Context, jobID, errorCode, errorMessage string) error {
	const query = `
		UPDATE jobs
		SET status = 'FAILED', error_code = $2, error_message = $3, updated_at = NOW(), completed_at = NOW()
		WHERE id = $1 AND status NOT IN ('COMPLETED', 'FAILED')
	`
	if _, err := s.pool.Exec(ctx, query, jobID, errorCode, errorMessage); err != nil {
		return fmt.Errorf("mark job failed: %w", err)
	}
	return nil
}

// MarkProblemAndJobFailed marks both a non-terminal job and its VERIFYING problem as FAILED atomically.
func (s *Store) MarkProblemAndJobFailed(ctx context.Context, jobID, problemID, errorCode, errorMessage string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin mark problem and job failed tx: %w", err)
	}

	const updateJobSQL = `
		UPDATE jobs
		SET status = 'FAILED', error_code = $2, error_message = $3, updated_at = NOW(), completed_at = NOW()
		WHERE id = $1 AND status NOT IN ('COMPLETED', 'FAILED')
	`
	if _, err := tx.Exec(ctx, updateJobSQL, jobID, errorCode, errorMessage); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("mark job failed in tx: %w", err)
	}

	if problemID != "" {
		const updateProblemSQL = `
			UPDATE problems
			SET status = 'FAILED', version = version + 1, updated_at = NOW()
			WHERE id = $1 AND status = 'VERIFYING'
		`
		if _, err := tx.Exec(ctx, updateProblemSQL, problemID); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("mark verifying problem failed in tx: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit mark problem and job failed tx: %w", err)
	}
	return nil
}

// ApplyVerifyResult updates the problem and job status idempotently within a single transaction.
func (s *Store) ApplyVerifyResult(ctx context.Context, params ApplyVerifyResultParams) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin apply verify result tx: %w", err)
	}

	var (
		jobType       string
		currentStatus string
		resourceType  *string
		resourceID    *string
	)
	err = tx.QueryRow(ctx, `SELECT type, status, resource_type, resource_id::text FROM jobs WHERE id = $1 FOR UPDATE`, params.JobID).
		Scan(&jobType, &currentStatus, &resourceType, &resourceID)
	if err != nil {
		_ = tx.Rollback(ctx)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil
		}
		return fmt.Errorf("lock verify job %s: %w", params.JobID, err)
	}
	if currentStatus == "COMPLETED" || currentStatus == "FAILED" {
		_ = tx.Rollback(ctx)
		return nil
	}
	if jobType != "PROBLEM_GENERATE" || resourceType == nil || *resourceType != "PROBLEM" ||
		resourceID == nil || !strings.EqualFold(*resourceID, params.ProblemID) {
		_ = tx.Rollback(ctx)
		log.Printf("[repo] ignoring mismatched verify_result job=%s type=%s resource_type=%v resource_id=%v msg_problem=%s",
			params.JobID, jobType, derefStr(resourceType), derefStr(resourceID), params.ProblemID)
		return nil
	}

	problemStatus := "FAILED"
	jobStatus := "FAILED"
	if params.Verified {
		problemStatus = "PUBLISHED"
		jobStatus = "COMPLETED"
		if params.NeedsReview {
			problemStatus = "PENDING_REVIEW"
		}
	}

	const updateProblemSQL = `
		UPDATE problems
		SET status = $2,
		    storage_path = COALESCE(NULLIF($3, ''), storage_path),
		    version = version + 1,
		    updated_at = NOW()
		WHERE id = $1
	`
	tag, err := tx.Exec(ctx, updateProblemSQL, params.ProblemID, problemStatus, params.StoragePath)
	if err != nil {
		_ = tx.Rollback(ctx)
		if isInvalidUUIDErr(err) {
			return nil
		}
		return fmt.Errorf("update problem from verify_results: %w", err)
	}
	if tag.RowsAffected() == 0 {
		_ = tx.Rollback(ctx)
		log.Printf("[repo] ignoring verify_result for missing problem job=%s problem=%s", params.JobID, params.ProblemID)
		return nil
	}

	var resultJSON *string
	if params.Result != nil {
		raw, err := json.Marshal(params.Result)
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("marshal verify job result: %w", err)
		}
		s := string(raw)
		resultJSON = &s
	}

	const updateJobSQL = `
		UPDATE jobs
		SET status = $2,
		    result = $3::jsonb,
		    error_code = $4,
		    error_message = $5,
		    updated_at = NOW(),
		    completed_at = $6
		WHERE id = $1
	`
	if _, err := tx.Exec(ctx, updateJobSQL, params.JobID, jobStatus, resultJSON, params.ErrorCode, params.ErrorMessage, params.CompletedAt); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("update verify job: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit apply verify result tx: %w", err)
	}
	return nil
}

// ApplyJudgeResult updates the submission and job status idempotently within a single transaction.
func (s *Store) ApplyJudgeResult(ctx context.Context, params ApplyJudgeResultParams) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin apply judge result tx: %w", err)
	}

	var (
		jobType       string
		currentStatus string
		resourceType  *string
		resourceID    *string
	)
	err = tx.QueryRow(ctx, `SELECT type, status, resource_type, resource_id::text FROM jobs WHERE id = $1 FOR UPDATE`, params.JobID).
		Scan(&jobType, &currentStatus, &resourceType, &resourceID)
	if err != nil {
		_ = tx.Rollback(ctx)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil
		}
		return fmt.Errorf("lock judge job %s: %w", params.JobID, err)
	}
	if currentStatus == "COMPLETED" || currentStatus == "FAILED" {
		_ = tx.Rollback(ctx)
		return nil
	}
	if jobType != "SUBMISSION_JUDGE" || resourceType == nil || *resourceType != "SUBMISSION" ||
		resourceID == nil || !strings.EqualFold(*resourceID, params.SubmissionID) || strings.TrimSpace(params.ProblemID) == "" {
		_ = tx.Rollback(ctx)
		log.Printf("[repo] ignoring mismatched judge_result job=%s type=%s resource_type=%v resource_id=%v msg_sub=%s msg_prob=%s",
			params.JobID, jobType, derefStr(resourceType), derefStr(resourceID), params.SubmissionID, params.ProblemID)
		return nil
	}

	timings := params.SubtaskTimings
	if timings == nil {
		timings = []SubtaskTiming{}
	}
	timingsJSON, err := json.Marshal(timings)
	if err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("marshal subtask_timings: %w", err)
	}

	const updateSubSQL = `
		UPDATE submissions
		SET status = $3,
		    score = $4,
		    max_time_ms = $5,
		    max_memory_kb = $6,
		    subtask_timings = $7::jsonb,
		    compiler_output = $8,
		    version = version + 1,
		    judged_at = $9
		WHERE id = $1 AND problem_id = $2
	`
	tag, err := tx.Exec(ctx, updateSubSQL,
		params.SubmissionID, params.ProblemID, params.Status, params.Score, params.MaxTimeMS, params.MaxMemoryKB,
		string(timingsJSON), params.CompilerOutput, params.CompletedAt,
	)
	if err != nil {
		_ = tx.Rollback(ctx)
		if isInvalidUUIDErr(err) {
			return nil
		}
		return fmt.Errorf("update submission from judge_results: %w", err)
	}
	if tag.RowsAffected() == 0 {
		_ = tx.Rollback(ctx)
		log.Printf("[repo] ignoring judge_result with mismatched submission/problem job=%s sub=%s problem=%s",
			params.JobID, params.SubmissionID, params.ProblemID)
		return nil
	}

	var resultJSON *string
	if params.Result != nil {
		raw, err := json.Marshal(params.Result)
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("marshal judge job result: %w", err)
		}
		s := string(raw)
		resultJSON = &s
	}

	const updateJobSQL = `
		UPDATE jobs
		SET status = 'COMPLETED',
		    result = $2::jsonb,
		    updated_at = NOW(),
		    completed_at = $3
		WHERE id = $1
	`
	if _, err := tx.Exec(ctx, updateJobSQL, params.JobID, resultJSON, params.CompletedAt); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("update judge job: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit apply judge result tx: %w", err)
	}
	return nil
}

// GetSubmissionForAnalysis retrieves submission fields plus source_code_sha256 for internal Big-O analysis.
func (s *Store) GetSubmissionForAnalysis(ctx context.Context, submissionID string) (*SubmissionForAnalysis, error) {
	const query = `
		SELECT id::text, problem_id::text, student_id::text, language, source_code, source_code_sha256,
		       status, score, max_time_ms, max_memory_kb, subtask_timings,
		       compiler_output, version, created_at, judged_at
		FROM submissions
		WHERE id = $1
	`

	var (
		sub          SubmissionForAnalysis
		timingsBytes []byte
	)
	err := s.pool.QueryRow(ctx, query, submissionID).Scan(
		&sub.ID, &sub.ProblemID, &sub.StudentID, &sub.Language, &sub.SourceCode, &sub.SourceCodeSHA256,
		&sub.Status, &sub.Score, &sub.MaxTimeMS, &sub.MaxMemoryKB, &timingsBytes,
		&sub.CompilerOutput, &sub.Version, &sub.CreatedAt, &sub.JudgedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get submission for analysis: %w", err)
	}

	sub.SubtaskTimings = []SubtaskTiming{}
	if len(timingsBytes) > 0 {
		if err := json.Unmarshal(timingsBytes, &sub.SubtaskTimings); err != nil {
			return nil, fmt.Errorf("unmarshal subtask_timings: %w", err)
		}
	}
	return &sub, nil
}

// GetAICache looks up a cached Big-O diagnosis by (problem_id, source_code_sha256).
func (s *Store) GetAICache(ctx context.Context, problemID, sha256Hex string) (*AICacheEntry, error) {
	const query = `
		SELECT problem_id::text, source_code_sha256, language, detected_complexity, target_complexity,
		       bottleneck_summary, socratic_hint, guiding_questions, model_version
		FROM ai_cache
		WHERE problem_id = $1 AND source_code_sha256 = $2
	`

	var (
		entry          AICacheEntry
		questionsBytes []byte
	)
	err := s.pool.QueryRow(ctx, query, problemID, sha256Hex).Scan(
		&entry.ProblemID, &entry.SourceCodeSHA256, &entry.Language,
		&entry.DetectedComplexity, &entry.TargetComplexity,
		&entry.BottleneckSummary, &entry.SocraticHint, &questionsBytes, &entry.ModelVersion,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get ai_cache: %w", err)
	}

	entry.GuidingQuestions = []string{}
	if len(questionsBytes) > 0 {
		if err := json.Unmarshal(questionsBytes, &entry.GuidingQuestions); err != nil {
			return nil, fmt.Errorf("unmarshal guiding_questions: %w", err)
		}
		if entry.GuidingQuestions == nil {
			entry.GuidingQuestions = []string{}
		}
	}
	return &entry, nil
}

// InsertAICache inserts a new Big-O analysis entry idempotently on (problem_id, source_code_sha256).
func (s *Store) InsertAICache(ctx context.Context, entry AICacheEntry) error {
	questions := entry.GuidingQuestions
	if questions == nil {
		questions = []string{}
	}
	questionsJSON, err := json.Marshal(questions)
	if err != nil {
		return fmt.Errorf("marshal guiding_questions: %w", err)
	}

	modelVer := entry.ModelVersion
	if modelVer == "" {
		modelVer = "gemini-3.8-flash"
	}

	const query = `
		INSERT INTO ai_cache (
			problem_id, source_code_sha256, language, detected_complexity, target_complexity,
			bottleneck_summary, socratic_hint, guiding_questions, model_version
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9)
		ON CONFLICT (problem_id, source_code_sha256) DO UPDATE
		SET language            = EXCLUDED.language,
		    detected_complexity = EXCLUDED.detected_complexity,
		    target_complexity   = EXCLUDED.target_complexity,
		    bottleneck_summary  = EXCLUDED.bottleneck_summary,
		    socratic_hint       = EXCLUDED.socratic_hint,
		    guiding_questions   = EXCLUDED.guiding_questions,
		    model_version       = EXCLUDED.model_version,
		    created_at          = NOW()
		WHERE LOWER(ai_cache.model_version) LIKE 'mock-%'
		  AND LOWER(EXCLUDED.model_version) NOT LIKE 'mock-%'
	`
	if _, err := s.pool.Exec(ctx, query,
		entry.ProblemID, entry.SourceCodeSHA256, entry.Language,
		entry.DetectedComplexity, entry.TargetComplexity,
		entry.BottleneckSummary, entry.SocraticHint, string(questionsJSON), modelVer,
	); err != nil {
		return fmt.Errorf("insert ai_cache: %w", err)
	}
	return nil
}

func isInvalidUUIDErr(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "22P02"
}

func derefStr(v *string) string {
	if v == nil {
		return "<nil>"
	}
	return *v
}

func nonNilSampleCases(cases []SampleCase) []SampleCase {
	if cases == nil {
		return []SampleCase{}
	}
	return cases
}

func nonNilSubtaskTiers(tiers []SubtaskTier) []SubtaskTier {
	if tiers == nil {
		return []SubtaskTier{}
	}
	return tiers
}

func marshalJSONObject(obj map[string]any) ([]byte, error) {
	if obj == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(obj)
}
