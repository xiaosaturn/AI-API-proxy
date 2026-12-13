import { useQuery } from '@tanstack/react-query'
import { ArrowUpRight, CheckCircle2, CircleDollarSign, Copy, Gift, KeyRound, MessageCircle, RadioTower, TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch } from '../api/client'
import { Loading } from '../components/Feedback'
import { RequestTable } from '../components/RequestTable'
import { RequestImagesModal } from '../components/RequestImagesModal'
import { Modal } from '../components/Modal'
import { UsageChart } from '../components/UsageChart'
import { publicAPIBaseURL } from '../config'
import { formatNumber, formatUSD } from '../lib/format'
import type { Dashboard, GlobalTokenStats, RequestRecord } from '../types'

function DashboardMetric({ label, value, detail }: { label: string; value: string; detail: string }) {
  return (
    <div className="metric-cell">
      <span>{label}</span>
      <strong>{value}</strong>
      <small>{detail}</small>
    </div>
  )
}

function GlobalTokenStatsPanel({ stats }: { stats: GlobalTokenStats }) {
  return (
    <section className="panel global-token-panel">
      <div className="panel-heading">
        <div><h2>全站 Token 统计</h2><p>汇总所有用户已完成的请求，仅管理员可见；数据最多延迟 30 秒。</p></div>
        <a className="panel-link" href="https://developers.openai.com/api/docs/pricing" rel="noreferrer" target="_blank">OpenAI 官方价格 <ArrowUpRight size={15} /></a>
      </div>
      <div className="global-token-summary">
        <div className="global-token-primary"><span>累计全站 Token</span><strong>{formatNumber(stats.total_tokens)}</strong><small>输入（含缓存）+ 输出</small></div>
        <div><span>今日全站 Token</span><strong>{formatNumber(stats.today_tokens)}</strong><small>今日所有用户已完成请求</small></div>
        <div><span>官方价累计估算</span><strong>{formatUSD(stats.total_official_cost_microusd, 4)}</strong><small>OpenAI 标准 1× 基准价，不含站内倍率</small></div>
        <div><span>平台实际结算</span><strong>{formatUSD(stats.total_billed_microusd, 4)}</strong><small>包含站内倍率及图片结算费用</small></div>
      </div>
      <div className="global-token-breakdown">
        <div><span>累计输入 Token</span><strong>{formatNumber(stats.total_input_tokens)}</strong></div>
        <div><span>其中缓存输入</span><strong>{formatNumber(stats.total_cached_input_tokens)}</strong></div>
        <div><span>累计输出 Token</span><strong>{formatNumber(stats.total_output_tokens)}</strong></div>
        <div><span>产生用量用户</span><strong>{formatNumber(stats.users_with_usage)}</strong></div>
        <div><span>有 Token 的完成请求</span><strong>{formatNumber(stats.completed_requests_with_usage)}</strong></div>
      </div>
    </section>
  )
}

