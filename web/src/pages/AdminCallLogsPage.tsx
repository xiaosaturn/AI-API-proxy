import { useMutation, useQuery } from '@tanstack/react-query'
import { ChevronDown, ChevronRight, RefreshCw } from 'lucide-react'
import { Fragment, useState } from 'react'
import { apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { HistoryPagination } from '../components/HistoryPagination'
import { CallDiagnostics } from '../components/CallDiagnostics'
import { useCursorPagination } from '../lib/cursorPagination'
import { formatDateTime, formatNumber } from '../lib/format'
import type { APICallLog, CursorPagination } from '../types'

type StatusFilter = 'all' | APICallLog['status']

const errorLabels: Record<string, string> = {
  invalid_api_key: 'API 密钥无效',
  invalid_request_error: '请求参数错误',
  insufficient_balance: '余额不足',
  rate_limit_exceeded: '请求频率超限',
  rate_limit_unavailable: '限流服务异常',
  model_not_configured: '模型未配置价格',
  model_not_allowed: '模型无权限',
  channel_unavailable: '无可用渠道',
  server_error: '中转服务内部错误',
  server_panic: '中转服务异常中断',
  upstream_unavailable: '无法连接上游',
  upstream_result_uncertain: '上游结果不确定',
  upstream_response_error: '上游响应异常',
  usage_missing: '缺少计费用量',
  image_price_not_configured: '图片工具价格未配置',
  settlement_failed: '结算失败',
  cost_calculation_failed: '费用计算失败',
  client_disconnected: '客户端中断连接',
  upstream_timeout: '等待上游超时',
  upstream_read_error: '上游响应读取中断',
  upstream_stream_incomplete: '上游响应未完整结束',
  upstream_stream_error: '上游流内报错',
  upstream_response_incomplete: '上游返回失败或未完成结果',
  reservation_timeout: '额度预留超时，待核对',
}

function errorLabel(code?: string) {
  if (!code) return '—'
  if (/^upstream_\d{3}$/.test(code)) return `上游返回 ${code.slice('upstream_'.length)}`
  return errorLabels[code] ?? code
}

export function AdminCallLogsPage() {
  const [status, setStatus] = useState<StatusFilter>('all')
  const [expandedLogID, setExpandedLogID] = useState('')
  const pagination = useCursorPagination(20)
  const query = new URLSearchParams({ limit: String(pagination.pageSize) })
  if (pagination.cursor) query.set('cursor', pagination.cursor)
  if (status !== 'all') query.set('status', status)
  const logs = useQuery({
    queryKey: ['admin-call-logs', status, pagination.cursor, pagination.pageSize],
    queryFn: () => apiFetch<{ items: APICallLog[]; pagination: CursorPagination }>(`/api/admin/call-logs?${query.toString()}`),
  })

  function changeStatus(nextStatus: StatusFilter) {
    setStatus(nextStatus)
    setExpandedLogID('')
    pagination.reset()
  }

  function previousPage() {
    setExpandedLogID('')
    pagination.previous()
  }

  function nextPage(nextCursor?: string) {
    setExpandedLogID('')
    pagination.next(nextCursor)
  }

  function changePageSize(pageSize: number) {
    setExpandedLogID('')
    pagination.setPageSize(pageSize)
  }

  return (
    <div className="page">
      <header className="page-heading">
        <span className="eyebrow">API 运行追踪</span>
        <h1>调用日志</h1>
        <p>查看所有 AI 接口调用，包括鉴权、参数、限流、额度预留、上游和结算阶段的成功与失败。</p>
      </header>

      <section className="panel">
        <div className="panel-heading">
          <div><h2>调用记录</h2><p>分页显示全部调用；展开后按需加载脱敏正文，不保存 Authorization 或完整 API Key。</p></div>
          <div className="call-log-controls">
            <label>
              调用状态
              <select value={status} onChange={(event) => changeStatus(event.target.value as StatusFilter)}>
                <option value="all">全部</option>
                <option value="success">成功</option>
                <option value="failed">失败</option>
              </select>
            </label>
            <button className="button compact secondary" type="button" onClick={() => void logs.refetch()} disabled={logs.isFetching}>
              <RefreshCw className={logs.isFetching ? 'spin' : ''} size={14} /> 刷新
            </button>
          </div>
        </div>
        {logs.isPending ? <Loading label="正在加载调用日志" /> : logs.isError ? (
          <div className="panel-notice"><ErrorNotice message="无法加载调用日志，请稍后重试" /></div>
        ) : logs.data.items.length === 0 ? (
          <EmptyState title="还没有调用日志" description="通过任一受支持的 AI 接口发起请求后，成功或失败结果都会显示在这里。" />
        ) : (
          <div className="table-scroll call-log-scroll">
            <table className="call-log-table">
              <thead><tr><th>时间</th><th>结果 / HTTP</th><th>用户 / 密钥</th><th>请求</th><th>模型</th><th>错误原因</th><th>耗时</th><th>详情</th></tr></thead>
              <tbody>{logs.data.items.map((log) => (
                <Fragment key={log.id}>
                  <tr className={expandedLogID === log.id ? 'call-log-row-expanded' : undefined}>
                    <td>{formatDateTime(log.created_at)}</td>
                    <td><span className={`status status-${log.status === 'success' ? 'completed' : 'failed'}`}>{log.status === 'success' ? '成功' : '失败'}</span><small className="table-subtitle">HTTP {log.http_status}</small></td>
                    <td>{log.user_email ? <><strong>{log.user_name || log.user_email}</strong><small className="table-subtitle">{log.api_key_name || '未命名密钥'} · {log.user_email}</small></> : <span className="muted-id">鉴权前 / 未识别</span>}</td>
                    <td><strong>{log.method}</strong> <code>{log.endpoint}</code>{log.request_id && <small className="table-subtitle muted-id call-log-request-id">请求 ID：{log.request_id}</small>}</td>
                    <td><span className="model-name">{log.model || '—'}</span></td>
                    <td>{errorLabel(log.error_code)}{log.error_code && <small className="table-subtitle">{log.error_code}</small>}</td>
                    <td>{formatNumber(log.latency_ms)} ms</td>
                    <td><button className="button compact secondary call-log-detail-toggle" type="button" aria-expanded={expandedLogID === log.id} onClick={() => setExpandedLogID((current) => current === log.id ? '' : log.id)}>{expandedLogID === log.id ? <ChevronDown size={14} /> : <ChevronRight size={14} />}{expandedLogID === log.id ? '收起' : '展开'}</button></td>
                  </tr>
                  {expandedLogID === log.id && <CallLogDetailsRow logID={log.id} />}
                </Fragment>
              ))}</tbody>
            </table>
          </div>
        )}
        {logs.data && <HistoryPagination page={pagination.page} pageSize={pagination.pageSize} hasMore={logs.data.pagination.has_more} canGoPrevious={pagination.canGoPrevious} totalCount={logs.data.pagination.total_count} totalPages={logs.data.pagination.total_pages} disabled={logs.isFetching} onPrevious={previousPage} onNext={() => nextPage(logs.data.pagination.next_cursor)} onPageSizeChange={changePageSize} />}
      </section>
    </div>
  )
}

function CallLogDetailsRow({ logID }: { logID: string }) {
  const detail = useQuery({
    queryKey: ['admin-call-log-detail', logID],
    queryFn: () => apiFetch<APICallLog>(`/api/admin/call-logs/${logID}`),
  })
  const replay = useMutation({ mutationFn: () => apiFetch<{ replayed: boolean; http_status: number; body: string }>(`/api/admin/call-logs/${logID}/replay`, { method: 'POST' }) })

  return (
    <tr className="call-log-detail-row">
      <td colSpan={8}>
        {detail.isPending ? <Loading label="正在加载调用详情" /> : detail.isError ? <ErrorNotice message="无法加载调用详情" /> : (
          <div className="call-log-detail-content">
            <div className="call-log-detail-note">仅管理员可见。API Key、密码、Secret、Base64 图片和上传文件会自动脱敏或省略；单侧正文最多保留 64 KiB。</div>
            <div className="call-log-replay-actions"><button className="button compact secondary" type="button" onClick={() => { if (window.confirm('确认重放此失败请求？这会再次调用上游并可能产生费用。')) replay.mutate() }} disabled={replay.isPending || detail.data.status !== 'failed'}><RefreshCw size={14} />{replay.isPending ? '重放中…' : '安全重放此请求'}</button>{replay.isSuccess && <span>重放完成，HTTP {replay.data.http_status}</span>}{replay.isError && <span className="error-text">{replay.error.message}</span>}</div>
            <CallDiagnostics data={detail.data.diagnostics} />
            <div className="call-log-payload-grid">
              <LogPayload title="请求正文" body={detail.data.request_body} truncated={detail.data.request_truncated} />
              <LogPayload title="响应正文" body={detail.data.response_body} truncated={detail.data.response_truncated} />
            </div>
          </div>
        )}
      </td>
    </tr>
  )
}

function LogPayload({ title, body, truncated = false }: { title: string; body?: string; truncated?: boolean }) {
  return (
    <section className="call-log-payload">
      <header><strong>{title}</strong>{truncated && <span>内容已截断</span>}</header>
      <pre>{body || '此条日志没有可用正文；旧日志是在详情功能上线前创建的。'}</pre>
    </section>
  )
}
