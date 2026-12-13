import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import { formatDateTime, formatUSD } from '../lib/format'
import { parseReviewUSD, reviewQueryKeys } from '../lib/reconciliation'
import type { BatchReconciliationInput, BatchReconciliationResult, BatchReviewPreview, BatchReviewSelection } from '../types'
import { ErrorNotice, Loading } from './Feedback'
import { Modal } from './Modal'

type Props = { selection: BatchReviewSelection; userLabel?: string; onClose: () => void; onResolved: (message: string) => void }
type PriceDraft = { text: string; image: string; count: string }

export function BatchRequestReviewModal({ selection: initialSelection, userLabel, onClose, onResolved }: Props) {
  const [selection, setSelection] = useState(initialSelection)
  const [revision, setRevision] = useState(0)
  const [saving, setSaving] = useState(false)
  const preview = useQuery({
    queryKey: ['batch-review-preview', selection, revision],
    queryFn: () => apiFetch<BatchReviewPreview>('/api/admin/usage/review-batch', { method: 'POST', body: JSON.stringify(selection) }),
    refetchOnWindowFocus: false,
    retry: false,
  })
  function refresh(ids?: string[]) {
    setSelection(ids ? { request_ids: ids, user_id: selection.user_id } : initialSelection)
    setRevision((value) => value + 1)
  }
  return <Modal wide title={userLabel ? `核对 ${userLabel} 的请求` : '批量核对请求'} description="先核实上游结果，再确认处理方式。每批最多 100 条，逐条独立结算并保留审计记录。" onClose={() => { if (!saving) onClose() }}>
    <div className="request-review-body">
      {preview.isPending ? <Loading label="正在加载核对预览" /> : preview.isError ? <><ErrorNotice message={preview.error instanceof APIError ? preview.error.message : '无法加载核对预览'} /><button className="button secondary" onClick={() => refresh()}>重新加载</button></> :
        <BatchReviewForm key={revision} preview={preview.data} selection={selection} userMode={!initialSelection.request_ids?.length} onSaving={setSaving} onResolved={onResolved} onRefresh={refresh} onClose={onClose} />}
    </div>
  </Modal>
}

