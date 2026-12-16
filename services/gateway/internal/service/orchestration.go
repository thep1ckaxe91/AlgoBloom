package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/auth"
	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

const (
	maxAIWeakTags            = 20
	maxAITagSlugLen          = 64
	maxAIProblemTitleLen     = 200
	maxAITargetComplexityLen = 64
	maxAISourceCodeLen       = 65536
	maxAISubtaskTimings      = 4
	maxAITimingStatusLen     = 16
)

// GenerateProblemInput defines validated input for POST /api/v1/problems/generate.
type GenerateProblemInput struct {
	Tags            []string
	Difficulty      int
	TargetStudentID *string
	TimeLimitMS     int
	MemoryLimitMB   int
}

// AcceptedJobResult matches OpenAPI AcceptedJobResponse.
type AcceptedJobResult struct {
	JobID   string `json:"job_id"`
	Type    string `json:"type"`
	Status  string `json:"status"`
	PollURL string `json:"poll_url"`
}

// CreateSubmissionInput defines validated input for POST /api/v1/submissions.
type CreateSubmissionInput struct {
	ProblemID  string
	Language   string
	SourceCode string
}

// AcceptedSubmissionResult matches OpenAPI AcceptedSubmissionResponse.
type AcceptedSubmissionResult struct {
	AcceptedJobResult
	SubmissionID string `json:"submission_id"`
}

// BigOAnalysisResult matches OpenAPI BigOAnalysisResponse.
type BigOAnalysisResult struct {
	SubmissionID       string   `json:"submission_id"`
	DetectedComplexity string   `json:"detected_complexity"`
	TargetComplexity   string   `json:"target_complexity"`
	BottleneckSummary  string   `json:"bottleneck_summary"`
	SocraticHint       string   `json:"socratic_hint"`
	GuidingQuestions   []string `json:"guiding_questions"`
	Cached             bool     `json:"cached"`
}

// GenerateProblem validates request + tags, persists a PENDING job, returns 202 Accepted immediately,
// and dispatches AI generation -> VERIFYING problem persistence -> `verify_jobs` in a managed background goroutine.
func (o *Orchestrator) GenerateProblem(ctx context.Context, teacherID string, input GenerateProblemInput) (*AcceptedJobResult, error) {
	if o.orchStore == nil || o.broker == nil || o.aiClient == nil {
		return nil, fmt.Errorf("problem generation dependencies are not configured")
	}

	uniqueSlugs := dedupeSlugs(input.Tags)
	for _, slug := range uniqueSlugs {
		if utf8.RuneCountInString(slug) > maxAITagSlugLen {
			return nil, &ValidationError{
				Message: "One or more fields failed validation.",
				Issues:  []ValidationIssue{{Field: "tags", Reason: fmt.Sprintf("tag slug exceeds %d characters", maxAITagSlugLen)}},
			}
		}
	}
	resolvedTags, err := o.orchStore.ResolveTagsBySlugs(ctx, uniqueSlugs)
	if err != nil {
		return nil, err
	}
	if len(resolvedTags) != len(uniqueSlugs) {
		return nil, &ValidationError{
			Message: "One or more fields failed validation.",
			Issues:  []ValidationIssue{{Field: "tags", Reason: "one or more tag slugs do not exist"}},
		}
	}

	var weaknessCtx *AIStudentWeaknessContext
	if input.TargetStudentID != nil && *input.TargetStudentID != "" {
		weakness, err := o.GetStudentWeaknesses(ctx, auth.RoleTeacher, teacherID, *input.TargetStudentID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, &ValidationError{
					Message: "One or more fields failed validation.",
					Issues:  []ValidationIssue{{Field: "target_student_id", Reason: "target student does not exist"}},
				}
			}
			return nil, err
		}
		weakSlugs := make([]string, 0, min(len(weakness.WeakTags), maxAIWeakTags))
		for _, wt := range weakness.WeakTags {
			slug := strings.TrimSpace(wt.TagSlug)
			if slug == "" || utf8.RuneCountInString(slug) > maxAITagSlugLen {
				continue
			}
			weakSlugs = append(weakSlugs, slug)
			if len(weakSlugs) >= maxAIWeakTags {
				break
			}
		}
		weaknessCtx = &AIStudentWeaknessContext{
			WeakTags:              weakSlugs,
			RecommendedDifficulty: weakness.RecommendedDifficulty,
		}
	}

	reqID := RequestIDFromContext(ctx)

	select {
	case o.genSem <- struct{}{}:
	default:
		return nil, &RateLimitError{
			RetryAfterSeconds: 15,
			Message:           "Too many concurrent problem generation jobs in progress. Retry after backoff.",
		}
	}
	releaseSem := true
	defer func() {
		if releaseSem {
			<-o.genSem
		}
	}()

	o.bgMu.Lock()
	if o.bgClosed {
		o.bgMu.Unlock()
		return nil, fmt.Errorf("gateway is shutting down")
	}
	o.bgMu.Unlock()

	tagIDs := make([]string, 0, len(resolvedTags))
	for _, t := range resolvedTags {
		tagIDs = append(tagIDs, t.ID)
	}

	jobPayload := map[string]any{
		"tags":              uniqueSlugs,
		"difficulty":        input.Difficulty,
		"target_student_id": input.TargetStudentID,
		"time_limit_ms":     input.TimeLimitMS,
		"memory_limit_mb":   input.MemoryLimitMB,
	}

	jobID, err := o.orchStore.CreatePendingProblemGenerateJob(ctx, teacherID, jobPayload)
	if err != nil {
		return nil, err
	}

	o.bgMu.Lock()
	if o.bgClosed {
		o.bgMu.Unlock()
		o.markBackgroundJobFailed(jobID, "GATEWAY_SHUTDOWN", "Gateway is shutting down before generation started.")
		return nil, fmt.Errorf("gateway is shutting down")
	}
	o.bgWG.Add(1)
	bgCtx := o.bgCtx
	o.bgMu.Unlock()

	releaseSem = false
	go o.runGenerateProblemBackground(bgCtx, reqID, jobID, teacherID, uniqueSlugs, tagIDs, input, weaknessCtx, jobPayload)

	return &AcceptedJobResult{
		JobID:   jobID,
		Type:    "PROBLEM_GENERATE",
		Status:  "PENDING",
		PollURL: "/api/v1/jobs/" + jobID,
	}, nil
}

