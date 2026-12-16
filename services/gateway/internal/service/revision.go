package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	gwredis "github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/redis"
	"github.com/thep1ckaxe91/AlgoBloom/services/gateway/internal/repo"
)

// MaxRevisionAttempts is the AI Service limit for revision.attempt.
const MaxRevisionAttempts = 2

const (
	payloadKeyAttempt   = "attempt"
	payloadKeyRevisions = "revisions"
	revisionNoteMax     = 500
	revisionMaxFailures = 10

	tierGreen  = "green"
	tierYellow = "yellow"
	tierRed    = "red"
)

// Verify error codes a revision may fix: the AI-written generator or reference failed in the sandbox.
// Infrastructure codes (WORKER_*, STORAGE_*, ZIP_*) are not the model's fault and are not revised.
var revisableVerifyErrors = map[string]bool{
	"GENERATOR_FAILED":              true,
	"GENERATOR_EMPTY_OUTPUT":        true,
	"REFERENCE_COMPILE_ERROR":       true,
	"REFERENCE_RUNTIME_ERROR":       true,
	"REFERENCE_EMPTY_OUTPUT":        true,
	"REFERENCE_VERIFICATION_FAILED": true,
}

// AIRevisionFailure matches generate-problem.request.schema.json revision.failures[].
type AIRevisionFailure struct {
	Check string `json:"check"`
	Note  string `json:"note"`
}

// AIRevision matches generate-problem.request.schema.json revision (hints are not sent, see R11).
type AIRevision struct {
	Attempt         int                        `json:"attempt"`
	PreviousProblem *AIGenerateProblemResponse `json:"previous_problem"`
	Failures        []AIRevisionFailure        `json:"failures"`
}

// RevisionStore persists the revision loop. *repo.Store implements it.
type RevisionStore interface {
	BeginRevision(ctx context.Context, jobID string, fromAttempt int) (bool, error)
	GetProblemForRevision(ctx context.Context, problemID string) (*repo.RevisionSource, error)
	ReplaceProblemCode(ctx context.Context, problemID, generatorCode, referenceCPP string) error
}

type revisionConfig struct {
	store       RevisionStore
	maxAttempts int
}

// WithRevision turns on up to maxAttempts (0-2) generate-problem revisions when verify flags a problem
// or the AI-written code fails in the sandbox. 0 keeps the old behaviour.
func (o *Orchestrator) WithRevision(store RevisionStore, maxAttempts int) *Orchestrator {
	if maxAttempts < 0 {
		maxAttempts = 0
	}
	if maxAttempts > MaxRevisionAttempts {
		maxAttempts = MaxRevisionAttempts
	}
	o.revision = revisionConfig{store: store, maxAttempts: maxAttempts}
	return o
}

// verifyState is what jobs.payload records for one generation job across verify attempts.
type verifyState struct {
	attempt   int
	aiRequest *AIGenerateProblemRequest
	oracle    *gwredis.OraclePayload
	revisions []map[string]any
}

func (o *Orchestrator) verifyStateEnabled() bool {
	return o.oracle.enabled || o.revision.maxAttempts > 0 || o.review.enabled
}

// loadVerifyState reads jobs.payload; nil when no oracle, revision or review feature is on.
func (o *Orchestrator) loadVerifyState(ctx context.Context, jobID string) (*verifyState, error) {
	if !o.verifyStateEnabled() {
		return nil, nil
	}
	payload, err := o.orchStore.GetJobPayload(ctx, jobID)
	if errors.Is(err, repo.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &verifyState{}
	if v, ok := payload[payloadKeyAttempt].(float64); ok {
		st.attempt = int(v)
	}
	if raw, ok := payload[payloadKeyAIRequest]; ok {
		var req AIGenerateProblemRequest
		if remarshal(raw, &req) == nil && len(req.Tags) > 0 {
			st.aiRequest = &req
		}
	}
	if raw, ok := payload[payloadKeyOracle]; ok {
		var oracle gwredis.OraclePayload
		if remarshal(raw, &oracle) == nil && oracle.ValidatorPy != "" {
			st.oracle = &oracle
		}
	}
	if raw, ok := payload[payloadKeyRevisions].([]any); ok {
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				st.revisions = append(st.revisions, m)
			}
		}
	}
	return st, nil
}

