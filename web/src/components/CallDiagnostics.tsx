import { formatNumber } from '../lib/format'
import type { CallDiagnostics as Diagnostics } from '../types'

const transportLabels: Record<string, string> = {
  client_disconnected: '客户端已断开',
  upstream_timeout: '等待上游超时',
  upstream_read_error: '读取上游响应中断',
  upstream_stream_incomplete: '上游未返回完整结束事件',
  upstream_stream_error: '上游流内报错',
  upstream_response_incomplete: '上游返回失败或未完成结果',
  upstream_body_invalid: '上游响应读取失败或超过上限',
}
const settlementLabels: Record<string, string> = {
  completed: '已完成结算', reconcile: '待人工核对', recovery_pending: '状态保存失败，等待恢复', pending: '尚未结算',
}

export function CallDiagnostics({ data }: { data?: Diagnostics | null }) {
  if (!data?.version) return <p className="call-diagnostics-legacy">此记录暂无独立诊断摘要（历史记录或未覆盖的接口），不能仅凭日志正文缺少 usage 判断上游未返回用量。</p>
  const usage = data.usage
  return <section className="call-diagnostics" aria-label="调用诊断摘要">
    <header><strong>调用诊断摘要</strong><span>原始调用快照 · 不受正文截断影响</span></header>
    <dl>
      <div><dt>响应完整性</dt><dd>{data.complete ? '已收到完整结束事件' : '未确认完整结束'}<small>{data.transport_error ? transportLabels[data.transport_error] ?? data.transport_error : '未记录传输异常'}</small></dd></div>
      <div><dt>当时结算状态</dt><dd>{settlementLabels[data.settlement_status] ?? data.settlement_status}<small>{data.settlement_error || '无结算错误'}</small></dd></div>
      <div><dt>计费用量证据</dt><dd>{data.usage_final ? '已收到最终用量' : data.usage_found ? '仅收到部分用量' : '未收到有效用量'}<small>已确认图片 {formatNumber(data.image_count)} 张</small></dd></div>
      <div><dt>Token 快照（不代表已扣费）</dt><dd>{data.usage_found && usage ? <>输入 {formatNumber(usage.input_tokens)} · 输出 {formatNumber(usage.output_tokens)}<small>缓存输入 {formatNumber(usage.cached_input_tokens)}（包含在输入内）</small></> : '—'}</dd></div>
      <div><dt>最后事件 / 结束事件</dt><dd><code>{data.last_event || '—'}</code><small><code>{data.terminal_event || '未收到'}</code></small></dd></div>
      <div><dt>上游请求 ID</dt><dd><code>{data.upstream_request_id || '上游未提供'}</code><small>协议：{data.protocol}</small></dd></div>
      {data.database_error || data.recovery_error ? <div><dt>数据库诊断码</dt><dd><code>{data.database_error || '—'}</code><small>状态保存：{data.recovery_error || '正常'}</small></dd></div> : null}
      {data.observation_error ? <div><dt>诊断解析提示</dt><dd><code>{data.observation_error}</code><small>部分事件无法完整解析，请结合上游记录核实。</small></dd></div> : null}
    </dl>
    <p>HTTP 200 只表示已开始响应，不等于生成完成或结算成功。人工核对后的最新状态请以用量明细为准。</p>
  </section>
}