function BatchReviewForm({ preview, selection, userMode, onSaving, onResolved, onRefresh, onClose }: {
  preview: BatchReviewPreview
  selection: BatchReviewSelection
  userMode: boolean
  onSaving: (saving: boolean) => void
  onResolved: (message: string) => void
  onRefresh: (ids?: string[]) => void
  onClose: () => void
}) {
  const client = useQueryClient()
  const eligible = preview.items.filter((item) => item.request.status === 'reconcile' && !item.single_use_image_key)
  const [selected, setSelected] = useState(() => new Set(eligible.map((item) => item.request.id)))
  const [action, setAction] = useState<BatchReconciliationInput['action']>('note')
  const [note, setNote] = useState('')
  const [prices, setPrices] = useState<Record<string, PriceDraft>>({})
  const [confirmed, setConfirmed] = useState(false)
  const [error, setError] = useState('')
  const [uncertain, setUncertain] = useState(false)
  const [result, setResult] = useState<BatchReconciliationResult | null>(null)
  const items = eligible.filter((item) => selected.has(item.request.id))
  const reserved = items.reduce((sum, item) => sum + item.request.reserved_microusd, 0)
  const users = new Set(items.map((item) => item.request.user_id)).size
  const mutation = useMutation({
    mutationFn: (body: BatchReconciliationInput) => apiFetch<BatchReconciliationResult>('/api/admin/usage/resolve-batch', { method: 'POST', body: JSON.stringify(body) }),
    retry: false,
    onSuccess: (data) => {
      setResult(data)
      setConfirmed(false)
      onResolved(`批量核对：成功 ${data.succeeded} 条，未成功 ${data.failed} 条。${action === 'note' ? '已保存备注，请求仍为待核对。' : ''}`)
    },
    onError: (reason) => {
      setUncertain(true)
      setError(reason instanceof APIError ? `${reason.message}。请重新预览并检查核对记录后再提交。` : '提交结果未确认，可能已有部分请求完成。请重新预览并检查核对记录，不要直接重复提交。')
    },
    onSettled: () => {
      onSaving(false)
      for (const key of reviewQueryKeys) void client.invalidateQueries({ queryKey: [key] })
    },
  })

  function draftFor(id: string, imageCount: number): PriceDraft {
    return prices[id] ?? { text: '', image: '0', count: String(imageCount) }
  }
  function updatePrice(id: string, imageCount: number, key: keyof PriceDraft, value: string) {
    setPrices((current) => ({ ...current, [id]: { ...(current[id] ?? { text: '', image: '0', count: String(imageCount) }), [key]: value } }))
    setConfirmed(false)
  }
  function toggle(id: string) {
    setSelected((current) => { const next = new Set(current); if (next.has(id)) next.delete(id); else next.add(id); return next })
    setConfirmed(false)
  }
  const summaries = new Map<string, { name: string; before: number; delta: number; valid: boolean }>()
  for (const item of items) {
    const r = item.request
    const draft = draftFor(r.id, r.image_count)
    const text = parseReviewUSD(draft.text), image = parseReviewUSD(draft.image)
    const valid = action !== 'settle' || (text !== null && image !== null && Number.isSafeInteger(text + image))
    const delta = action === 'note' ? 0 : r.reserved_microusd - (action === 'settle' ? (text ?? 0) + (image ?? 0) : 0)
    const payer = r.organization_id || r.user_id
    const summary = summaries.get(payer) ?? { name: r.organization_id ? `公司钱包 · ${r.organization_id.slice(0, 8)}` : r.user_name || r.user_email || r.user_id, before: item.wallet_balance_microusd, delta: 0, valid: true }
    summary.delta += delta
    summary.valid = summary.valid && valid && Number.isSafeInteger(summary.delta)
    summaries.set(payer, summary)
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (mutation.isPending || uncertain || result) return
    setError('')
    if (!items.length || !note.trim()) { setError('请选择待核对请求，并填写统一核对依据。'); return }
    if (!confirmed) { setError('请确认已核实所选请求及处理结果。'); return }
    const body: BatchReconciliationInput = { user_id: selection.user_id, action, note: note.trim(), items: [] }
    for (const item of items) {
      const r = item.request
      if (action !== 'settle') { body.items.push({ request_id: r.id }); continue }
      const draft = draftFor(r.id, r.image_count)
      const text = parseReviewUSD(draft.text), image = parseReviewUSD(draft.image), count = Number(draft.count)
      if (text === null || image === null || !Number.isSafeInteger(text + image) || !/^\d+$/.test(draft.count) || !Number.isSafeInteger(count) || (image > 0 && count < 1)) {
        setError(`请求 ${r.id.slice(0, 8)} 的费用或图片数量不正确。文本、图片最终费用都需明确填写，无费用项填 0。`)
        return
      }
      body.items.push({ request_id: r.id, settlement: { text_cost_microusd: text, image_cost_microusd: image, image_count: count, usage: null } })
    }
    onSaving(true)
    mutation.mutate(body)
  }

  if (result) {
    const failedIDs = result.items.filter((item) => !item.success).map((item) => item.request_id)
    return <div className="batch-review-result">
      <div className={`notice ${result.failed ? '' : 'notice-success'}`} role="status">成功 {result.succeeded} 条，未成功 {result.failed} 条。{action === 'note' ? '备注已保存，仍保持待核对。' : '成功项已完成处理，不会再次提交。'}</div>
      <p className="request-review-help">批次编号：{result.batch_id}。每条结果及处理原因均可在核对详情和审计记录中查看。</p>
      <div className="batch-review-list">{result.items.map((item) => <article key={item.request_id} className="batch-review-item">
        <strong>{item.success ? '已处理' : '未成功'} · {item.request_id.slice(0, 8)}</strong>
        <p>{item.success ? action === 'note' ? '已保存备注' : `${(item.result?.balance_delta_microusd ?? 0) >= 0 ? '退回' : '补扣'} ${formatUSD(Math.abs(item.result?.balance_delta_microusd ?? 0), 6)}` : item.message}</p>
        <Link target="_blank" rel="noopener noreferrer" to={`/console/usage?request_id=${item.request_id}`}>查看核对记录 ↗</Link>
      </article>)}</div>
      <div className="batch-review-actions">{failedIDs.length > 0 ? <button className="button secondary" onClick={() => onRefresh(failedIDs)}>仅重新预览未成功项</button> : null}{userMode && action !== 'note' ? <button className="button secondary" onClick={() => onRefresh()}>查看该用户剩余待核对</button> : null}<button className="button primary" onClick={onClose}>完成</button></div>
    </div>
  }

  return <form className="request-review-form batch-review-form" onSubmit={submit}>
    <fieldset disabled={mutation.isPending || uncertain}>
      <div className="request-review-preview"><strong>本次已选 {items.length} 条 · {users} 位用户</strong><div>预留额度合计：{Number.isSafeInteger(reserved) ? formatUSD(reserved, 6) : '金额过大，请减少选中数量'}</div><span>{userMode ? `该用户共有 ${preview.total_count} 条普通待核对请求，当前展示最早的 ${eligible.length} 条；更多记录请分批处理。` : '只处理下面明确选中的请求；切换处理方式不会自动提交。'}</span></div>
      {preview.excluded_image_count > 0 || preview.items.some((item) => item.single_use_image_key) ? <p className="notice">一次性图片 Key 不参与普通余额退款。{preview.excluded_image_count ? `已排除 ${preview.excluded_image_count} 条。` : ''}<Link to="/console/admin/image-keys">前往图片售卖 Key 核对</Link></p> : null}
      {preview.missing_request_ids.length > 0 ? <ErrorNotice message={`${preview.missing_request_ids.length} 条请求不存在或不属于指定用户，已排除。`} /> : null}
      {eligible.length === 0 ? <p className="notice">没有可批量核对的普通 API 请求。</p> : <>
        <label>批量处理方式<select value={action} onChange={(event) => { setAction(event.target.value as BatchReconciliationInput['action']); setConfirmed(false) }}><option value="note">保留待核对，仅保存备注</option><option value="refund">确认失败，退回各笔预留额度</option><option value="settle">确认成功，逐笔填写最终费用</option></select></label>
        <p className="request-review-help">{action === 'settle' ? '最终费用单位 USD，已包含用户倍率；不统一套价、不自动重算。保留已有 Token 用量，需补录真实用量时请打开单条核对。' : action === 'refund' ? '仅在确认调用失败或不应收费时退款；缺少 usage 不等于生成失败。' : '仅写入统一备注，不释放预留额度，也不改变结算状态。'}</p>
        <label className="request-review-check"><input type="checkbox" checked={items.length === eligible.length} aria-checked={items.length > 0 && items.length < eligible.length ? 'mixed' : items.length === eligible.length} onChange={() => { setSelected(items.length === eligible.length ? new Set() : new Set(eligible.map((item) => item.request.id))); setConfirmed(false) }} />选择 / 取消本批全部可核对请求</label>
      </>}
      <div className="batch-review-list">{preview.items.map((item) => {
        const r = item.request, selectable = r.status === 'reconcile' && !item.single_use_image_key
        const draft = draftFor(r.id, r.image_count)
        return <article className="batch-review-item" key={r.id}>
          <div className="batch-review-item-heading"><label className="request-review-check"><input type="checkbox" aria-label={`选择请求 ${r.id.slice(0, 8)}`} disabled={!selectable} checked={selected.has(r.id) && selectable} onChange={() => toggle(r.id)} /><span>{r.user_name || r.user_email} · {r.model}<small>{r.id.slice(0, 8)} · {formatDateTime(r.created_at)}</small></span></label><Link target="_blank" rel="noopener noreferrer" to={`/console/usage?request_id=${r.id}`}>详情 ↗</Link></div>
          <p className="request-review-help">{r.endpoint} · 预留 {formatUSD(r.reserved_microusd, 6)} · {r.error_code || '无错误代码'}</p>
          {!selectable ? <p className="notice">{item.single_use_image_key ? '一次性图片 Key，已排除' : '已处理或不在待核对状态，已排除'}</p> : null}
          {action === 'settle' && selected.has(r.id) && selectable ? <div className="batch-review-prices"><label>文本最终费用<input aria-label={`文本费用 ${r.id.slice(0, 8)}`} inputMode="decimal" maxLength={24} value={draft.text} placeholder="请逐笔确认，0 表示免费" onChange={(event) => updatePrice(r.id, r.image_count, 'text', event.target.value)} /></label><label>图片最终费用<input aria-label={`图片费用 ${r.id.slice(0, 8)}`} inputMode="decimal" maxLength={24} value={draft.image} onChange={(event) => updatePrice(r.id, r.image_count, 'image', event.target.value)} /></label><label>实际图片数量<input aria-label={`图片数量 ${r.id.slice(0, 8)}`} inputMode="numeric" maxLength={16} value={draft.count} onChange={(event) => updatePrice(r.id, r.image_count, 'count', event.target.value)} /></label></div> : null}
        </article>
      })}</div>
      {items.length > 0 ? <>
        <div className="request-review-preview"><strong>预计余额变化（以提交时实际余额为准）</strong>{[...summaries].map(([id, value]) => <div key={id}>{value.name}：{value.valid ? <>{value.delta >= 0 ? '退回' : '补扣'} {formatUSD(Math.abs(value.delta), 6)} · 预计余额 {formatUSD(value.before + value.delta, 6)}</> : '待填写完整费用'}</div>)}<span>逐条处理；余额不足或状态已变化的请求会单独列为未成功，其余可正常完成。</span></div>
        <label>统一核对依据 / 处理原因<textarea required maxLength={1000} value={note} onChange={(event) => { setNote(event.target.value); setConfirmed(false) }} placeholder="例如：已逐条核对上游记录，确认这些请求均未成功生成。" /></label>
        <label className="request-review-check"><input type="checkbox" checked={confirmed} onChange={(event) => setConfirmed(event.target.checked)} />我已核实所选 {items.length} 条请求，确认以上处理方式{action === 'settle' ? '及每笔最终费用' : ''}；每笔将单独记录操作人和原因。</label>
        <div className="batch-review-actions"><button className="button primary" disabled={!confirmed || !note.trim()}>{mutation.isPending ? '正在逐条处理，请勿重复提交…' : `确认处理 ${items.length} 条`}</button></div>
      </> : null}
    </fieldset>
    {error ? <ErrorNotice message={error} /> : null}
    {uncertain ? <button type="button" className="button secondary" onClick={() => onRefresh(items.map((item) => item.request.id))}>重新预览并核实结果</button> : null}
  </form>
}