func remarshal(in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// oracleChecked is the verify_results.oracle_status of a completed oracle check.
const oracleChecked = "checked"

// reviewTier: green = verified, no flags, never revised and, with the oracle on, checked by it;
// yellow = verified with flags, after a revision, or with the oracle on but no oracle check
// (test-oracle failed, or the judge reports "unusable" / "error"); red = verification failed.
func reviewTier(msg gwredis.VerifyResultMessage, st *verifyState, oracleOn bool) string {
	if !msg.Verified {
		return tierRed
	}
	if len(msg.OracleFlags) > 0 || (st != nil && len(st.revisions) > 0) {
		return tierYellow
	}
	if oracleOn && msg.OracleStatus != oracleChecked {
		return tierYellow
	}
	return tierGreen
}

func (o *Orchestrator) shouldRevise(msg gwredis.VerifyResultMessage, st *verifyState) bool {
	if o.revision.store == nil || st == nil || st.aiRequest == nil || st.attempt >= o.revision.maxAttempts {
		return false
	}
	if msg.Verified {
		return len(msg.OracleFlags) > 0
	}
	return msg.ErrorCode != nil && revisableVerifyErrors[*msg.ErrorCode]
}

// revisionFailures turns a verify result into revision.failures (R11 used check "oracle_agrees").
func revisionFailures(msg gwredis.VerifyResultMessage) ([]AIRevisionFailure, []string) {
	var failures []AIRevisionFailure
	var codes []string
	if msg.Verified {
		for _, f := range msg.OracleFlags {
			check := "oracle_agrees"
			if f.Code == "INPUT_INVALID" {
				check = "input_valid"
			}
			failures = append(failures, AIRevisionFailure{Check: check, Note: clipRunes(f.Note, revisionNoteMax)})
			codes = append(codes, f.Code)
		}
	} else if msg.ErrorCode != nil {
		note := ""
		if msg.ErrorMessage != nil {
			note = *msg.ErrorMessage
		}
		failures = append(failures, AIRevisionFailure{Check: strings.ToLower(*msg.ErrorCode), Note: clipRunes(note, revisionNoteMax)})
		codes = append(codes, *msg.ErrorCode)
	}
	if len(failures) > revisionMaxFailures {
		failures = failures[:revisionMaxFailures]
	}
	return failures, codes
}

// persistedFailures is revision.failures as stored in jobs.result and shown in the review queue.
// Oracle notes are small test data (input and outputs) and stay as evidence. Sandbox notes are raw
// worker diagnostics (compiler or runtime stderr, sandbox paths, source lines) and are dropped.
func persistedFailures(msg gwredis.VerifyResultMessage, failures []AIRevisionFailure) []map[string]string {
	out := make([]map[string]string, 0, len(failures))
	for _, f := range failures {
		item := map[string]string{"check": f.Check}
		if msg.Verified {
			item["note"] = f.Note
		}
		out = append(out, item)
	}
	return out
}

func clipRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "?")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

var spaceRun = regexp.MustCompile(`\s+`)

func normSpace(s string) string { return strings.TrimSpace(spaceRun.ReplaceAllString(s, " ")) }

// specChanged is the R11 spec guard (evaluation/research_r11.py:spec_changed): a revision may fix code,
// never the statement, formats, constraints, samples or tiers. Returns the changed fields.
func specChanged(before, after *AIGenerateProblemResponse) []string {
	var changed []string
	fields := []struct {
		name string
		a, b string
	}{
		{"statement_md", before.StatementMD, after.StatementMD},
		{"input_format_md", before.InputFormatMD, after.InputFormatMD},
		{"output_format_md", before.OutputFormatMD, after.OutputFormatMD},
		{"constraints_md", before.ConstraintsMD, after.ConstraintsMD},
	}
	for _, f := range fields {
		if normSpace(f.a) != normSpace(f.b) {
			changed = append(changed, f.name)
		}
	}
	sameSamples := len(before.SampleCases) == len(after.SampleCases)
	for i := 0; sameSamples && i < len(before.SampleCases); i++ {
		a, b := before.SampleCases[i], after.SampleCases[i]
		sameSamples = normSpace(a.Input) == normSpace(b.Input) && normSpace(a.Output) == normSpace(b.Output)
	}
	if !sameSamples {
		changed = append(changed, "sample_cases")
	}
	tierKey := func(ts []repo.SubtaskTier) map[int]int {
		m := map[int]int{}
		for _, t := range ts {
			m[t.Tier] = t.MaxN
		}
		return m
	}
	ta, tb := tierKey(before.SubtaskTiers), tierKey(after.SubtaskTiers)
	sameTiers := len(ta) == len(tb) && len(before.SubtaskTiers) == len(after.SubtaskTiers)
	for k, v := range ta {
		if tb[k] != v {
			sameTiers = false
		}
	}
	if !sameTiers {
		changed = append(changed, "subtask_tiers")
	}
	return changed
}

