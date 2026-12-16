import { useState } from 'react'
import type { createStudioApi } from './api.ts'
import { studioErrorMessage } from './api.ts'
import { flagLabels, oracleFlags, oracleUnchecked, revisionCount, revisionNotes } from './review.ts'
import type { LoadState, ReviewDecision, ReviewItem } from './types.ts'

type StudioApi = Pick<ReturnType<typeof createStudioApi>, 'getReviewQueue' | 'decideReview'>

/** Problems the oracle flagged or could not check, or a revision fixed (PENDING_REVIEW). Loads on demand, never on mount. */
export default function ReviewQueuePanel({ api }: { api: StudioApi }) {
  const [queue, setQueue] = useState<LoadState<ReviewItem[]>>({ status: 'idle' })
  const [busy, setBusy] = useState<string>()
  const [notice, setNotice] = useState<string>()

  function load() {
    setQueue({ status: 'loading' })
    setNotice(undefined)
    void api.getReviewQueue().then(
      (items) => setQueue({ status: 'success', data: items }),
      (error: unknown) => setQueue({ status: 'error', message: studioErrorMessage(error) }),
    )
  }
  function decide(item: ReviewItem, decision: ReviewDecision) {
    if (busy) return
    setBusy(item.problem_id)
    void api.decideReview(item.problem_id, decision).then(
      (res) => {
        setNotice(`${item.title}: ${res.status === 'PUBLISHED' ? 'đã công bố' : 'đã loại'}.`)
        setQueue((current) => current.status === 'success'
          ? { status: 'success', data: current.data.filter((i) => i.problem_id !== item.problem_id) } : current)
      },
      (error: unknown) => setNotice(studioErrorMessage(error)),
    ).finally(() => setBusy(undefined))
  }

  return <section className="studio-panel" aria-labelledby="review-title">
    <h2 id="review-title">Đề chờ duyệt</h2>
    <p className="field-help">Đề có cờ của trọng tài, trọng tài không kiểm được, hoặc đã được AI sửa lại.</p>
    <button type="button" className="secondary-button" onClick={load} disabled={queue.status === 'loading'}>
      {queue.status === 'idle' ? 'Tải danh sách' : 'Tải lại'}
    </button>
    {queue.status === 'loading' && <p role="status">Đang tải…</p>}
    {queue.status === 'error' && <p role="alert" className="form-error">{queue.message}</p>}
    {notice && <p role="status" className="session-status">{notice}</p>}
    {queue.status === 'success' && (queue.data.length === 0 ? <p>Không có đề nào chờ duyệt.</p> :
      <ul className="review-queue">
        {queue.data.map((item) => {
          const flags = oracleFlags(item.result)
          const revisions = revisionCount(item.result)
          const reasons = revisionNotes(item.result)
          return <li key={item.problem_id}>
            <p><strong>{item.title}</strong> · {item.difficulty}</p>
            <p className="muted">ID đề: {item.problem_id}</p>
            {revisions > 0 && <p>Đã sửa {revisions} lần.</p>}
            {oracleUnchecked(item.result) && <p>Trọng tài không kiểm được đề: chỉ có kiểm tra trong sandbox.</p>}
            {reasons.map((note, index) => <div key={`r${index}`}>
              <p>Lý do sửa</p>
              <pre className="review-note">{note}</pre>
            </div>)}
            {flags.map((flag, index) => <div key={index}>
              <p>{flagLabels[flag.code] ?? flag.code}</p>
              <pre className="review-note">{flag.note}</pre>
            </div>)}
            <div className="review-actions">
              <button type="button" className="primary-button" disabled={Boolean(busy)} onClick={() => decide(item, 'APPROVE')}>Duyệt</button>
              <button type="button" className="secondary-button" disabled={Boolean(busy)} onClick={() => decide(item, 'REJECT')}>Loại</button>
            </div>
          </li>
        })}
      </ul>)}
  </section>
}
