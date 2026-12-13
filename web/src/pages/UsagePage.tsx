import { useQuery } from '@tanstack/react-query'
import { Filter, LoaderCircle, RotateCcw, Search } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { apiFetch } from '../api/client'
import { ErrorNotice, Loading } from '../components/Feedback'
import { HistoryPagination } from '../components/HistoryPagination'
import { RequestTable } from '../components/RequestTable'
import { RequestReviewModal } from '../components/RequestReviewModal'
import { BatchRequestReviewModal } from '../components/BatchRequestReviewModal'
import { RequestImagesModal } from '../components/RequestImagesModal'
import { useCursorPagination } from '../lib/cursorPagination'
import type { BatchReviewSelection, CursorPagination, RequestRecord, User } from '../types'

type UsageFilters = {
  userID: string
  status: string
  model: string
  endpoint: string
  from: string
  to: string
}

const emptyUsageFilters: UsageFilters = { userID: '', status: '', model: '', endpoint: '', from: '', to: '' }

const endpointOptions = [
  '/v1/responses', '/v1/responses/compact', '/v1/chat/completions', '/v1/messages',
  '/v1/images/generations', '/v1/images/edits', '/v1/images/variations',
]

function appendDateTime(query: URLSearchParams, name: string, value: string) {
  if (!value) return
  const parsed = new Date(value)
  if (!Number.isNaN(parsed.getTime())) query.set(name, parsed.toISOString())
}

function adminUsageURL(filters: UsageFilters, cursor: string, limit: number) {
  const query = new URLSearchParams({ limit: String(limit) })
  if (cursor) query.set('cursor', cursor)
  if (filters.userID) query.set('user_id', filters.userID)
  if (filters.status) query.set('status', filters.status)
  if (filters.model.trim()) query.set('model', filters.model.trim())
  if (filters.endpoint) query.set('endpoint', filters.endpoint)
  appendDateTime(query, 'from', filters.from)
  appendDateTime(query, 'to', filters.to)
  return `/api/admin/usage?${query.toString()}`
}

export function UsagePage({ isAdmin = false }: { isAdmin?: boolean }) {
  const [params] = useSearchParams()
  return isAdmin ? <AdminUsagePage key={params.toString()} initialUserID={params.get('user_id') || ''} initialRequestID={params.get('request_id') || ''} /> : <UserUsagePage />
}

function UserUsagePage() {
  const [imageRequest, setImageRequest] = useState<RequestRecord | null>(null)
  const pagination = useCursorPagination(20)
  const query = new URLSearchParams({ limit: String(pagination.pageSize) })
  if (pagination.cursor) query.set('cursor', pagination.cursor)
  const usage = useQuery({
    queryKey: ['usage', pagination.cursor, pagination.pageSize],
    queryFn: () => apiFetch<{ items: RequestRecord[]; pagination: CursorPagination }>(`/api/usage?${query.toString()}`),
  })
  return (
    <div className="page">
      <header className="page-heading"><span className="eyebrow">调用记录</span><h1>用量明细</h1><p>每次调用的 Token、延迟、费用与结算状态。</p></header>
      <section className="panel">
        {usage.isPending ? <Loading /> : usage.isError ? <div className="panel-notice"><ErrorNotice message="无法加载用量记录" /></div> : <RequestTable items={usage.data.items} onViewImages={setImageRequest} />}
        {usage.data && <HistoryPagination page={pagination.page} pageSize={pagination.pageSize} hasMore={usage.data.pagination.has_more} canGoPrevious={pagination.canGoPrevious} totalCount={usage.data.pagination.total_count} totalPages={usage.data.pagination.total_pages} disabled={usage.isFetching} onPrevious={pagination.previous} onNext={() => pagination.next(usage.data.pagination.next_cursor)} onPageSizeChange={pagination.setPageSize} />}
      </section>
      {imageRequest ? <RequestImagesModal requestID={imageRequest.id} expectedCount={imageRequest.image_count} onClose={() => setImageRequest(null)} /> : null}
    </div>
  )
}

