import type { OracleFlag, ReviewDecisionResponse, ReviewItem } from './types.ts'
import { isStudentId as isUuid } from './form.ts'

const record = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)
const text = (value: unknown): value is string => typeof value === 'string' && value.length > 0
const flagCode = /^[A-Z][A-Z0-9_]{0,63}$/

export function isReviewItem(value: unknown): value is ReviewItem {
  return record(value) && text(value.problem_id) && isUuid(value.problem_id) && text(value.slug) && text(value.title) &&
    typeof value.difficulty === 'number' && Number.isInteger(value.difficulty) && text(value.created_by) &&
    text(value.updated_at) && Number.isFinite(Date.parse(value.updated_at)) &&
    (value.job_id == null || (text(value.job_id) && isUuid(value.job_id))) &&
    (value.result == null || record(value.result))
}

export function isReviewDecision(value: unknown, problemId: string): value is ReviewDecisionResponse {
  return record(value) && value.problem_id === problemId && (value.status === 'PUBLISHED' || value.status === 'FAILED')
}

/** Oracle flags from a job result; malformed entries are dropped, notes clipped for display. */
export function oracleFlags(result: ReviewItem['result']): OracleFlag[] {
  const raw = result?.oracle_flags
  if (!Array.isArray(raw)) return []
  return raw.filter((f): f is OracleFlag => record(f) && typeof f.code === 'string' && flagCode.test(f.code) && typeof f.note === 'string')
    .map((f) => ({ code: f.code, note: f.note.slice(0, 500) }))
}

/** Notes that triggered each revision (the failing test the fix addressed), clipped for display. */
export function revisionNotes(result: ReviewItem['result']): string[] {
  const raw = result?.revisions
  if (!Array.isArray(raw)) return []
  return raw.flatMap((rev) => record(rev) && Array.isArray(rev.failures) ? rev.failures : [])
    .filter((f): f is { note: string } => record(f) && typeof f.note === 'string' && f.note.length > 0)
    .map((f) => f.note.slice(0, 500))
}

export function revisionCount(result: ReviewItem['result']): number {
  const raw = result?.revisions
  return Array.isArray(raw) ? raw.length : 0
}

/** True when the oracle gave no verdict: the judge reported it unusable or in error, or nothing else
 * (no flag, no revision) explains the review (test-oracle failed, so verify ran without an oracle). */
export function oracleUnchecked(result: ReviewItem['result']): boolean {
  const status = result?.oracle_status
  if (status === 'unusable' || status === 'error') return true
  return status !== 'checked' && oracleFlags(result).length === 0 && revisionCount(result) === 0
}

export const flagLabels: Record<string, string> = {
  INPUT_INVALID: 'Generator sinh input sai ràng buộc',
  ORACLE_MISMATCH: 'Reference lệch brute force',
  ORACLE_REJECTS_REFERENCE: 'Checker độc lập từ chối output reference',
}
