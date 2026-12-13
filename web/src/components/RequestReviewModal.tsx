import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import { formatDateTime, formatUSD } from '../lib/format'
import { parseReviewUSD as parseUSD, reviewQueryKeys } from '../lib/reconciliation'
import type { ReconciliationInput, ReconciliationResult, RequestReviewDetail } from '../types'
import { ErrorNotice, Loading } from './Feedback'
import { Modal } from './Modal'
import { CallDiagnostics } from './CallDiagnostics'

const actions = { note: '保留待核对', refund: '确认失败并退款', settle: '确认成功并结算' } as const
const statuses = { reconcile: '待核对', reserved: '处理中', completed: '成功', failed: '失败' }

export function RequestReviewModal({ requestID, onClose, onResolved }: {
  requestID: string
  onClose: () => void
  onResolved: (message: string) => void
}) {
  const detail = useQuery({
    queryKey: ['request-review', requestID],
    queryFn: () => apiFetch<RequestReviewDetail>(`/api/admin/usage/${requestID}`),
    staleTime: 0,
  })
  const [saving, setSaving] = useState(false)
  return <Modal title="请求核对" description="核实上游结果后处理额度，原始调用日志会保留。" onClose={() => { if (!saving) onClose() }}>
    <div className="request-review-body">
      {detail.isPending ? <Loading label="正在加载核对详情" /> : detail.isError ? <ErrorNotice message={detail.error instanceof APIError ? detail.error.message : '无法加载核对详情'} /> :
        <RequestReviewContent detail={detail.data} onSaving={setSaving} onResolved={onResolved} />}
    </div>
  </Modal>
}

