import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  CheckCircle2,
  CircleGauge,
  Clock3,
  Cpu,
  Database,
  Gauge,
  HardDrive,
  MemoryStick,
  Megaphone,
  LoaderCircle,
  Pause,
  Play,
  RadioTower,
  RefreshCw,
  Save,
  ServerCog,
  TriangleAlert,
  Wifi,
} from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { APIError, apiFetch } from '../api/client'
import { ErrorNotice, Loading } from '../components/Feedback'
import type { PublicTokenStatsAdjustment, SystemMonitoring, SystemMonitoringPoint } from '../types'

function formatBytes(bytes: number) {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  return `${(bytes / 1024 ** index).toFixed(index >= 3 ? 2 : 1)} ${units[index]}`
}

function formatDuration(seconds: number) {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${minutes} 分钟`
  return `${minutes} 分钟`
}

function formatClock(value: string) {
  return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(new Date(value))
}

function clampPercent(value: number) {
  return Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0))
}

function healthTone(value: number, warning = 70, danger = 85) {
  if (value >= danger) return 'danger'
  if (value >= warning) return 'warning'
  return 'healthy'
}

function errorMessage(reason: unknown) {
  return reason instanceof APIError ? reason.message : '无法读取系统监控数据'
}

function TrendChart({ points }: { points: SystemMonitoringPoint[] }) {
  const visible = points.slice(-60)
  const chartPoints = visible.length > 1 ? visible : [
    ...(visible[0] ? [{ ...visible[0], timestamp: new Date(Date.parse(visible[0].timestamp) - 5000).toISOString() }] : []),
    ...visible,
  ]
  const width = 680
  const height = 230
  const padding = 22
  const innerWidth = width - padding * 2
  const innerHeight = height - padding * 2
  const pathFor = (pick: (point: SystemMonitoringPoint) => number) => chartPoints.map((point, index) => {
    const x = padding + (index / Math.max(1, chartPoints.length - 1)) * innerWidth
    const y = padding + (1 - clampPercent(pick(point)) / 100) * innerHeight
    return `${index === 0 ? 'M' : 'L'} ${x.toFixed(1)} ${y.toFixed(1)}`
  }).join(' ')
  const labels = visible.length ? [visible[0], visible[Math.floor((visible.length - 1) / 2)], visible[visible.length - 1]] : []

  return (
    <div className="monitor-chart-wrap">
      <div className="monitor-chart-legend"><span className="cpu"><i />CPU</span><span className="memory"><i />内存</span></div>
      {chartPoints.length > 1 ? (
        <>
          <svg viewBox={`0 0 ${width} ${height}`} role="img" aria-label="最近五分钟 CPU 与内存使用率趋势">
            {[0, 25, 50, 75, 100].map((value) => {
              const y = padding + (1 - value / 100) * innerHeight
              return <g key={value}><line x1={padding} y1={y} x2={width - padding} y2={y} className="monitor-chart-grid" /><text x={padding + 2} y={y - 5}>{value}%</text></g>
            })}
            <path className="monitor-chart-line cpu" d={pathFor((point) => point.host_cpu_percent)} />
            <path className="monitor-chart-line memory" d={pathFor((point) => point.host_memory_used_percent)} />
          </svg>
          <div className="monitor-chart-labels">{labels.map((point, index) => <span key={`${point.timestamp}-${index}`}>{formatClock(point.timestamp)}</span>)}</div>
        </>
      ) : <div className="monitor-chart-empty">正在积累趋势数据，约 5 秒后显示。</div>}
    </div>
  )
}

function ResourceMetric({ label, value, detail, icon: Icon, available = true }: { label: string; value: number; detail: string; icon: typeof Cpu; available?: boolean }) {
  const tone = available ? healthTone(value) : 'neutral'
  return (
    <div className={`monitor-resource ${tone}`}>
      <div className="monitor-resource-heading"><span><Icon size={17} />{label}</span><strong>{available ? `${value.toFixed(1)}%` : '不可用'}</strong></div>
      <div className="monitor-progress"><i style={{ width: `${available ? clampPercent(value) : 0}%` }} /></div>
      <small>{detail}</small>
    </div>
  )
}

function ServiceStatus({ icon: Icon, label, status, detail, tone }: { icon: typeof Database; label: string; status: string; detail: string; tone: 'healthy' | 'warning' | 'danger' | 'neutral' }) {
  return (
    <div className="monitor-service-row">
      <span className={`monitor-service-icon ${tone}`}><Icon size={18} /></span>
      <div><strong>{label}</strong><small>{detail}</small></div>
      <span className={`monitor-service-state ${tone}`}><i />{status}</span>
    </div>
  )
}

type PublicStatsDraft = {
  totalTokens: string
  todayTokens: string
  officialCostUSD: string
  usersWithUsage: string
  completedRequests: string
}

const emptyPublicStats: PublicTokenStatsAdjustment = {
  total_tokens: 0,
  today_tokens: 0,
  official_cost_microusd: 0,
  users_with_usage: 0,
  completed_requests_with_usage: 0,
  updated_at: '',
}

function publicStatsDraft(settings: PublicTokenStatsAdjustment): PublicStatsDraft {
  return {
    totalTokens: String(settings.total_tokens),
    todayTokens: String(settings.today_tokens),
    officialCostUSD: String(settings.official_cost_microusd / 1_000_000),
    usersWithUsage: String(settings.users_with_usage),
    completedRequests: String(settings.completed_requests_with_usage),
  }
}

function parsePublicStatsInteger(value: string) {
  const parsed = Number(value)
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : null
}

function PublicStatsSettingsPanel({ settings }: { settings: PublicTokenStatsAdjustment }) {
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState<PublicStatsDraft>(() => publicStatsDraft(settings))
  const [validationError, setValidationError] = useState('')
  const [saved, setSaved] = useState(false)
  const mutation = useMutation({
    mutationFn: (payload: Omit<PublicTokenStatsAdjustment, 'updated_at'>) => apiFetch<PublicTokenStatsAdjustment>('/api/admin/public-token-stats', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
    onSuccess: (nextSettings) => {
      setDraft(publicStatsDraft(nextSettings))
      setSaved(true)
      queryClient.setQueryData<SystemMonitoring>(['system-monitoring'], (current) => current ? { ...current, public_stats: nextSettings } : current)
      void queryClient.invalidateQueries({ queryKey: ['public-token-stats'] })
    },
  })

  function updateDraft(field: keyof PublicStatsDraft, value: string) {
    setDraft((current) => ({ ...current, [field]: value }))
    setValidationError('')
    setSaved(false)
    mutation.reset()
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const totalTokens = parsePublicStatsInteger(draft.totalTokens)
    const todayTokens = parsePublicStatsInteger(draft.todayTokens)
    const usersWithUsage = parsePublicStatsInteger(draft.usersWithUsage)
    const completedRequests = parsePublicStatsInteger(draft.completedRequests)
    const officialCostUSD = Number(draft.officialCostUSD)
    const officialCostMicrousd = Math.round(officialCostUSD * 1_000_000)
    if ([totalTokens, todayTokens, usersWithUsage, completedRequests].some((value) => value === null) ||
      !Number.isFinite(officialCostUSD) || officialCostUSD < 0 || !Number.isSafeInteger(officialCostMicrousd)) {
      setValidationError('请输入不小于 0 的有效数字；Token、人数和请求数必须是整数。')
      return
    }
    mutation.mutate({
      total_tokens: totalTokens!,
      today_tokens: todayTokens!,
      official_cost_microusd: officialCostMicrousd,
      users_with_usage: usersWithUsage!,
      completed_requests_with_usage: completedRequests!,
    })
  }

  const saveError = mutation.error instanceof APIError ? mutation.error.message : mutation.isError ? '保存首页展示增量失败' : ''
  return (
    <section className="panel public-stats-config-panel">
      <div className="panel-heading">
        <div><h2><Megaphone size={17} /> 首页展示增量</h2><p>只叠加到首页公开统计；控制台、用量明细和账单始终保持数据库真实值。</p></div>
        <span className="monitor-panel-meta">公开数据缓存最多 30 秒</span>
      </div>
      <form onSubmit={save}>
        <div className="public-stats-config-grid">
          <label><span>累计 Token 增量</span><input inputMode="numeric" min="0" step="1" type="number" value={draft.totalTokens} onChange={(event) => updateDraft('totalTokens', event.target.value)} /><small>加到真实累计 Token</small></label>
          <label><span>今日 Token 增量</span><input inputMode="numeric" min="0" step="1" type="number" value={draft.todayTokens} onChange={(event) => updateDraft('todayTokens', event.target.value)} /><small>加到真实今日 Token</small></label>
          <label><span>官方价增量（美元）</span><input min="0" step="0.000001" type="number" value={draft.officialCostUSD} onChange={(event) => updateDraft('officialCostUSD', event.target.value)} /><small>加到官方价累计估算</small></label>
          <label><span>使用人数增量</span><input inputMode="numeric" min="0" step="1" type="number" value={draft.usersWithUsage} onChange={(event) => updateDraft('usersWithUsage', event.target.value)} /><small>加到真实使用人数</small></label>
          <label><span>有效请求数增量</span><input inputMode="numeric" min="0" step="1" type="number" value={draft.completedRequests} onChange={(event) => updateDraft('completedRequests', event.target.value)} /><small>加到真实有效请求数</small></label>
        </div>
        <div className="public-stats-config-actions">
          <span className={validationError || saveError ? 'text-danger' : saved ? 'text-success' : ''}>{validationError || saveError || (saved ? '已保存，首页将在缓存更新后显示新数据。' : '设置为 0 表示首页直接显示真实统计。')}</span>
          <button className="button primary" disabled={mutation.isPending} type="submit">{mutation.isPending ? <><LoaderCircle className="spin" size={16} /> 保存中…</> : <><Save size={16} /> 保存展示增量</>}</button>
        </div>
      </form>
    </section>
  )
}

export function AdminSystemPage() {
  const [paused, setPaused] = useState(false)
  const monitoring = useQuery({
    queryKey: ['system-monitoring'],
    queryFn: () => apiFetch<SystemMonitoring>('/api/admin/system'),
    refetchInterval: paused ? false : 5000,
    refetchIntervalInBackground: false,
  })

  if (monitoring.isPending) return <Loading label="正在读取服务器状态" />
  if (monitoring.isError) return <div className="page"><ErrorNotice message={errorMessage(monitoring.error)} /></div>
  const data = monitoring.data
  const runtime = data.runtime
  const traffic = data.traffic
  // Keep the monitoring page usable during a partial/legacy response. Go nil
  // slices are encoded as null, while TypeScript's static types do not validate
  // JSON at runtime.
  const history = Array.isArray(runtime.history) ? runtime.history : []
  const topEndpoints = Array.isArray(traffic.top_endpoints) ? traffic.top_endpoints : []
  const dbPool = data.database.pool
  const concurrencyLimit = data.limits.global_concurrency_limit || data.limits.recommended_text_concurrency
  const concurrencyPercent = concurrencyLimit > 0 ? runtime.in_flight * 100 / concurrencyLimit : 0
  const dbPercent = dbPool.max_conns > 0 ? dbPool.acquired_conns * 100 / dbPool.max_conns : 0
  const issues = [
    runtime.host_metrics_available && runtime.host_cpu_percent >= 85 ? 'CPU 使用率较高' : '',
    runtime.host_metrics_available && runtime.host_memory_used_percent >= 85 ? '主机内存使用率较高' : '',
    dbPercent >= 85 ? '数据库连接池接近上限' : '',
    data.redis.configured && !data.redis.available ? 'Redis 当前不可用' : '',
    traffic.enabled_channels > 0 && traffic.healthy_channels === 0 ? '没有健康的上游渠道' : '',
    traffic.reconcile_requests > 0 ? `${traffic.reconcile_requests} 个请求等待人工核对` : '',
  ].filter(Boolean)
  const overallTone = issues.some((issue) => issue.includes('不可用') || issue.includes('没有健康')) ? 'danger' : issues.length ? 'warning' : 'healthy'

  return (
    <div className="page monitor-page">
      <header className="page-heading action-heading monitor-heading">
        <div><span className="eyebrow">运行状态</span><h1>系统监控</h1><p>观察服务器资源、API 流量和基础服务健康度，指标每 5 秒更新。</p></div>
        <div className="monitor-heading-actions">
          <span className={`monitor-live ${paused ? 'paused' : ''}`}><i />{paused ? '已暂停' : `实时 · ${formatClock(data.generated_at)}`}</span>
          <button className="button secondary" type="button" onClick={() => setPaused((value) => !value)}>{paused ? <Play size={16} /> : <Pause size={16} />}{paused ? '继续刷新' : '暂停刷新'}</button>
          <button className="icon-button" type="button" title="立即刷新" aria-label="立即刷新" disabled={monitoring.isFetching} onClick={() => void monitoring.refetch()}><RefreshCw className={monitoring.isFetching ? 'spin' : undefined} size={17} /></button>
        </div>
      </header>

      <section className="monitor-overview" aria-label="系统关键指标">
        <div className={`monitor-capacity ${healthTone(concurrencyPercent, 75, 100)}`}>
          <span><Activity size={17} />当前 API 并发</span>
          <div><strong>{runtime.in_flight}</strong><em>/ {concurrencyLimit}</em></div>
          <small>全站并发上限；单用户上限 {data.limits.per_user_concurrency_limit}，图片任务建议 {data.limits.recommended_image_concurrency}</small>
          <div className="monitor-capacity-line"><i style={{ width: `${clampPercent(concurrencyPercent)}%` }} /></div>
        </div>
        <ResourceMetric label="CPU" value={runtime.host_cpu_percent} available={runtime.host_metrics_available} detail={runtime.host_metrics_available ? `${runtime.cpu_count} 核 · Load ${runtime.load_average_1.toFixed(2)}` : '部署到 Linux 后显示'} icon={Cpu} />
        <ResourceMetric label="主机内存" value={runtime.host_memory_used_percent} available={runtime.host_metrics_available} detail={runtime.host_metrics_available ? `${formatBytes(runtime.host_memory_total_bytes - runtime.host_memory_available_bytes)} / ${formatBytes(runtime.host_memory_total_bytes)}` : '部署到 Linux 后显示'} icon={MemoryStick} />
        <div className="monitor-kpi"><span><Gauge size={17} />请求速率</span><strong>{runtime.requests_per_minute.toFixed(1)}</strong><small>次 / 分钟</small></div>
        <div className={`monitor-kpi ${healthTone(100 - runtime.success_rate, 5, 15)}`}><span><CheckCircle2 size={17} />实时成功率</span><strong>{runtime.success_rate.toFixed(1)}%</strong><small>当前采样周期</small></div>
      </section>

      {issues.length > 0 && <div className={`monitor-alert ${overallTone}`}><TriangleAlert size={19} /><div><strong>需要关注</strong><span>{issues.join('；')}</span></div></div>}

      <div className="monitor-main-grid">
        <section className="panel monitor-trend-panel">
          <div className="panel-heading"><div><h2>资源趋势</h2><p>内存保留最近 1 小时采样点，不写入数据库</p></div><span className="monitor-panel-meta">最近 {Math.min(history.length * 5, 3600) / 60} 分钟</span></div>
          <TrendChart points={history} />
        </section>
        <section className="panel monitor-health-panel">
          <div className="panel-heading"><div><h2>服务健康度</h2><p>连接池与上游可用状态</p></div><span className={`monitor-overall ${overallTone}`}><i />{overallTone === 'healthy' ? '运行正常' : overallTone === 'warning' ? '需要关注' : '存在异常'}</span></div>
          <div className="monitor-service-list">
            <ServiceStatus icon={Database} label="PostgreSQL" status={data.database.available ? '正常' : '异常'} detail={`${dbPool.acquired_conns} 使用中 · ${dbPool.idle_conns} 空闲 · 上限 ${dbPool.max_conns}`} tone={data.database.available ? healthTone(dbPercent) : 'danger'} />
            <ServiceStatus icon={Wifi} label="Redis" status={!data.redis.configured ? '未配置' : data.redis.available ? '正常' : '异常'} detail={data.redis.configured ? `${data.redis.total_conns} 个连接 · ${data.redis.pending_requests} 个等待` : '当前未启用分布式限流'} tone={!data.redis.configured ? 'neutral' : data.redis.available ? 'healthy' : 'danger'} />
            <ServiceStatus icon={RadioTower} label="上游渠道" status={data.database.traffic_available ? `${traffic.healthy_channels} / ${traffic.enabled_channels}` : '暂不可读'} detail="健康渠道 / 已启用渠道" tone={!data.database.traffic_available ? 'neutral' : traffic.enabled_channels > 0 && traffic.healthy_channels === traffic.enabled_channels ? 'healthy' : traffic.healthy_channels > 0 ? 'warning' : 'danger'} />
            <ServiceStatus icon={ServerCog} label="Go 服务" status="运行中" detail={`${runtime.goroutines} 协程 · ${runtime.go_version}`} tone="healthy" />
          </div>
        </section>
      </div>

      <section className="panel monitor-traffic-panel">
        <div className="panel-heading"><div><h2>近 {traffic.window_minutes} 分钟 API 质量</h2><p>基于调用日志实时汇总，成功和失败都会统计</p></div>{!data.database.traffic_available && <span className="monitor-overall danger"><i />汇总超时</span>}</div>
        <div className="monitor-quality-grid">
          <div><span>请求总数</span><strong>{traffic.requests.toLocaleString()}</strong><small>{traffic.success} 成功 · {traffic.failed} 失败</small></div>
          <div><span>成功率</span><strong>{traffic.success_rate.toFixed(1)}%</strong><small>近 {traffic.window_minutes} 分钟</small></div>
          <div><span>平均延迟</span><strong>{Math.round(traffic.average_latency_ms).toLocaleString()} ms</strong><small>端到端响应时间</small></div>
          <div><span>P95 延迟</span><strong>{Math.round(traffic.p95_latency_ms).toLocaleString()} ms</strong><small>95% 请求低于此值</small></div>
          <div><span>处理中</span><strong>{traffic.reserved_requests}</strong><small>已预留额度的请求</small></div>
          <div className={traffic.reconcile_requests > 0 ? 'attention' : ''}><span>待核对</span><strong>{traffic.reconcile_requests}</strong><small>需要人工处理</small></div>
        </div>
        {topEndpoints.length > 0 ? (
          <div className="table-scroll"><table className="monitor-endpoint-table"><thead><tr><th>接口</th><th>请求数</th><th>成功率</th><th>平均延迟</th></tr></thead><tbody>{topEndpoints.map((item) => <tr key={item.endpoint}><td><code>{item.endpoint}</code></td><td>{item.requests.toLocaleString()}</td><td><span className={item.success_rate < 90 ? 'text-danger' : 'text-success'}>{item.success_rate.toFixed(1)}%</span></td><td>{Math.round(item.average_latency_ms).toLocaleString()} ms</td></tr>)}</tbody></table></div>
        ) : <div className="monitor-no-traffic"><CircleGauge size={22} /><span>{data.database.traffic_available ? `近 ${traffic.window_minutes} 分钟还没有 API 请求` : '流量汇总暂不可读，下一次刷新会自动重试'}</span></div>}
      </section>

      <PublicStatsSettingsPanel settings={data.public_stats ?? emptyPublicStats} />

      <section className="monitor-runtime-strip" aria-label="运行时信息">
        <div><Clock3 size={17} /><span>运行时长</span><strong>{formatDuration(runtime.uptime_seconds)}</strong></div>
        <div><HardDrive size={17} /><span>进程 RSS</span><strong>{formatBytes(runtime.process_rss_bytes)}</strong></div>
        <div><MemoryStick size={17} /><span>Go 堆内存</span><strong>{formatBytes(runtime.heap_alloc_bytes)}</strong></div>
        <div><Database size={17} /><span>数据库连接</span><strong>{dbPool.total_conns} / {dbPool.max_conns}</strong></div>
        <div><Activity size={17} /><span>累计 API 请求</span><strong>{runtime.total_requests.toLocaleString()}</strong></div>
        <div><ServerCog size={17} /><span>请求体上限</span><strong>{formatBytes(data.limits.max_request_body_bytes)}</strong></div>
      </section>
    </div>
  )
}