func (o *Orchestrator) runGenerateProblemBackground(
	bgCtx context.Context,
	reqID string,
	jobID string,
	teacherID string,
	uniqueSlugs []string,
	tagIDs []string,
	input GenerateProblemInput,
	weaknessCtx *AIStudentWeaknessContext,
	jobPayload map[string]any,
) {
	defer o.bgWG.Done()
	defer func() { <-o.genSem }()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[orchestration] panic in background generate job %s: %v", jobID, r)
			o.markBackgroundJobFailed(jobID, "INTERNAL_ERROR", "Unexpected internal error during problem generation.")
		}
	}()

	runCtx, runCancel := context.WithTimeout(bgCtx, 5*time.Second)
	err := o.orchStore.MarkJobRunning(runCtx, jobID)
	runCancel()
	if err != nil {
		log.Printf("[orchestration] mark job %s RUNNING failed: %v", jobID, err)
		if bgCtx.Err() != nil {
			o.markBackgroundJobFailed(jobID, "GATEWAY_SHUTDOWN", "Gateway shut down while problem generation was in progress.")
			return
		}
	}

	genTimeout := o.generateTimeout
	if genTimeout <= 0 {
		genTimeout = DefaultAIGenerateTimeout
	}
	aiCtx, aiCancel := context.WithTimeout(WithRequestID(bgCtx, reqID), genTimeout)
	aiReq := AIGenerateProblemRequest{
		Tags:                   uniqueSlugs,
		Difficulty:             input.Difficulty,
		TimeLimitMS:            input.TimeLimitMS,
		MemoryLimitMB:          input.MemoryLimitMB,
		StudentWeaknessContext: weaknessCtx,
	}
	generated, err := o.aiClient.GenerateProblem(aiCtx, aiReq)
	if err != nil {
		errCode, errMsg := classifyAIGenerateError(bgCtx, aiCtx, err)
		aiCancel()
		log.Printf("[orchestration] background generate job %s failed (request_id=%s code=%s): %v", jobID, reqID, errCode, internalErrorDetail(err))
		o.markBackgroundJobFailed(jobID, errCode, errMsg)
		return
	}
	aiCancel()

	// The oracle runs before the problem is saved, so a crash or shutdown while it runs leaves no
	// VERIFYING problem without a verify job. fetchOracle never fails; on shutdown it returns nil.
	oracle := o.fetchOracle(bgCtx, reqID, jobID, generated)

	if bgCtx.Err() != nil {
		o.markBackgroundJobFailed(jobID, "GATEWAY_SHUTDOWN", "Gateway shut down before generated problem could be persisted.")
		return
	}

	storedPayload := jobPayload
	if o.oracle.enabled {
		storedPayload = withVerifyState(jobPayload, aiReq, oracle)
	}

	dbCtx, dbCancel := context.WithTimeout(context.Background(), 10*time.Second)
	problemID, err := o.orchStore.CreateGeneratedProblemForJob(dbCtx, jobID, repo.CreateGeneratedProblemParams{
		Slug:                 generated.Slug,
		Title:                generated.Title,
		StatementMD:          generated.StatementMD,
		InputFormatMD:        generated.InputFormatMD,
		OutputFormatMD:       generated.OutputFormatMD,
		ConstraintsMD:        generated.ConstraintsMD,
		Difficulty:           input.Difficulty,
		TimeLimitMS:          input.TimeLimitMS,
		MemoryLimitMB:        input.MemoryLimitMB,
		TargetComplexity:     generated.TargetComplexity,
		SampleCases:          generated.SampleCases,
		SubtaskTiers:         generated.SubtaskTiers,
		GeneratorCode:        generated.GeneratorCode,
		ReferenceSolutionCPP: generated.ReferenceSolutionCPP,
		CreatedBy:            teacherID,
		TagIDs:               tagIDs,
		JobPayload:           storedPayload,
	})
	dbCancel()
	if err != nil {
		log.Printf("[orchestration] persist generated problem for job %s failed: %v", jobID, err)
		o.markBackgroundJobFailed(jobID, "PERSIST_PROBLEM_FAILED", "Failed to save generated problem. Please retry.")
		return
	}

	tiers := make([]gwredis.SubtaskTierPayload, 0, len(generated.SubtaskTiers))
	for _, tier := range generated.SubtaskTiers {
		tiers = append(tiers, gwredis.SubtaskTierPayload{
			Tier:        tier.Tier,
			MaxN:        tier.MaxN,
			Points:      tier.Points,
			TimeLimitMS: tier.TimeLimitMS,
		})
	}

	pubCtx, pubCancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, err = o.broker.PublishVerifyJob(pubCtx, gwredis.VerifyJobMessage{
		JobID:                jobID,
		ProblemID:            problemID,
		Oracle:               oracle,
		GeneratorCode:        generated.GeneratorCode,
		ReferenceSolutionCPP: generated.ReferenceSolutionCPP,
		TimeLimitMS:          input.TimeLimitMS,
		MemoryLimitMB:        input.MemoryLimitMB,
		SubtaskTiers:         tiers,
		EnqueuedAt:           o.now().UTC().Format(time.RFC3339),
	})
	pubCancel()
	if err != nil {
		log.Printf("[orchestration] publish verify_jobs for job %s problem %s failed: %v", jobID, problemID, err)
		failCtx, failCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer failCancel()
		if markErr := o.orchStore.MarkProblemAndJobFailed(failCtx, jobID, problemID, "BROKER_ENQUEUE_FAILED", "Failed to enqueue verification job. Please retry."); markErr != nil {
			log.Printf("[orchestration] MarkProblemAndJobFailed(%s, %s) failed: %v", jobID, problemID, markErr)
		}
	}
}

