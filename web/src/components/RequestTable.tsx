import { Image as ImageIcon } from 'lucide-react'
import type { RequestRecord } from '../types'
import { formatDateTime, formatNumber, formatUSD, totalTokens } from '../lib/format'
import { EmptyState } from './Feedback'

const statusLabels: Record<RequestRecord['status'], string> = {
  reserved: '处理中', completed: '成功', failed: '失败', reconcile: '待核对',
}

const billingSourceLabels: Record<RequestRecord['billing_source'], string> = {
  legacy: '历史计费',
  pending: '尚未结算',
  no_charge: '未计费',
  token_usage: '真实 Token',
  token_and_image: 'Token + 图片',
  image_only: '仅图片',
  fixed_image: '图片固定单价',
  image_token_usage: '图片真实 Token',
  image_token_estimate: '图片 Token 估算',
  manual: '人工核对',
}

type RequestTableProps = {
  items: RequestRecord[]
  showUser?: boolean
  onReview?: (item: RequestRecord) => void
  selectedIDs?: Set<string>
  onSelectionChange?: (ids: Set<string>) => void
  onViewImages?: (item: RequestRecord) => void
  emptyTitle?: string
  emptyDescription?: string
}

function usageSummary(item: RequestRecord) {
  if (item.billing_source === 'image_token_estimate') {
    return <><strong>上游未返回</strong><small className="table-subtitle">按官方画布公式估算</small></>
  }
  if (item.billing_source === 'image_only' || (item.error_code === 'usage_missing' && totalTokens(item.input_tokens, item.output_tokens) === 0)) {
    return <><strong>未返回</strong><small className="table-subtitle">未按预估 Token 扣费</small></>
  }
  return <>{formatNumber(totalTokens(item.input_tokens, item.output_tokens))}<small className="table-subtitle">输入 {formatNumber(item.input_tokens)} · 缓存 {formatNumber(item.cached_input_tokens)} · 输出 {formatNumber(item.output_tokens)}</small></>
}

function costSummary(item: RequestRecord) {
  const details: string[] = []
  if (item.billing_source === 'token_usage' || item.billing_source === 'token_and_image' || item.text_cost_microusd > 0) {
    details.push(`文本 ${formatUSD(item.text_cost_microusd, 6)}`)
  }
  if (item.billing_source === 'image_only' || item.billing_source === 'fixed_image' || item.billing_source === 'image_token_usage' || item.billing_source === 'image_token_estimate' || item.billing_source === 'token_and_image' || item.image_cost_microusd > 0) {
    const count = item.image_count > 0 ? ` × ${formatNumber(item.image_count)}` : ''
    details.push(`图片${count} ${formatUSD(item.image_cost_microusd, 6)}`)
  }
  return <><strong>{formatUSD(item.cost_microusd, 6)}</strong>{details.length > 0 ? <small className="table-subtitle cost-breakdown">{details.join(' · ')}</small> : null}</>
}

function billingSummary(item: RequestRecord, onViewImages?: (item: RequestRecord) => void) {
  const label = billingSourceLabels[item.billing_source] ?? '未知'
  const note = item.billing_source === 'image_token_estimate'
    ? '上游缺少 usage，按 OpenAI 官方输出公式与输入估算结算'
    : item.billing_source === 'image_only'
    ? '上游未返回 usage，仅结算已完成图片'
    : item.error_code === 'usage_missing' && item.status === 'reconcile'
      ? '等待管理员核对，未直接扣预估费用'
      : item.billing_source === 'manual' ? '已按人工核实的费用结算' : ''
  const sourceClass = `billing-source billing-source-${item.billing_source}`
  return <>{item.image_count > 0 && onViewImages ? <button type="button" className={`${sourceClass} billing-source-button`} title="点击查看图片" onClick={() => onViewImages(item)}>{label}</button> : <span className={sourceClass}>{label}</span>}{note ? <small className="table-subtitle billing-note">{note}</small> : null}{item.image_count > 0 && onViewImages ? <button type="button" className="table-image-link" onClick={() => onViewImages(item)}><ImageIcon size={13} /><span>查看图片</span><small>{item.image_count} 张</small></button> : null}</>
}

export function RequestTable({ items, showUser = false, onReview, selectedIDs = new Set<string>(), onSelectionChange, onViewImages, emptyTitle = '还没有请求记录', emptyDescription = '使用注册时生成的默认 API 密钥发起请求后，用量会显示在这里。' }: RequestTableProps) {
  const selectable = items.filter((item) => item.status === 'reconcile')
  const allSelected = selectable.length > 0 && selectable.every((item) => selectedIDs.has(item.id))
  if (!items.length) {
    return <EmptyState title={emptyTitle} description={emptyDescription} />
  }
  return (
    <div className="table-scroll">
      <table>
        <thead><tr>{onSelectionChange ? <th className="review-select-cell"><input type="checkbox" aria-label="选择本页待核对请求" disabled={!selectable.length} checked={allSelected} onChange={() => onSelectionChange(allSelected ? new Set() : new Set(selectable.map((item) => item.id)))} /></th> : null}<th>时间</th>{showUser ? <th>用户 / 密钥</th> : null}<th>模型</th><th>接口</th>{showUser ? <th>实际渠道</th> : null}<th>Token 用量</th><th>耗时</th><th>费用明细</th><th>计费依据</th><th>状态</th>{onReview ? <th>核对 / 详情</th> : null}</tr></thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              {onSelectionChange ? <td className="review-select-cell"><input type="checkbox" aria-label={`勾选请求 ${item.id.slice(0, 8)}`} disabled={item.status !== 'reconcile'} checked={item.status === 'reconcile' && selectedIDs.has(item.id)} onChange={() => { const next = new Set(selectedIDs); if (next.has(item.id)) next.delete(item.id); else next.add(item.id); onSelectionChange(next) }} /></td> : null}
              <td>{formatDateTime(item.created_at)}</td>
              {showUser ? <td><strong>{item.user_name || item.user_email || item.user_id}</strong><small className="table-subtitle">{item.api_key_name || '未命名密钥'} · {item.user_email || item.api_key_id}</small></td> : null}
              <td><span className="model-name">{item.model}</span></td>
              <td><code>{item.endpoint}</code></td>
              {showUser ? <td>{item.upstream_channel_name ? <><strong>{item.upstream_channel_name}</strong><small className="table-subtitle">{item.upstream_channel_id?.slice(0, 8)}</small></> : <span className="table-subtitle">未记录</span>}</td> : null}
              <td>{usageSummary(item)}</td>
              <td>{item.latency_ms ? `${formatNumber(item.latency_ms)} ms` : '—'}</td>
              <td>{costSummary(item)}</td>
              <td>{billingSummary(item, onViewImages)}</td>
              <td><span className={`status status-${item.status}`}>{statusLabels[item.status]}</span>{item.error_code ? <small className="table-subtitle">{item.billing_source === 'manual' ? '原始错误：' : ''}{item.error_code}</small> : null}</td>
              {onReview ? <td><button type="button" className={`button compact ${item.status === 'reconcile' ? 'primary' : 'secondary'}`} onClick={() => onReview(item)}>{item.status === 'reconcile' ? '核对' : '详情'}</button></td> : null}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