function AdminUsagePage({ initialUserID, initialRequestID }: { initialUserID: string; initialRequestID: string }) {
  const [imageRequest, setImageRequest] = useState<RequestRecord | null>(null)
  const initialFilters = { ...emptyUsageFilters, userID: initialUserID, status: initialUserID ? 'reconcile' : '' }
  const [reviewRequestID, setReviewRequestID] = useState(initialRequestID)
  const [reviewFeedback, setReviewFeedback] = useState('')
  const [draftFilters, setDraftFilters] = useState<UsageFilters>(initialFilters)
  const [filters, setFilters] = useState<UsageFilters>(initialFilters)
  const [selectedIDs, setSelectedIDs] = useState<Set<string>>(new Set())
  const [batchSelection, setBatchSelection] = useState<BatchReviewSelection | null>(null)
  const [queryVersion, setQueryVersion] = useState(0)
  const pagination = useCursorPagination(20)
  const users = useQuery({ queryKey: ['admin-users'], queryFn: () => apiFetch<{ items: User[] }>('/api/admin/users') })
  const usage = useQuery({
    queryKey: ['admin-usage', filters, pagination.cursor, pagination.pageSize, queryVersion],
    queryFn: () => apiFetch<{ items: RequestRecord[]; pagination: CursorPagination }>(adminUsageURL(filters, pagination.cursor, pagination.pageSize)),
  })
  const selectedCurrentIDs = new Set(usage.data?.items.filter((item) => item.status === 'reconcile' && selectedIDs.has(item.id)).map((item) => item.id) ?? [])
  const selectedUser = users.data?.items.find((user) => user.id === filters.userID)

  function updateFilter(name: keyof UsageFilters, value: string) {
    setDraftFilters((current) => ({ ...current, [name]: value }))
  }

  function applyFilters(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setFilters({ ...draftFilters })
    setSelectedIDs(new Set())
    pagination.reset()
    setQueryVersion((version) => version + 1)
  }

  function clearFilters() {
    setDraftFilters(emptyUsageFilters)
    setFilters(emptyUsageFilters)
    setSelectedIDs(new Set())
    pagination.reset()
    setQueryVersion((version) => version + 1)
  }

  return (
    <div className="page">
      <header className="page-heading"><span className="eyebrow">全局调用记录</span><h1>用量明细</h1><p>查看所有用户的 Token、延迟、费用和结算状态，并按用户、时间与请求条件筛选。</p></header>

      <section className="panel history-filter-panel">
        <div className="panel-heading"><div><h2><Filter size={15} /> 筛选条件</h2><p>筛选只影响管理员视图，不会修改用户用量数据。</p></div></div>
        <form className="history-filter-form" onSubmit={applyFilters}>
          <div className="history-filter-grid">
            <label>用户<select value={draftFilters.userID} onChange={(event) => updateFilter('userID', event.target.value)}><option value="">全部用户</option>{users.data?.items.map((user) => <option key={user.id} value={user.id}>{user.name} · {user.email}</option>)}</select></label>
            <label>结算状态<select value={draftFilters.status} onChange={(event) => updateFilter('status', event.target.value)}><option value="">全部状态</option><option value="completed">成功</option><option value="failed">失败</option><option value="reserved">处理中</option><option value="reconcile">待核对</option></select></label>
            <label>模型<input value={draftFilters.model} onChange={(event) => updateFilter('model', event.target.value)} maxLength={120} placeholder="例如 gpt-5.6-luna" /></label>
            <label>接口<select value={draftFilters.endpoint} onChange={(event) => updateFilter('endpoint', event.target.value)}><option value="">全部接口</option>{endpointOptions.map((endpoint) => <option key={endpoint} value={endpoint}>{endpoint}</option>)}</select></label>
            <label>开始时间<input type="datetime-local" step={1} value={draftFilters.from} onChange={(event) => updateFilter('from', event.target.value)} /></label>
            <label>结束时间<input type="datetime-local" step={1} value={draftFilters.to} onChange={(event) => updateFilter('to', event.target.value)} /></label>
          </div>
          <div className="history-filter-actions"><button className="button secondary" type="button" onClick={clearFilters}><RotateCcw size={15} /> 清空</button><button className="button primary" type="submit" disabled={usage.isFetching}>{usage.isFetching ? <><LoaderCircle className="spin" size={15} /> 查询中…</> : <><Search size={15} /> 查询</>}</button></div>
        </form>
      </section>

      <section className="panel">
        <div className="panel-heading"><div><h2>全部用户用量</h2><p>按创建时间倒序排列，并显示符合当前筛选条件的总记录数和总页数。</p></div></div>
        <div className="batch-review-toolbar"><div><strong>已选 {selectedCurrentIDs.size} 条待核对请求</strong><p>勾选当前页后批量处理；翻页或查询会清空勾选。</p></div><div className="batch-review-actions"><button type="button" className="button secondary" disabled={!filters.userID || usage.isFetching} title="先选择用户并点击查询；核对该用户全部待核对请求，不受时间或模型筛选限制" onClick={() => setBatchSelection({ user_id: filters.userID })}>按所选用户核对</button><button type="button" className="button primary" disabled={!selectedCurrentIDs.size || usage.isFetching} onClick={() => setBatchSelection({ request_ids: [...selectedCurrentIDs], user_id: filters.userID || undefined })}>批量核对（{selectedCurrentIDs.size}）</button></div></div>
        {reviewFeedback ? <div className="panel-notice"><div className="notice notice-success" role="status">{reviewFeedback}</div></div> : null}
        {usage.isPending ? <Loading label="正在加载用量" /> : usage.isError ? <div className="panel-notice"><ErrorNotice message="无法加载全部用户用量，请检查筛选条件" /></div> : <RequestTable items={usage.data.items} showUser selectedIDs={selectedCurrentIDs} onSelectionChange={setSelectedIDs} onReview={(item) => { setReviewFeedback(''); setReviewRequestID(item.id) }} onViewImages={setImageRequest} emptyTitle="没有符合条件的用量" emptyDescription="请调整用户、时间、模型或状态筛选后重试。" />}
        {usage.data && <HistoryPagination page={pagination.page} pageSize={pagination.pageSize} hasMore={usage.data.pagination.has_more} canGoPrevious={pagination.canGoPrevious} totalCount={usage.data.pagination.total_count} totalPages={usage.data.pagination.total_pages} disabled={usage.isFetching} onPrevious={() => { setSelectedIDs(new Set()); pagination.previous() }} onNext={() => { setSelectedIDs(new Set()); pagination.next(usage.data.pagination.next_cursor) }} onPageSizeChange={(size) => { setSelectedIDs(new Set()); pagination.setPageSize(size) }} />}
      </section>
      {reviewRequestID ? <RequestReviewModal key={reviewRequestID} requestID={reviewRequestID} onClose={() => setReviewRequestID('')} onResolved={setReviewFeedback} /> : null}
      {batchSelection ? <BatchRequestReviewModal selection={batchSelection} userLabel={batchSelection.user_id ? selectedUser?.name || batchSelection.user_id : undefined} onClose={() => setBatchSelection(null)} onResolved={(message) => { setReviewFeedback(message); setSelectedIDs(new Set()) }} /> : null}
      {imageRequest ? <RequestImagesModal requestID={imageRequest.id} expectedCount={imageRequest.image_count} onClose={() => setImageRequest(null)} /> : null}
    </div>
  )
}