export function DashboardPage({ isAdmin, enterprise=false }: { isAdmin: boolean; enterprise?: boolean }) {
  const [rechargeContactOpen, setRechargeContactOpen] = useState(false)
  const [imageRequest, setImageRequest] = useState<RequestRecord | null>(null)
  const dashboard = useQuery({ queryKey: ['dashboard'], queryFn: () => apiFetch<Dashboard>('/api/dashboard') })
  if (dashboard.isPending) return <Loading label="正在加载控制台" />
  if (dashboard.isError) return <div className="notice notice-error">无法加载控制台数据</div>
  const data = dashboard.data
  const baseURL = publicAPIBaseURL
  const heldBalance = data.reserved_microusd + data.reconcile_microusd

  return (
    <div className="page">
      <header className="page-heading action-heading">
        <div><span className="eyebrow">工作台</span><h1>控制台概览</h1><p>查看余额、Token 用量、渠道状态和最近 API 请求。</p></div>
        <Link to="/console/keys" className="button primary"><KeyRound size={17} /> 查看 API 密钥</Link>
      </header>
      <section className="metric-band">
        <div className="metric-balance">
          <span>{enterprise?'公司可用额度':'可用余额'}</span>
          <strong>{formatUSD(data.balance_microusd)}</strong>
          {enterprise?<small>取员工剩余限额与公司可用余额的较小值；不是个人钱包。</small>:null}
          <small>{heldBalance > 0
            ? `处理中 ${formatUSD(data.reserved_microusd, 4)} · 待核对 ${formatUSD(data.reconcile_microusd, 4)}`
            : '当前没有冻结额度'}</small>
        </div>
        <div className="metric-overview-main">
          <div className="metric-grid">
            <DashboardMetric label="今日消费" value={formatUSD(data.today_microusd, 4)} detail="按实际结算费用" />
            <DashboardMetric label="今日 Token" value={formatNumber(data.today_tokens ?? 0)} detail="输入（含缓存）+ 输出" />
            <DashboardMetric label="累计 Token" value={formatNumber(data.total_tokens ?? 0)} detail="输入（含缓存）+ 输出" />
            <DashboardMetric label="本月请求" value={formatNumber(data.month_requests)} detail="本月累计调用" />
            <DashboardMetric label="请求成功率" value={`${data.success_rate.toFixed(1)}%`} detail="成功请求占比" />
          </div>
          <div className="metric-endpoint">
            <div className="metric-endpoint-label"><span>API Base URL</span><small>OpenAI 兼容接口地址</small></div>
            <div className="metric-endpoint-value"><code>{baseURL}</code><button className="icon-button small" type="button" title="复制地址" aria-label="复制 API Base URL" onClick={() => navigator.clipboard.writeText(baseURL)}><Copy size={15} /></button></div>
          </div>
        </div>
      </section>
      {!isAdmin && !enterprise && <section className="signup-bonus-banner" aria-label="注册赠送额度">
        <div><span className="eyebrow">新用户专享</span><h2>注册即送 US$10 体验额度</h2><p>无需充值，注册后自动到账，可直接调用 API；赠送额度仅发放一次，不参与邀请返佣。</p></div><Gift size={34} />
      </section>}
      {!isAdmin && !enterprise && <section className="first-recharge-banner" aria-label="首次充值优惠">
        <div className="first-recharge-copy"><span className="eyebrow">首次充值优惠</span><h2>充值额度加赠，立即解锁 API 使用</h2><p>联系管理员确认收款后登记，充值本金和赠送额度会分别记录，实际使用按模型价格结算。</p></div>
        <div className="first-recharge-tiers">
          {[['¥100', 'US$100', '无赠送'], ['¥200', 'US$110', '含 US$10 赠送'], ['¥300', 'US$330', '含 US$30 赠送'], ['¥400', 'US$460', '含 US$60 赠送'], ['¥500', 'US$600', '含 US$100 赠送']].map(([recharge, total, detail], index) => <div className={`first-recharge-tier${index === 4 ? ' featured' : ''}`} key={recharge}><span>充值 {recharge}</span><strong>{total}</strong><small>{detail}</small></div>)}
        </div>
        <button className="button primary first-recharge-contact" type="button" onClick={() => setRechargeContactOpen(true)}><MessageCircle size={17} />添加微信充值</button>
      </section>}
      {isAdmin && data.global_token_stats ? <GlobalTokenStatsPanel stats={data.global_token_stats} /> : null}
      {!data.openai_ready && (
        <div className="notice notice-warning"><TriangleAlert size={18} /> OpenAI 渠道或模型价格尚未配置，API 请求暂不可用。{isAdmin ? <Link to="/console/admin/openai">前往配置</Link> : <span>请联系管理员。</span>}</div>
      )}
      <div className="dashboard-grid">
        <section className="panel chart-panel">
          <div className="panel-heading"><div><h2>近 7 天用量</h2><p>按实际结算费用统计</p></div><Link to="/console/usage" className="panel-link">查看明细 <ArrowUpRight size={15} /></Link></div>
          <UsageChart data={data.series ?? []} />
        </section>
        <section className="panel channel-panel">
          <div className="panel-heading"><div><h2>渠道状态</h2><p>上游连接与计费就绪状态</p></div></div>
          <div className={`channel-orb ${data.openai_healthy ? 'healthy' : 'unhealthy'}`}><RadioTower size={25} /></div>
          <h3>OpenAI 官方 API</h3>
          <div className="channel-row"><span>连接状态</span><strong className={data.openai_healthy ? 'text-success' : 'text-danger'}>{data.openai_healthy ? <><CheckCircle2 size={16} /> 正常</> : <><TriangleAlert size={16} /> 异常</>}</strong></div>
          <div className="channel-row"><span>计费状态</span><strong>{data.openai_ready ? '已就绪' : '待配置'}</strong></div>
          <div className="channel-row"><span>扣费方式</span><strong><CircleDollarSign size={16} /> 预占后结算</strong></div>
        </section>
      </div>
      <section className="panel">
        <div className="panel-heading"><div><h2>最近请求</h2><p>显示最近 10 次调用</p></div><Link to="/console/usage" className="panel-link">全部记录 <ArrowUpRight size={15} /></Link></div>
        <RequestTable items={data.recent ?? []} onViewImages={setImageRequest} />
      </section>
      {imageRequest ? <RequestImagesModal requestID={imageRequest.id} expectedCount={imageRequest.image_count} onClose={() => setImageRequest(null)} /> : null}
      {rechargeContactOpen && <Modal title="添加微信充值" description="扫码添加好友，确认充值档位后由管理员登记到账。" onClose={() => setRechargeContactOpen(false)}>
        <div className="recharge-contact-modal"><img src="/wechat-contact-qr-code.png" width="700" height="700" alt="微信充值联系二维码" /><div><strong>请添加微信好友</strong><p>备注你的注册邮箱和充值档位，例如“充值 ¥200”。管理员确认收款后，会按控制台显示的档位登记额度。</p><p>¥200 档为 US$100 本金 + US$10 赠送；赠送额度不参与邀请返佣。</p></div><button className="button secondary" type="button" onClick={() => setRechargeContactOpen(false)}>关闭</button></div>
      </Modal>}
    </div>
  )
}
