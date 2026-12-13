import { useQuery } from '@tanstack/react-query'
import { Filter, LoaderCircle, RotateCcw, Search } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { HistoryPagination } from '../components/HistoryPagination'
import { useCursorPagination } from '../lib/cursorPagination'
import { formatDateTime, formatUSD } from '../lib/format'
import type { AuditLog, CursorPagination, User } from '../types'

const actionLabels: Record<string, string> = { 'wallet.adjust': '调整用户额度', 'user.note_update': '更新用户备注', 'user.password_reset': '重置用户密码', 'user.disable': '禁用用户', 'user.enable': '启用用户', 'invitation.create': '创建邀请码', 'api_key.create': '创建 API 密钥', 'api_key.reveal': '查看完整 API 密钥', 'api_key.revoke': '吊销 API 密钥', 'openai_channel.create': '新增 OpenAI 渠道', 'openai_channel.update': '更新 OpenAI 渠道', 'openai_channel.check': '检测 OpenAI 渠道', 'openai_channel.delete': '删除 OpenAI 渠道', 'model_price.create': '新增模型价格', 'model_price.revise': '修改模型价格', 'user_price_override.create': '设置用户专属倍率', 'user_price_override.delete': '停用用户专属倍率', 'image_key.create': '创建图片售卖 Key', 'image_key.revoke': '吊销图片售卖 Key', 'image_key.resolve': '核对图片售卖 Key', 'public_stats.adjustment_update': '更新首页展示增量' }

Object.assign(actionLabels, { 'market.receiver': '变更微信收款设置', 'market.payment.confirm': '确认商城收款', 'market.payment.return': '退回付款说明', 'product.delete': '删除下架商品', 'product.create': '新增商品', 'product.update': '修改商品', 'brief.retry': '继续制作订单', 'brief.update': '更新需求状态', 'brief.delete': '删除制作需求', 'request.reconcile.refund': '请求核对退款', 'request.reconcile.settle': '请求核对结算', 'request.reconcile.note': '请求核对备注' })

const targetTypeLabels: Record<string, string> = { product: '商品', brief: '制作需求', user: '用户', invitation: '邀请码', api_key: 'API 密钥', openai_channel: 'OpenAI 渠道', model_price: '模型价格', user_price_override: '用户专属倍率', public_stats: '首页展示统计', request: 'API 请求' }

type AuditFilters = { userID: string; action: string; targetType: string; from: string; to: string }
const emptyAuditFilters: AuditFilters = { userID: '', action: '', targetType: '', from: '', to: '' }

function appendDateTime(query: URLSearchParams, name: string, value: string) {
  if (!value) return
  const parsed = new Date(value)
  if (!Number.isNaN(parsed.getTime())) query.set(name, parsed.toISOString())
}

function auditURL(filters: AuditFilters, cursor: string, limit: number) {
  const query = new URLSearchParams({ limit: String(limit) })
  if (cursor) query.set('cursor', cursor)
  if (filters.userID) query.set('user_id', filters.userID)
  if (filters.action) query.set('action', filters.action)
  if (filters.targetType) query.set('target_type', filters.targetType)
  appendDateTime(query, 'from', filters.from)
  appendDateTime(query, 'to', filters.to)
  return `/api/admin/audit?${query.toString()}`
}

function auditSummary(log: AuditLog) {
  if (log.action.startsWith('request.reconcile.')) return <><strong className="audit-reason">{String(log.metadata.note || '未填写核对原因')}</strong><small className="table-subtitle">余额变化 {formatUSD(Number(log.metadata.balance_delta_microusd ?? 0), 6)}</small></>
  if (log.action === 'wallet.adjust') {
    const amount = Number(log.metadata.amount_microusd ?? 0)
    return <><strong className="audit-reason">{String(log.metadata.note || '未填写调整原因')}</strong><small className="table-subtitle">调整金额 {amount > 0 ? '+' : ''}{formatUSD(amount, 6)}</small></>
  }
  if (log.action === 'user.note_update') return <strong className="audit-reason">{String(log.metadata.note || '已清空备注')}</strong>
  return null
}

