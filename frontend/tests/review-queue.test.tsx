import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'
import { JSDOM } from 'jsdom'
import ReviewQueuePanel from '../src/features/studio/ReviewQueuePanel.tsx'
import { isReviewItem, oracleFlags, oracleUnchecked, revisionCount, revisionNotes } from '../src/features/studio/review.ts'
import type { ReviewDecision, ReviewItem } from '../src/features/studio/types.ts'
import { isProblemSummary } from '../src/features/workspace/validation.ts'

const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost/' })
for (const [name, value] of Object.entries({
  window: dom.window, document: dom.window.document, navigator: dom.window.navigator,
  HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, IS_REACT_ACT_ENVIRONMENT: true,
})) Object.defineProperty(globalThis, name, { value, configurable: true, writable: true })
const { render, screen, fireEvent, waitFor, cleanup } = await import('@testing-library/react')
afterEach(cleanup)

const problemId = '33333333-3333-4333-8333-333333333301'
const item: ReviewItem = {
  problem_id: problemId, slug: 'lis', title: 'Longest chain', difficulty: 1600,
  created_by: '11111111-1111-4111-8111-111111111111', updated_at: '2026-12-15T10:00:00Z',
  job_id: '55555555-5555-4555-8555-555555555501',
  result: {
    verified: true, review_tier: 'yellow',
    revisions: [{ attempt: 1, outcome: 'reverify', failures: [{ check: 'oracle_agrees', note: 'Input: 2 5 5 | reference prints: 1' }] }],
    oracle_flags: [
      { code: 'ORACLE_MISMATCH', note: 'Input: 3 1 2 3 | reference prints: 5 | brute force prints: 6' },
      { code: 'bad code<script>', note: 'dropped' },
    ],
  },
}

test('review items and flags are validated before display', () => {
  assert.ok(isReviewItem(item))
  assert.ok(!isReviewItem({ ...item, problem_id: 'not-a-uuid' }))
  assert.ok(!isReviewItem({ ...item, result: [] }))
  assert.deepEqual(oracleFlags(item.result).map((f) => f.code), ['ORACLE_MISMATCH'])
  assert.equal(revisionCount(item.result), 1)
  assert.deepEqual(revisionNotes(item.result), ['Input: 2 5 5 | reference prints: 1'])
  assert.deepEqual(revisionNotes({ revisions: [{ failures: [{ note: 7 }] }, 'x'] }), [])
  assert.deepEqual(oracleFlags(null), [])
})

test('an unchecked oracle is named only when it explains the review', () => {
  assert.equal(oracleUnchecked({ oracle_status: 'unusable' }), true)
  assert.equal(oracleUnchecked({ oracle_status: 'error', revisions: [{ attempt: 1 }] }), true)
  assert.equal(oracleUnchecked({ review_tier: 'yellow' }), true, 'test-oracle failed: nothing else explains yellow')
  assert.equal(oracleUnchecked({ oracle_status: 'checked' }), false)
  assert.equal(oracleUnchecked(item.result), false, 'flags and revisions explain the review')
  assert.equal(oracleUnchecked({ revisions: [{ attempt: 1 }] }), false, 'oracle off, revised')
})

test('queue names an unchecked oracle', async () => {
  const unchecked: ReviewItem = { ...item, result: { verified: true, review_tier: 'yellow', oracle_status: 'unusable' } }
  const api = {
    getReviewQueue: async () => [unchecked],
    decideReview: async () => { throw new Error('unused') },
  }
  render(<ReviewQueuePanel api={api} />)
  fireEvent.click(screen.getByRole('button', { name: 'Tải danh sách' }))
  await screen.findByText(/Trọng tài không kiểm được đề/)
})

test('workspace accepts PENDING_REVIEW for teachers opening a flagged problem', () => {
  const summary = {
    id: problemId, slug: 'lis', title: 'Longest chain', difficulty: 1600, time_limit_ms: 2000, memory_limit_mb: 256,
    target_complexity: 'O(N log N)', status: 'PENDING_REVIEW', tags: [], created_at: '2026-12-15T10:00:00Z',
  }
  assert.ok(isProblemSummary(summary))
  assert.ok(!isProblemSummary({ ...summary, status: 'SOMETHING_ELSE' }))
})

test('queue loads on demand, shows flags and removes a decided problem', async () => {
  let loads = 0
  const decisions: [string, ReviewDecision][] = []
  const api = {
    getReviewQueue: async () => { loads++; return [item] },
    decideReview: async (id: string, decision: ReviewDecision) => {
      decisions.push([id, decision])
      return { problem_id: id, status: decision === 'APPROVE' ? 'PUBLISHED' as const : 'FAILED' as const }
    },
  }
  render(<ReviewQueuePanel api={api} />)
  assert.equal(loads, 0, 'no request on mount')
  fireEvent.click(screen.getByRole('button', { name: 'Tải danh sách' }))
  await screen.findByText('Longest chain')
  assert.ok(screen.getByText('Reference lệch brute force'))
  assert.ok(screen.getByText(/brute force prints: 6/))
  assert.ok(screen.getByText('Đã sửa 1 lần.'))
  assert.ok(screen.getByText('Input: 2 5 5 | reference prints: 1'))
  assert.equal(screen.queryByText('dropped'), null)

  fireEvent.click(screen.getByRole('button', { name: 'Duyệt' }))
  await waitFor(() => assert.ok(screen.getByText('Longest chain: đã công bố.')))
  assert.deepEqual(decisions, [[problemId, 'APPROVE']])
  assert.ok(screen.getByText('Không có đề nào chờ duyệt.'))
})

test('queue errors are shown without crashing', async () => {
  const api = {
    getReviewQueue: async () => { throw new Error('boom') },
    decideReview: async () => { throw new Error('unused') },
  }
  render(<ReviewQueuePanel api={api} />)
  fireEvent.click(screen.getByRole('button', { name: 'Tải danh sách' }))
  await screen.findByRole('alert')
})