function RequestReviewContent({ detail, onSaving, onResolved }: {
  detail: RequestReviewDetail
  onSaving: (saving: boolean) => void
  onResolved: (message: string) => void
}) {
  const client = useQueryClient()
  const r = detail.request
  const [action, setAction] = useState<ReconciliationInput['action']>('note')
  const [note, setNote] = useState('')
  const [textUSD, setTextUSD] = useState('')
  const [imageUSD, setImageUSD] = useState('0')
  const [imageCount, setImageCount] = useState(String(r.image_count))
  const [hasUsage, setHasUsage] = useState(r.input_tokens + r.output_tokens > 0)
  const [inputTokens, setInputTokens] = useState(String(r.input_tokens))
  const [cachedTokens, setCachedTokens] = useState(String(r.cached_input_tokens))
  const [outputTokens, setOutputTokens] = useState(String(r.output_tokens))
  const [confirmed, setConfirmed] = useState(false)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState('')
  const textCost = parseUSD(textUSD)
  const imageCost = parseUSD(imageUSD)
  const cost = action === 'settle' ? textCost !== null && imageCost !== null && Number.isSafeInteger(textCost + imageCost) ? textCost + imageCost : null : 0
  const delta = action === 'note' ? 0 : cost === null ? null : r.reserved_microusd - cost
  const insufficient = delta !== null && detail.wallet_balance_microusd + delta < 0
  const mutation = useMutation({
    mutationFn: (body: ReconciliationInput) => apiFetch<ReconciliationResult>(`/api/admin/usage/${r.id}/resolve`, { method: 'POST', body: JSON.stringify(body) }),
    onSuccess: (result, body) => {
      const message = body.action === 'note' ? '核对备注已保存，请求仍为待核对。' :
        `${body.action === 'refund' ? '已确认失败' : '已完成结算'}，${result.balance_delta_microusd >= 0 ? '退回' : '补扣'} ${formatUSD(Math.abs(result.balance_delta_microusd), 6)}。`
      setFeedback(message)
      setNote('')
      setConfirmed(false)
      for (const key of reviewQueryKeys) void client.invalidateQueries({ queryKey: [key] })
      onResolved(message)
    },
    onError: (reason) => {
      setError(reason instanceof APIError ? reason.message : '提交结果未确认，请刷新核对详情后检查，避免重复操作。')
      // A conflict or interrupted response may mean another administrator already resolved it.
      void client.invalidateQueries({ queryKey: ['request-review', r.id] })
      void client.invalidateQueries({ queryKey: ['admin-usage'] })
    },
    onSettled: () => onSaving(false),
  })

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    setFeedback('')
    if (!note.trim()) { setError('请填写核对依据或处理原因'); return }
    const body: ReconciliationInput = { action, note: note.trim() }
    if (action !== 'note' && !confirmed) { setError('请先核实并勾选确认'); return }
    if (action === 'settle') {
      if (cost === null || textCost === null || imageCost === null) { setError('费用请填写非负金额，最多 6 位小数；无费用项填 0'); return }
      const count = Number(imageCount)
      if (!imageCount.trim() || !Number.isSafeInteger(count) || count < 0 || (imageCost > 0 && count === 0)) { setError('请填写实际图片数量；有图片费用时数量必须大于 0'); return }
      const usage = hasUsage ? { input_tokens: Number(inputTokens), cached_input_tokens: Number(cachedTokens), output_tokens: Number(outputTokens) } : null
      if (usage && (![inputTokens, cachedTokens, outputTokens].every((value) => value.trim()) || !Object.values(usage).every((value) => Number.isSafeInteger(value) && value >= 0) || usage.cached_input_tokens > usage.input_tokens || !Number.isSafeInteger(usage.input_tokens + usage.output_tokens))) {
        setError('Token 必须为非负整数，缓存输入不能超过总输入'); return
      }
      body.settlement = { usage, text_cost_microusd: textCost, image_cost_microusd: imageCost, image_count: count }
    }
    if (insufficient) { setError('用户余额不足以补扣差额，请先调整额度'); return }
    onSaving(true)
    mutation.mutate(body)
  }

  return <>
    <dl className="request-review-summary">
      <div><dt>用户 / 密钥</dt><dd>{r.user_name || r.user_email}<small>{r.api_key_name} · {r.user_email}</small></dd></div>
      <div><dt>请求 ID</dt><dd><code>{r.id}</code></dd></div>
      <div><dt>模型 / 接口</dt><dd>{r.model}<small>{r.endpoint}</small></dd></div>
      <div><dt>时间 / 渠道</dt><dd>{formatDateTime(r.created_at)}<small>{detail.channel_name || '未记录渠道'}</small></dd></div>
      <div><dt>结算状态</dt><dd><span className={`status status-${r.status}`}>{statuses[r.status]}</span><small>原始错误：{r.error_code || '无'}</small></dd></div>
      <div><dt>原预留额度</dt><dd>{formatUSD(r.reserved_microusd, 6)}<small>{r.organization_id?'公司钱包可用余额':'可用余额'} {formatUSD(detail.wallet_balance_microusd, 6)}</small></dd></div>
      {r.upstream_request_id ? <div><dt>上游请求 ID</dt><dd><code>{r.upstream_request_id}</code></dd></div> : null}
    </dl>
    <CallDiagnostics data={detail.call_log?.diagnostics} />
    <details className="request-review-evidence">
      <summary>查看关联调用日志</summary>
      {detail.call_log ? <>
        <p>HTTP {detail.call_log.http_status} · {detail.call_log.error_code || '无错误码'}。日志记录原始调用结果。</p>
        <h4>请求正文{detail.call_log.request_truncated ? '（已截断）' : ''}</h4><pre>{detail.call_log.request_body || '没有保存正文'}</pre>
        <h4>响应正文{detail.call_log.response_truncated ? '（已截断）' : ''}</h4><pre>{detail.call_log.response_body || '没有保存正文'}</pre>
      </> : <p>未找到关联调用日志，请结合上游记录、时间和请求 ID 核实。</p>}
    </details>
    {feedback ? <div className="notice notice-success" role="status">{feedback}</div> : null}
    {error ? <ErrorNotice message={error} /> : null}
    {detail.single_use_image_key ? <div className="notice notice-neutral">此请求使用一次性图片 Key，请到 <Link to="/console/admin/image-keys">图片售卖 Key</Link> 选择「恢复重试」或「确认已用」。</div> : r.status === 'reconcile' ?
      <form className="request-review-form" onSubmit={submit}>
        <fieldset disabled={mutation.isPending}>
          <label>处理方式<select value={action} onChange={(e) => { setAction(e.target.value as ReconciliationInput['action']); setConfirmed(false); setError('') }}>{Object.entries(actions).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
          {action === 'settle' ? <>
            <p className="request-review-help">填写核实后的最终扣费金额（USD，含用户倍率），系统不会再次乘倍率，也不会用当前价格重算历史请求。</p>
            <div className="form-grid">
              <label>文本费用（USD）<input inputMode="decimal" value={textUSD} onChange={(e) => { setTextUSD(e.target.value); setConfirmed(false) }} placeholder="无文本费用填 0" required /></label>
              <label>图片费用（USD）<input inputMode="decimal" value={imageUSD} onChange={(e) => { setImageUSD(e.target.value); setConfirmed(false) }} required /></label>
            </div>
            <label>实际图片数量<input type="number" min="0" step="1" value={imageCount} onChange={(e) => { setImageCount(e.target.value); setConfirmed(false) }} required /></label>
            <label className="request-review-check"><input type="checkbox" checked={hasUsage} onChange={(e) => { setHasUsage(e.target.checked); setConfirmed(false) }} /><span>有可核实的 Token 用量</span></label>
            {hasUsage ? <>
              <div className="form-grid"><label>输入 Token（包含缓存）<input type="number" min="0" step="1" value={inputTokens} onChange={(e) => { setInputTokens(e.target.value); setConfirmed(false) }} required /></label><label>其中缓存输入 Token<input type="number" min="0" step="1" value={cachedTokens} onChange={(e) => { setCachedTokens(e.target.value); setConfirmed(false) }} required /></label></div>
              <label>输出 Token<input type="number" min="0" step="1" value={outputTokens} onChange={(e) => { setOutputTokens(e.target.value); setConfirmed(false) }} required /></label>
            </> : <p className="request-review-help">未提供用量时保留原记录，不会根据费用反推 Token；累计 Token 可能因此不完整。</p>}
          </> : null}
          <div className="request-review-preview" aria-live="polite">
            {action === 'note' ? '仅保存备注，额度保持不变。' : delta === null ? '填写费用后显示结算差额。' : <>
              <strong>{delta >= 0 ? '退回可用余额' : '需补扣余额'}：{formatUSD(Math.abs(delta), 6)}</strong>
              <span>本次最终费用 {formatUSD(cost ?? 0, 6)} · 处理后可用余额 {formatUSD(detail.wallet_balance_microusd + delta, 6)}</span>
            </>}
          </div>
          {insufficient ? <ErrorNotice message="余额不足以补扣差额，请先调整用户额度，再重新打开核对窗口。" /> : null}
          <label>核对依据 / 处理原因<textarea rows={3} maxLength={1000} value={note} onChange={(e) => { setNote(e.target.value); setConfirmed(false) }} placeholder="例如：已核对上游请求记录，确认未成功完成；或填写实际用量和费用的来源。" required /></label>
          {action !== 'note' ? <label className="request-review-check"><input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} required /><span>{action === 'refund' ? '已确认按失败处理，并退回这笔请求的全部预留额度。' : '已核实用量和最终费用，确认按上述差额结算。'}</span></label> : null}
          <button className="button primary" disabled={mutation.isPending || insufficient || (action !== 'note' && !confirmed)}>{mutation.isPending ? '正在提交…' : action === 'note' ? '保存核对备注' : actions[action]}</button>
        </fieldset>
      </form> : <p className="request-review-help">该请求已不在待核对状态，不能再次结算或退款。</p>}
    <section className="request-review-history">
      <h3>核对记录</h3>
      {detail.history.length ? detail.history.map((entry) => <article key={entry.id}>
        <strong>{actions[entry.action.replace('request.reconcile.', '') as keyof typeof actions] ?? entry.action}</strong>
        <small>{entry.actor_name || entry.actor_email} · {formatDateTime(entry.created_at)}</small>
        <p>{String(entry.metadata.note || '无备注')}</p>
        {entry.action !== 'request.reconcile.note' ? <small>最终费用 {formatUSD(Number(entry.metadata.cost_microusd ?? 0), 6)} · 余额变化 {formatUSD(Number(entry.metadata.balance_delta_microusd ?? 0), 6)}</small> : null}
      </article>) : <p className="request-review-help">暂无人工核对记录。</p>}
      {detail.history.length >= 50 ? <p>这里只展示最近 50 条，完整记录可在「审计记录」查看。</p> : null}
    </section>
  </>
}