func internalErrorDetail(err error) error {
	var rateErr *RateLimitError
	if errors.As(err, &rateErr) && rateErr.Err != nil {
		return rateErr.Err
	}
	var aiErr *AIError
	if errors.As(err, &aiErr) && aiErr.Err != nil {
		return aiErr.Err
	}
	return err
}

func (o *Orchestrator) markBackgroundJobFailed(jobID, errCode, errMsg string) {
	failCtx, failCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer failCancel()
	if err := o.orchStore.MarkJobFailed(failCtx, jobID, errCode, errMsg); err != nil {
		log.Printf("[orchestration] MarkJobFailed(%s, %s) failed: %v", jobID, errCode, err)
	}
}

func classifyAIGenerateError(bgCtx, aiCtx context.Context, err error) (string, string) {
	if bgCtx.Err() != nil {
		return "GATEWAY_SHUTDOWN", "Gateway shut down while problem generation was in progress."
	}
	var rateErr *RateLimitError
	if errors.As(err, &rateErr) {
		code := strings.TrimSpace(rateErr.UpstreamCode)
		if code == "" {
			code = "UPSTREAM_RATE_LIMITED"
		}
		return code, publicAIMessageForCode(code)
	}
	var aiErr *AIError
	if errors.As(err, &aiErr) {
		code := strings.TrimSpace(aiErr.Code)
		if code == "" {
			code = "AI_SERVICE_ERROR"
		}
		msg := strings.TrimSpace(aiErr.Message)
		if msg == "" {
			msg = publicAIMessageForCode(code)
		}
		return code, msg
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(aiCtx.Err(), context.DeadlineExceeded) {
		return "UPSTREAM_TIMEOUT", publicAITimeoutMessage
	}
	return "AI_SERVICE_ERROR", publicAIGenericErrorMessage
}

// CreateSubmission canonicalizes source code on the server, computes SHA-256,
// persists submission + PENDING job, and enqueues `judge_jobs`.
func (o *Orchestrator) CreateSubmission(ctx context.Context, studentID string, viewerRole auth.Role, input CreateSubmissionInput) (*AcceptedSubmissionResult, error) {
	if o.orchStore == nil || o.broker == nil {
		return nil, fmt.Errorf("submission orchestration dependencies are not configured")
	}

	problem, err := o.orchStore.GetProblemForJudging(ctx, input.ProblemID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if problem.Status != "PUBLISHED" {
		if viewerRole != auth.RoleTeacher {
			return nil, ErrNotFound
		}
		return nil, &ValidationError{
			Message: "Problem is not published for judging yet.",
			Issues:  []ValidationIssue{{Field: "problem_id", Reason: "problem must be PUBLISHED"}},
		}
	}

	// ADR-05: Always canonicalize and compute SHA-256 server-side.
	sha256Hex := CanonicalSHA256(input.Language, input.SourceCode)

	submissionID, jobID, err := o.orchStore.CreateSubmissionAndJob(ctx, repo.CreateSubmissionAndJobParams{
		ProblemID:        problem.ID,
		StudentID:        studentID,
		Language:         input.Language,
		SourceCode:       input.SourceCode,
		SourceCodeSHA256: sha256Hex,
		JobPayload: map[string]any{
			"problem_id": problem.ID,
			"language":   input.Language,
		},
	})
	if err != nil {
		return nil, err
	}

	tiers := make([]gwredis.SubtaskTierPayload, 0, len(problem.SubtaskTiers))
	for _, tier := range problem.SubtaskTiers {
		tiers = append(tiers, gwredis.SubtaskTierPayload{
			Tier:        tier.Tier,
			MaxN:        tier.MaxN,
			Points:      tier.Points,
			TimeLimitMS: tier.TimeLimitMS,
		})
	}

	if _, err := o.broker.PublishJudgeJob(ctx, gwredis.JudgeJobMessage{
		JobID:         jobID,
		SubmissionID:  submissionID,
		ProblemID:     problem.ID,
		StoragePath:   problem.StoragePath,
		Language:      input.Language,
		SourceCode:    input.SourceCode,
		TimeLimitMS:   problem.TimeLimitMS,
		MemoryLimitMB: problem.MemoryLimitMB,
		SubtaskTiers:  tiers,
		EnqueuedAt:    o.now().UTC().Format(time.RFC3339),
	}); err != nil {
		_ = o.orchStore.MarkJobFailed(context.Background(), jobID, "BROKER_ENQUEUE_FAILED", "Failed to enqueue judging job. Please retry.")
		return nil, fmt.Errorf("publish judge_jobs: %w", err)
	}

	return &AcceptedSubmissionResult{
		AcceptedJobResult: AcceptedJobResult{
			JobID:   jobID,
			Type:    "SUBMISSION_JUDGE",
			Status:  "PENDING",
			PollURL: "/api/v1/jobs/" + jobID,
		},
		SubmissionID: submissionID,
	}, nil
}

// GetJobByID retrieves async job status after enforcing owner or TEACHER access.
func (o *Orchestrator) GetJobByID(ctx context.Context, viewerRole auth.Role, viewerID, jobID string) (*repo.Job, error) {
	if o.orchStore == nil {
		return nil, fmt.Errorf("job store is not configured")
	}

	job, err := o.orchStore.GetJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if viewerRole != auth.RoleTeacher && !strings.EqualFold(job.RequestedBy, viewerID) {
		return nil, ErrForbidden
	}
	return job, nil
}

// HandleVerifyResult persists a verify_results message from Redis Streams to PostgreSQL.
func (o *Orchestrator) HandleVerifyResult(ctx context.Context, msg gwredis.VerifyResultMessage) error {
	if o.orchStore == nil {
		return fmt.Errorf("orchestration store is not configured")
	}

	completedAt := parseCompletedAt(msg.CompletedAt, o.now())
	resultMap := map[string]any{
		"verified":           msg.Verified,
		"tiers_passed":       countPassedBenchmarks(msg.SubtaskBenchmarks),
		"subtask_benchmarks": msg.SubtaskBenchmarks,
	}
	return o.orchStore.ApplyVerifyResult(ctx, repo.ApplyVerifyResultParams{
		JobID:        msg.JobID,
		ProblemID:    msg.ProblemID,
		Verified:     msg.Verified,
		StoragePath:  msg.StoragePath,
		Result:       resultMap,
		ErrorCode:    msg.ErrorCode,
		ErrorMessage: msg.ErrorMessage,
		CompletedAt:  completedAt,
	})
}

// HandleJudgeResult persists a judge_results message from Redis Streams to PostgreSQL.
func (o *Orchestrator) HandleJudgeResult(ctx context.Context, msg gwredis.JudgeResultMessage) error {
	if o.orchStore == nil {
		return fmt.Errorf("orchestration store is not configured")
	}

	completedAt := parseCompletedAt(msg.CompletedAt, o.now())
	timings := make([]repo.SubtaskTiming, 0, len(msg.SubtaskTimings))
	for _, t := range msg.SubtaskTimings {
		timings = append(timings, repo.SubtaskTiming{
			Tier:        t.Tier,
			MaxN:        t.MaxN,
			Status:      t.Status,
			TimeMS:      t.TimeMS,
			MemoryKB:    t.MemoryKB,
			PassedCases: t.PassedCases,
			TotalCases:  t.TotalCases,
		})
	}

	var compilerOutput *string
	if msg.Status == "CE" && msg.CompilerOutput != nil {
		if trimmed := strings.TrimSpace(*msg.CompilerOutput); trimmed != "" {
			compilerOutput = &trimmed
		}
	}

	resultMap := map[string]any{
		"submission_id": msg.SubmissionID,
		"status":        msg.Status,
		"score":         msg.Score,
		"max_time_ms":   msg.MaxTimeMS,
		"max_memory_kb": msg.MaxMemoryKB,
	}
	return o.orchStore.ApplyJudgeResult(ctx, repo.ApplyJudgeResultParams{
		JobID:          msg.JobID,
		SubmissionID:   msg.SubmissionID,
		ProblemID:      msg.ProblemID,
		Status:         msg.Status,
		Score:          msg.Score,
		MaxTimeMS:      msg.MaxTimeMS,
		MaxMemoryKB:    msg.MaxMemoryKB,
		SubtaskTimings: timings,
		CompilerOutput: compilerOutput,
		Result:         resultMap,
		CompletedAt:    completedAt,
	})
}

// AnalyzeSubmission performs on-demand Big-O analysis guarded by:
// 1) Ownership check, 2) CE/unjudged 422 gate, 3) Canonical SHA-256 ai_cache lookup,
// and 4) singleflight in-flight deduplication + idempotent cache insert (ADR-05).
func (o *Orchestrator) AnalyzeSubmission(ctx context.Context, viewerRole auth.Role, viewerID, submissionID string) (*BigOAnalysisResult, error) {
	if o.orchStore == nil || o.aiClient == nil {
		return nil, fmt.Errorf("analysis dependencies are not configured")
	}

	sub, err := o.orchStore.GetSubmissionForAnalysis(ctx, submissionID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if viewerRole != auth.RoleTeacher && !strings.EqualFold(sub.StudentID, viewerID) {
		return nil, ErrForbidden
	}

	// Layer 2: CE, unjudged, verdict whitelist, and AI internal schema bounds gate (422 VALIDATION_ERROR).
	switch sub.Status {
	case "CE":
		return nil, &ValidationError{
			Message: "Cannot analyze complexity for a submission with Compile Error (CE).",
			Issues:  []ValidationIssue{{Field: "status", Reason: "submission has status CE; fix compilation errors before requesting Big-O analysis"}},
		}
	case "PENDING", "RUNNING":
		return nil, &ValidationError{
			Message: "Submission is still being judged.",
			Issues:  []ValidationIssue{{Field: "status", Reason: "submission judging has not completed yet"}},
		}
	case "IE":
		return nil, &ValidationError{
			Message: "Cannot analyze complexity for an Internal Error (IE) submission.",
			Issues:  []ValidationIssue{{Field: "status", Reason: "submission ended with internal judge error (IE)"}},
		}
	case "AC", "WA", "TLE", "MLE", "RE":
	default:
		return nil, &ValidationError{
			Message: "Submission verdict is not eligible for Big-O analysis.",
			Issues:  []ValidationIssue{{Field: "status", Reason: "verdict must be one of AC, WA, TLE, MLE, RE"}},
		}
	}
	if len(sub.SubtaskTimings) < 1 || len(sub.SubtaskTimings) > maxAISubtaskTimings {
		return nil, &ValidationError{
			Message: "Cannot analyze complexity without valid tiered subtask timings.",
			Issues:  []ValidationIssue{{Field: "subtask_timings", Reason: fmt.Sprintf("subtask_timings must contain between 1 and %d tiers", maxAISubtaskTimings)}},
		}
	}
	switch sub.Language {
	case "cpp17", "cpp20", "python3":
	default:
		return nil, &ValidationError{
			Message: "Submission language is not supported for Big-O analysis.",
			Issues:  []ValidationIssue{{Field: "language", Reason: "must be cpp17, cpp20, or python3"}},
		}
	}
	if codeLen := utf8.RuneCountInString(sub.SourceCode); codeLen < 1 || codeLen > maxAISourceCodeLen {
		return nil, &ValidationError{
			Message: "Submission source code exceeds AI analysis bounds.",
			Issues:  []ValidationIssue{{Field: "source_code", Reason: fmt.Sprintf("must be between 1 and %d characters", maxAISourceCodeLen)}},
		}
	}

	// Layer 3: Server-canonicalized SHA-256 lookup.
	sha256Hex := strings.TrimSpace(sub.SourceCodeSHA256)
	if len(sha256Hex) != 64 {
		sha256Hex = CanonicalSHA256(sub.Language, sub.SourceCode)
	}

	if !o.bypassAICache {
		if cachedEntry, err := o.orchStore.GetAICache(ctx, sub.ProblemID, sha256Hex); err == nil {
			if o.isUsableAICacheEntry(cachedEntry) {
				return cacheEntryToResult(sub.ID, cachedEntry, true), nil
			}
		} else if !errors.Is(err, repo.ErrNotFound) {
			return nil, err
		}
	}

	// Layer 4: singleflight deduplication per (problem_id, canonical_sha256).
	reqID := RequestIDFromContext(ctx)
	sfKey := "analyze:" + sub.ProblemID + ":" + sha256Hex
	val, err, _ := o.analyzeGroup.Do(sfKey, func() (any, error) {
		// Detached context prevents a single client aborting the shared AI call for peer tabs,
		// while still propagating X-Request-ID and respecting configured analyzeTimeout.
		workTimeout := o.analyzeTimeout
		if workTimeout <= 0 {
			workTimeout = DefaultAIAnalyzeTimeout
		}
		workCtx, cancel := context.WithTimeout(WithRequestID(context.Background(), reqID), workTimeout+5*time.Second)
		defer cancel()

		if !o.bypassAICache {
			if cachedEntry, err := o.orchStore.GetAICache(workCtx, sub.ProblemID, sha256Hex); err == nil {
				if o.isUsableAICacheEntry(cachedEntry) {
					return &aiAnalysisOutcome{entry: cachedEntry, cached: true}, nil
				}
			} else if !errors.Is(err, repo.ErrNotFound) {
				return nil, err
			}
		}

		problem, err := o.orchStore.GetProblemForJudging(workCtx, sub.ProblemID)
		if err != nil {
			return nil, err
		}

		timingsInput := make([]AISubtaskTimingInput, 0, len(sub.SubtaskTimings))
		for _, t := range sub.SubtaskTimings {
			timingsInput = append(timingsInput, AISubtaskTimingInput{
				Tier:     t.Tier,
				MaxN:     t.MaxN,
				Status:   truncateRunes(strings.TrimSpace(t.Status), maxAITimingStatusLen),
				TimeMS:   t.TimeMS,
				MemoryKB: t.MemoryKB,
			})
		}

		aiResp, err := o.aiClient.AnalyzeComplexity(workCtx, AIAnalyzeComplexityRequest{
			ProblemTitle:     truncateRunes(problem.Title, maxAIProblemTitleLen),
			TargetComplexity: truncateRunes(problem.TargetComplexity, maxAITargetComplexityLen),
			Language:         sub.Language,
			SourceCode:       sub.SourceCode,
			Verdict:          sub.Status,
			SubtaskTimings:   timingsInput,
		})
		if err != nil {
			return nil, err
		}

		questions := aiResp.GuidingQuestions
		if questions == nil {
			questions = []string{}
		}
		targetComplexity := aiResp.TargetComplexity
		if targetComplexity == "" {
			targetComplexity = problem.TargetComplexity
		}

		newEntry := repo.AICacheEntry{
			ProblemID:          sub.ProblemID,
			SourceCodeSHA256:   sha256Hex,
			Language:           sub.Language,
			DetectedComplexity: aiResp.DetectedComplexity,
			TargetComplexity:   targetComplexity,
			BottleneckSummary:  aiResp.BottleneckSummary,
			SocraticHint:       aiResp.SocraticHint,
			GuidingQuestions:   questions,
			ModelVersion:       aiResp.ModelVersion,
		}
		if o.shouldStoreAICacheEntry(newEntry.ModelVersion) {
			if err := o.orchStore.InsertAICache(workCtx, newEntry); err != nil {
				return nil, err
			}
		}
		return &aiAnalysisOutcome{entry: &newEntry, cached: false}, nil
	})
	if err != nil {
		return nil, err
	}

	outcome := val.(*aiAnalysisOutcome)
	return cacheEntryToResult(sub.ID, outcome.entry, outcome.cached), nil
}

type aiAnalysisOutcome struct {
	entry  *repo.AICacheEntry
	cached bool
}

func cacheEntryToResult(submissionID string, entry *repo.AICacheEntry, cached bool) *BigOAnalysisResult {
	questions := entry.GuidingQuestions
	if questions == nil {
		questions = []string{}
	}
	return &BigOAnalysisResult{
		SubmissionID:       submissionID,
		DetectedComplexity: entry.DetectedComplexity,
		TargetComplexity:   entry.TargetComplexity,
		BottleneckSummary:  entry.BottleneckSummary,
		SocraticHint:       entry.SocraticHint,
		GuidingQuestions:   questions,
		Cached:             cached,
	}
}

func dedupeSlugs(slugs []string) []string {
	seen := make(map[string]struct{}, len(slugs))
	out := make([]string, 0, len(slugs))
	for _, raw := range slugs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func parseCompletedAt(raw string, fallback time.Time) time.Time {
	if raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			return parsed.UTC()
		}
	}
	return fallback.UTC()
}

func countPassedBenchmarks(benchmarks []gwredis.SubtaskBenchmarkPayload) int {
	passed := 0
	for _, b := range benchmarks {
		if b.Status == "AC" {
			passed++
		}
	}
	return passed
}

func (o *Orchestrator) isUsableAICacheEntry(entry *repo.AICacheEntry) bool {
	if entry == nil || o.bypassAICache {
		return false
	}
	if !o.allowMockAICache && isMockModelVersion(entry.ModelVersion) {
		return false
	}
	return true
}

func (o *Orchestrator) shouldStoreAICacheEntry(modelVersion string) bool {
	if o.bypassAICache {
		return false
	}
	if !o.allowMockAICache && isMockModelVersion(modelVersion) {
		return false
	}
	return true
}

func isMockModelVersion(version string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(version)), "mock-")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}