func sourceAsResponse(src *repo.RevisionSource) *AIGenerateProblemResponse {
	return &AIGenerateProblemResponse{
		Slug:                 src.Slug,
		Title:                src.Title,
		StatementMD:          src.StatementMD,
		InputFormatMD:        src.InputFormatMD,
		OutputFormatMD:       src.OutputFormatMD,
		ConstraintsMD:        src.ConstraintsMD,
		TargetComplexity:     src.TargetComplexity,
		SampleCases:          src.SampleCases,
		SubtaskTiers:         src.SubtaskTiers,
		GeneratorCode:        src.GeneratorCode,
		ReferenceSolutionCPP: src.ReferenceSolutionCPP,
	}
}

// startRevision claims the next attempt and runs it in the background. handled=false means the caller
// should apply msg as the final result (claim lost to a shutdown).
func (o *Orchestrator) startRevision(ctx context.Context, msg gwredis.VerifyResultMessage, st *verifyState) (bool, error) {
	claimed, err := o.revision.store.BeginRevision(ctx, msg.JobID, st.attempt)
	if err != nil {
		return false, err
	}
	if !claimed {
		log.Printf("[revision] job %s attempt %d already claimed; dropping duplicate verify result", msg.JobID, st.attempt)
		return true, nil
	}
	o.bgMu.Lock()
	if o.bgClosed {
		o.bgMu.Unlock()
		st.revisions = append(st.revisions, map[string]any{"attempt": st.attempt + 1, "outcome": "gateway_shutdown"})
		return false, nil
	}
	o.bgWG.Add(1)
	bgCtx := o.bgCtx
	o.bgMu.Unlock()

	go o.runRevision(bgCtx, msg, st, st.attempt+1)
	return true, nil
}

func (o *Orchestrator) runRevision(bgCtx context.Context, prev gwredis.VerifyResultMessage, st *verifyState, attempt int) {
	defer o.bgWG.Done()
	failures, codes := revisionFailures(prev)
	// The AI Service gets every note; jobs.result keeps only what a teacher may see (persistedFailures).
	record := map[string]any{"attempt": attempt, "trigger": codes, "failures": persistedFailures(prev, failures)}

	// On any failure before re-verification, the previous result stands (its problem files are untouched).
	finish := func(outcome string, extra map[string]any) {
		record["outcome"] = outcome
		for k, v := range extra {
			record[k] = v
		}
		st.revisions = append(st.revisions, record)
		o.saveRevisions(prev.JobID, st)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := o.applyVerifyResult(ctx, prev, st); err != nil {
			log.Printf("[revision] apply previous verify result for job %s failed: %v", prev.JobID, err)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[revision] panic in job %s attempt %d: %v", prev.JobID, attempt, r)
			finish("internal_error", nil)
		}
	}()

	select {
	case o.genSem <- struct{}{}:
		defer func() { <-o.genSem }()
	case <-bgCtx.Done():
		finish("gateway_shutdown", nil)
		return
	}

	loadCtx, loadCancel := context.WithTimeout(bgCtx, 5*time.Second)
	src, err := o.revision.store.GetProblemForRevision(loadCtx, prev.ProblemID)
	loadCancel()
	if err != nil || src.Status != "VERIFYING" {
		finish("no_source", nil)
		return
	}
	previous := sourceAsResponse(src)

	req := *st.aiRequest
	req.Revision = &AIRevision{Attempt: attempt, PreviousProblem: previous, Failures: failures}
	timeout := o.generateTimeout
	if timeout <= 0 {
		timeout = DefaultAIGenerateTimeout
	}
	aiCtx, aiCancel := context.WithTimeout(bgCtx, timeout)
	revised, err := o.aiClient.GenerateProblem(aiCtx, req)
	aiCancel()
	if err != nil {
		code, _ := classifyAIGenerateError(bgCtx, aiCtx, err)
		log.Printf("[revision] job %s attempt %d: generate-problem failed: %v", prev.JobID, attempt, internalErrorDetail(err))
		finish("ai_error", map[string]any{"error_code": code})
		return
	}
	if changed := specChanged(previous, revised); len(changed) > 0 {
		finish("spec_changed", map[string]any{"changed": changed})
		return
	}

	storeCtx, storeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = o.revision.store.ReplaceProblemCode(storeCtx, prev.ProblemID, revised.GeneratorCode, revised.ReferenceSolutionCPP)
	storeCancel()
	if err != nil {
		finish("store_failed", nil)
		return
	}

	record["outcome"] = "reverify"
	st.revisions = append(st.revisions, record)
	o.saveRevisions(prev.JobID, st)

	tiers := make([]gwredis.SubtaskTierPayload, 0, len(src.SubtaskTiers))
	for _, t := range src.SubtaskTiers {
		tiers = append(tiers, gwredis.SubtaskTierPayload{Tier: t.Tier, MaxN: t.MaxN, Points: t.Points, TimeLimitMS: t.TimeLimitMS})
	}
	pubCtx, pubCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer pubCancel()
	if _, err := o.broker.PublishVerifyJob(pubCtx, gwredis.VerifyJobMessage{
		JobID:                prev.JobID,
		ProblemID:            prev.ProblemID,
		Attempt:              attempt,
		Oracle:               st.oracle,
		GeneratorCode:        revised.GeneratorCode,
		ReferenceSolutionCPP: revised.ReferenceSolutionCPP,
		TimeLimitMS:          src.TimeLimitMS,
		MemoryLimitMB:        src.MemoryLimitMB,
		SubtaskTiers:         tiers,
		EnqueuedAt:           o.now().UTC().Format(time.RFC3339),
	}); err != nil {
		log.Printf("[revision] publish verify job %s attempt %d failed: %v", prev.JobID, attempt, err)
		failCtx, failCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer failCancel()
		if markErr := o.orchStore.MarkProblemAndJobFailed(failCtx, prev.JobID, prev.ProblemID, "BROKER_ENQUEUE_FAILED",
			"Failed to enqueue verification of the revised problem. Please retry."); markErr != nil {
			log.Printf("[revision] MarkProblemAndJobFailed(%s) failed: %v", prev.JobID, markErr)
		}
	}
}

