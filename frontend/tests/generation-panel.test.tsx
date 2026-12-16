import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'
import { JSDOM } from 'jsdom'
import GenerationPanel from '../src/features/studio/GenerationPanel.tsx'
import type { GenerationState } from '../src/features/studio/generation.ts'

const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost/' })
for (const [name, value] of Object.entries({
  window: dom.window, document: dom.window.document, navigator: dom.window.navigator,
  HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, IS_REACT_ACT_ENVIRONMENT: true,
})) Object.defineProperty(globalThis, name, { value, configurable: true, writable: true })
const { render, screen, cleanup } = await import('@testing-library/react')
afterEach(cleanup)

function completed(result: Record<string, unknown>): GenerationState {
  const jobId = '55555555-5555-4555-8555-555555555501'
  return {
    phase: 'completed',
    accepted: { job_id: jobId, type: 'PROBLEM_GENERATE', status: 'PENDING', poll_url: `/api/v1/jobs/${jobId}` },
    job: {
      id: jobId, type: 'PROBLEM_GENERATE', status: 'COMPLETED', created_at: '2026-12-16T00:00:00Z',
      updated_at: '2026-12-16T00:05:00Z', resource_type: 'PROBLEM', resource_id: '33333333-3333-4333-8333-333333333301', result,
    },
  }
}

const noop = () => {}

test('yellow problem waiting for review points to the queue', () => {
  render(<GenerationPanel state={completed({ verified: true, review_tier: 'yellow', problem_status: 'PENDING_REVIEW' })} onStop={noop} onResume={noop} />)
  assert.ok(screen.queryByText(/đề chờ duyệt ở mục/))
  assert.equal(screen.queryByText(/Đề đã xuất bản/), null)
})

test('yellow problem published with review off does not point to the queue', () => {
  render(<GenerationPanel state={completed({ verified: true, review_tier: 'yellow', problem_status: 'PUBLISHED' })} onStop={noop} onResume={noop} />)
  assert.ok(screen.queryByText(/Đề đã xuất bản/))
  assert.equal(screen.queryByText(/đề chờ duyệt ở mục/), null)
})

test('green problem shows neither note', () => {
  render(<GenerationPanel state={completed({ verified: true, review_tier: 'green', problem_status: 'PUBLISHED' })} onStop={noop} onResume={noop} />)
  assert.equal(screen.queryByText(/Trọng tài gắn cờ/), null)
})