export function AdminAuditPage() {
  const [draftFilters, setDraftFilters] = useState<AuditFilters>(emptyAuditFilters)
  const [filters, setFilters] = useState<AuditFilters>(emptyAuditFilters)
  const [queryVersion, setQueryVersion] = useState(0)
  const pagination = useCursorPagination(20)
  const users = useQuery({ queryKey: ['admin-users'], queryFn: () => apiFetch<{ items: User[] }>('/api/admin/users') })
  const logs = useQuery({
    queryKey: ['audit', filters, pagination.cursor, pagination.pageSize, queryVersion],
    queryFn: () => apiFetch<{ items: AuditLog[]; pagination: CursorPagination }>(auditURL(filters, pagination.cursor, pagination.pageSize)),
  })

  function updateFilter(name: keyof AuditFilters, value: string) {
    setDraftFilters((current) => ({ ...current, [name]: value }))
  }

  function applyFilters(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setFilters({ ...draftFilters })
    pagination.reset()
    setQueryVersion((version) => version + 1)
  }

  function clearFilters() {
    setDraftFilters(emptyAuditFilters)
    setFilters(emptyAuditFilters)
    pagination.reset()
    setQueryVersion((version) => version + 1)
  }

  return (
    <div className="page">
      <header className="page-heading"><span className="eyebrow">全局操作追踪</span><h1>审计记录</h1><p>查看所有管理员和用户的敏感操作，并按操作者、时间、操作与目标类型筛选。</p></header>

      <section className="panel history-filter-panel">
        <div className="panel-heading"><div><h2><Filter size={15} /> 筛选条件</h2><p>审计记录只读，不允许在后台修改或删除。</p></div></div>
        <form className="history-filter-form" onSubmit={applyFilters}>
          <div className="history-filter-grid audit-filter-grid">
            <label>操作者<select value={draftFilters.userID} onChange={(event) => updateFilter('userID', event.target.value)}><option value="">全部用户</option>{users.data?.items.map((user) => <option key={user.id} value={user.id}>{user.name} · {user.email}</option>)}</select></label>
            <label>操作类型<select value={draftFilters.action} onChange={(event) => updateFilter('action', event.target.value)}><option value="">全部操作</option>{Object.entries(actionLabels).map(([action, label]) => <option key={action} value={action}>{label}</option>)}</select></label>
            <label>目标类型<select value={draftFilters.targetType} onChange={(event) => updateFilter('targetType', event.target.value)}><option value="">全部目标</option>{Object.entries(targetTypeLabels).map(([type, label]) => <option key={type} value={type}>{label}</option>)}</select></label>
            <label>开始时间<input type="datetime-local" step={1} value={draftFilters.from} onChange={(event) => updateFilter('from', event.target.value)} /></label>
            <label>结束时间<input type="datetime-local" step={1} value={draftFilters.to} onChange={(event) => updateFilter('to', event.target.value)} /></label>
          </div>
          <div className="history-filter-actions"><button className="button secondary" type="button" onClick={clearFilters}><RotateCcw size={15} /> 清空</button><button className="button primary" type="submit" disabled={logs.isFetching}>{logs.isFetching ? <><LoaderCircle className="spin" size={15} /> 查询中…</> : <><Search size={15} /> 查询</>}</button></div>
        </form>
      </section>

      <section className="panel">
        <div className="panel-heading"><div><h2>全部审计记录</h2><p>按操作时间倒序排列，完整保留操作者、操作对象和元数据。</p></div></div>
        {logs.isPending ? <Loading label="正在加载审计记录" /> : logs.isError ? <div className="panel-notice"><ErrorNotice message="无法加载审计记录，请检查筛选条件" /></div> : !logs.data.items.length ? <EmptyState title="没有符合条件的审计记录" description="请调整操作者、时间或操作类型筛选后重试。" /> : <div className="table-scroll"><table><thead><tr><th>时间</th><th>操作者</th><th>操作</th><th>目标类型</th><th>目标 ID</th><th>备注 / 调整原因</th><th>详情</th></tr></thead><tbody>{logs.data.items.map((log) => <tr key={log.id}><td>{formatDateTime(log.created_at)}</td><td><strong>{log.actor_name || log.actor_email}</strong><small className="table-subtitle">{log.actor_email}</small></td><td><strong>{actionLabels[log.action] ?? log.action}</strong><small className="table-subtitle">{log.action}</small></td><td><code>{targetTypeLabels[log.target_type] ?? log.target_type}</code></td><td><span className="muted-id">{log.target_id || '—'}</span></td><td className="audit-summary-cell">{auditSummary(log) ?? '—'}</td><td><details><summary>查看</summary><pre className="metadata">{JSON.stringify(log.metadata, null, 2)}</pre></details></td></tr>)}</tbody></table></div>}
        {logs.data && <HistoryPagination page={pagination.page} pageSize={pagination.pageSize} hasMore={logs.data.pagination.has_more} canGoPrevious={pagination.canGoPrevious} disabled={logs.isFetching} onPrevious={pagination.previous} onNext={() => pagination.next(logs.data.pagination.next_cursor)} onPageSizeChange={pagination.setPageSize} />}
      </section>
    </div>
  )
}