func (o *Orchestrator) saveRevisions(jobID string, st *verifyState) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := o.orchStore.MergeJobPayload(ctx, jobID, map[string]any{payloadKeyRevisions: st.revisions}); err != nil {
		log.Printf("[revision] store revision history for job %s failed: %v", jobID, err)
	}
}

// applyVerifyResult writes the final verify outcome. With review on, yellow problems wait for a teacher.
func (o *Orchestrator) applyVerifyResult(ctx context.Context, msg gwredis.VerifyResultMessage, st *verifyState) error {
	completedAt := parseCompletedAt(msg.CompletedAt, o.now())
	resultMap := map[string]any{
		"verified":           msg.Verified,
		"tiers_passed":       countPassedBenchmarks(msg.SubtaskBenchmarks),
		"subtask_benchmarks": msg.SubtaskBenchmarks,
	}
	tier := reviewTier(msg, st, o.oracle.enabled)
	needsReview := o.review.enabled && tier == tierYellow
	if st != nil || msg.OracleStatus != "" {
		resultMap["review_tier"] = tier
		// A yellow problem is PUBLISHED when review is off; clients read the outcome here, not from the tier.
		resultMap["problem_status"] = problemStatusAfterVerify(msg.Verified, needsReview)
	}
	if msg.OracleStatus != "" {
		resultMap["oracle_status"] = msg.OracleStatus
	}
	if len(msg.OracleFlags) > 0 {
		resultMap["oracle_flags"] = msg.OracleFlags
	}
	if st != nil && len(st.revisions) > 0 {
		resultMap["revisions"] = st.revisions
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
		NeedsReview:  needsReview,
	})
}

// problemStatusAfterVerify mirrors repo.ApplyVerifyResult: the status verification gives the problem.
func problemStatusAfterVerify(verified, needsReview bool) string {
	switch {
	case !verified:
		return "FAILED"
	case needsReview:
		return "PENDING_REVIEW"
	default:
		return "PUBLISHED"
	}
}

// handleVerifyWithState is HandleVerifyResult when oracle, revision or review is on.
func (o *Orchestrator) handleVerifyWithState(ctx context.Context, msg gwredis.VerifyResultMessage) error {
	st, err := o.loadVerifyState(ctx, msg.JobID)
	if err != nil {
		return fmt.Errorf("load verify state: %w", err)
	}
	if st != nil && msg.Attempt != st.attempt {
		log.Printf("[revision] ignoring stale verify result job=%s attempt=%d current=%d", msg.JobID, msg.Attempt, st.attempt)
		return nil
	}
	if o.shouldRevise(msg, st) {
		handled, err := o.startRevision(ctx, msg, st)
		if err != nil || handled {
			return err
		}
	}
	return o.applyVerifyResult(ctx, msg, st)
}
