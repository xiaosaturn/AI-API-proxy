import {
  Activity,
  ArrowRight,
  BrainCircuit,
  ChevronRight,
  CircleDollarSign,
  Code2,
  Copy,
  History,
  ImageIcon,
  KeyRound,
  LayoutTemplate,
  LockKeyhole,
  RadioTower,
  ReceiptText,
  ShieldCheck,
  ShoppingBag,
  UserPlus,
  UsersRound,
  WalletCards,
} from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { InvitationHelp, PublicFooter } from '../components/PublicFooter'
import { ThemeToggle } from '../components/ThemeProvider'
import { apiFetch } from '../api/client'
import { formatNumber, formatUSD } from '../lib/format'
import type { PublicTokenStats, User } from '../types'

const curlExample = `curl https://your-relay.example/v1/responses \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"已配置的模型名","input":"你好"}'`

const capabilities = [
  { icon: ShieldCheck, title: '官方 OpenAI API', text: '平台集中管理官方上游凭证，用户无需接触真实 Key。' },
  { icon: KeyRound, title: '独立虚拟密钥', text: '每个应用使用独立密钥，可设置 RPM 并随时吊销。' },
  { icon: WalletCards, title: '人工额度', text: '管理员逐笔调整美元额度，所有变动写入审计账本。' },
  { icon: RadioTower, title: '流式响应', text: '支持 Responses API 与 Chat Completions 的 SSE 输出。' },
]

const steps = [
  { number: '01', icon: UserPlus, title: '获得邀请', text: '从管理员获得有效邀请码，创建受控的团队账户。' },
  { number: '02', icon: KeyRound, title: '获取密钥', text: '注册后系统自动生成 Relay 密钥，登录控制台即可按需查看。' },
  { number: '03', icon: Code2, title: '开始调用', text: '替换 Base URL 和密钥，即可调用已开放的 OpenAI 模型。' },
]

const landingSections = [
  { id: 'capabilities', label: '产品能力' },
  { id: 'workflow', label: '接入流程' },
  { id: 'security', label: '安全与计费' },
  { id: 'changelog', label: '更新日志' },
] as const

const landingTools = [
  { to: '/generate', label: '在线生图' },
  { to: '/commerce-studio', label: '电商做图' },
  { to: '/content-studio', label: '图文创作' },
  { to: '/console/docs', label: '文档' },
] as const

const releaseNotes = [
  {
    date: '2026-12-13T22:45:00+08:00',
    displayDate: '2026.12.13',
    category: '图片接口',
    title: '支持 GPT Image 2.5 生成和编辑图片',
    summary: '使用普通 API 密钥，将 model 设为 gpt-image-2.5 即可调用。未指定模型时仍使用 gpt-image-2。',
    items: ['支持自定义尺寸和 low、medium、high 三档质量', '单独配置 2.5 的价格和倍率，用量不完整时按对应规格的单张价格结算'],
  },
  {
    date: '2026-12-13T22:30:00+08:00',
    displayDate: '2026.12.13',
    category: 'AI 超市',
    title: '微信扫码付款与人工核款',
    summary: '下单后扫码支付并提交付款说明，商家确认到账后自动制作。',
    items: ['登录用户和游客都能跟踪核款进度', '付款信息需要补充时，可在原订单重新提交，无需再次付款'],
  },
  {
    date: '2026-12-13T22:15:00+08:00',
    displayDate: '2026.12.13',
    category: 'AI 超市',
    title: '自动建单、AI 制作与在线取件',
    summary: '提交需求后可跟踪制作进度，完成后在线预览并下载图片与文案。',
    items: ['游客请保存专属取件链接，登录用户可在我的订单找回成品', '后台支持按商品设置模型与每张图片的规格，失败后可从未完成部分继续制作'],
  },
  {
    date: '2026-12-13T22:00:00+08:00',
    displayDate: '2026.12.13',
    category: 'AI 超市',
    title: '在线提交制作需求',
    summary: '在商品详情页填写需求、附上参考图，提交后可凭编号与商家确认报价和交期。',
    items: ['填写需求无需登录或提供 API Key，提交不扣费', '管理员可以管理商品、配置表单、预览提示词并跟进需求'],
  },
  {
    date: '2026-12-13T21:30:00+08:00',
    displayDate: '2026.12.13',
    category: '网站改版',
    title: '小土星 AI 超市开放服务浏览',
    summary: '首页新增服务目录、行业筛选和制作案例，Relay 入口移至开发者服务。',
    items: ['支持按需求搜索服务与查看参考价', '原控制台、API 地址及图片工具路径不变'],
  },
  {
    date: '2026-12-13',
    displayDate: '2026.12.13',
    category: '模型目录',
    title: '新增 GPT-6.3 Astra',
    summary: '模型目录新增 gpt-6.3-astra，文本用量按 OpenAI 标准费率和所配置的倍率计费。',
    items: ['支持缓存输入计费', '输入超过 272,000 Token 时，整次请求按长上下文费率计费'],
  },
  {
    date: '2026-11-23T12:00:00+08:00',
    displayDate: '2026.11.23',
    category: '模型目录',
    title: '新增 GPT-6.2 与 Claude 5.5 模型',
    summary: '模型价格目录已同步新增 GPT-6.2 Sol、GPT-6.2 Astra、Claude Opus 5.5 和 Claude Sonnet 5.5，按官方标准价格计算用量。',
    items: ['新增 gpt-6.2-sol', '新增 gpt-6.2-astra', '新增 claude-opus-5-5', '新增 claude-sonnet-5-5', '支持缓存输入价格与倍率计费'],
  },
  {
    date: '2026-09-13T12:00:00+08:00',
    displayDate: '2026.09.13',
    category: '体验优化',
    title: '注册赠送额度与移动端布局优化',
    summary: '新用户注册自动获得 US$10 体验额度；同时优化首页移动端适配和后台大屏信息布局。',
    items: ['个人用户注册自动赠送 US$10', '移动端首页不再横向溢出', '后台大屏余额和统计信息完整显示', '统计时间统一按北京时间 00:00 切分'],
  },
  {
    date: '2026-09-02T12:00:00+08:00',
    displayDate: '2026.09.02',
    category: '用量统计',
    title: '新增全站 Token 数据面板',
    summary: '首页展示脱敏后的平台 Token 汇总，并支持配置公开展示增量；管理员控制台始终保留输入、缓存、输出、官方价估算与实际结算的真实数据。',
    items: ['汇总所有用户已完成请求', '首页展示增量可由管理员独立配置', '后台统计与账单不受展示增量影响'],
  },
  {
    date: '2026-09-02',
    displayDate: '2026.09.02',
    category: '界面优化',
    title: '控制台概览信息重新排布',
    summary: '余额、Token、请求量和成功率采用统一的三段式基线，API Base URL 独立展示，桌面端与移动端都更加清晰。',
    items: ['指标标题、数值和说明统一对齐', '移动端两列自适应且无横向溢出', '同步完善暗黑模式样式'],
  },
  {
    date: '2026-09-01',
    displayDate: '2026.09.01',
    category: '客户端接入',
    title: '新增 CCSwitch 一键导入',
    summary: '登录用户可以在接入文档中选择自己的 API Key 与可用模型，直接唤起 CCSwitch 完成 Codex 供应商导入。',
    items: ['自动读取当前账号可用模型', '提供直接唤起和复制链接两种方式', '完整密钥仅在点击导入时临时读取'],
  },
  {
    date: '2026-08-29',
    displayDate: '2026.08.29',
    category: '图片能力',
    title: '完善图片生成、编辑与 CDN 交付',
    summary: '图片生成和编辑支持更多 1K、2K、4K 常用尺寸及合法自定义尺寸，结果统一转成 PNG Base64 返回，并可选转存 COS。',
    items: ['生成与编辑统一支持自定义尺寸', '图片结果自动转存腾讯云 COS', '图片请求总时限调整为 5 分钟'],
  },
] as const

export function LandingPage({ user }: { user?: User }) {
  const [activeSection, setActiveSection] = useState('')
  const platformStats = useQuery({
    queryKey: ['public-token-stats'],
    queryFn: () => apiFetch<PublicTokenStats>('/api/public/token-stats'),
    staleTime: 30_000,
    refetchInterval: 60_000,
  })
  const stats = platformStats.data

  useEffect(() => {
    const updateActiveSection = () => {
      if (window.scrollY < 240) {
        setActiveSection('')
        return
      }

      let currentSection = ''
      landingSections.forEach(({ id }) => {
        const section = document.getElementById(id)
        if (section && section.getBoundingClientRect().top <= 120) currentSection = id
      })
      setActiveSection(currentSection)
    }

    updateActiveSection()
    window.addEventListener('scroll', updateActiveSection, { passive: true })
    window.addEventListener('hashchange', updateActiveSection)
    return () => {
      window.removeEventListener('scroll', updateActiveSection)
      window.removeEventListener('hashchange', updateActiveSection)
    }
  }, [])

  return (
    <div className="landing-page">
      <header className="landing-header">
        <div className="landing-container landing-nav">
          <Link className="landing-brand" to="/" aria-label="返回小土星 AI 超市"><span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong></Link>
          <nav aria-label="首页导航">
            {landingSections.map(({ id, label }) => (
              <a
                aria-current={activeSection === id ? 'location' : undefined}
                className={activeSection === id ? 'active' : undefined}
                href={`#${id}`}
                key={id}
                onClick={() => setActiveSection(id)}
              >
                {label}
              </a>
            ))}
            {landingTools.map(({ to, label }) => (
              <Link key={to} rel="noreferrer" target="_blank" to={to}>{label}</Link>
            ))}
          </nav>
          <div className="landing-actions">
            <ThemeToggle compact />
            {user ? (
              <Link className="button primary" to="/console">进入控制台 <ArrowRight size={16} /></Link>
            ) : (
              <><Link className="button secondary" to="/login">登录</Link><Link className="button primary" to="/register">凭邀请码注册</Link></>
            )}
          </div>
        </div>
      </header>

      <main>
        <section className="landing-container landing-hero">
          <div className="landing-hero-copy">
            <div className="landing-signup-bonus"><strong>新用户注册即送 US$10</strong><span>注册后自动到账，无需充值即可体验 API</span></div>
            <h1>一个入口，<br className="mobile-only-break" />可靠接入 <span>OpenAI。</span></h1>
            <p>使用平台统一管理的官方 API Key，通过独立密钥、人工额度与逐次计费，安全接入 Responses API 和 Chat Completions。</p>
            <div className="landing-hero-actions">
              <Link className="button primary large" to={user ? '/console' : '/register'}>{user ? '进入控制台' : '凭邀请码注册'} <ArrowRight size={17} /></Link>
              <Link className="button secondary large" to="/generate"><ImageIcon size={17} /> 使用图片 Key 生图</Link>
              <Link className="button secondary large" to="/commerce-studio"><ShoppingBag size={17} /> 制作电商商品图</Link>
              <Link className="button secondary large" to="/content-studio"><LayoutTemplate size={17} /> 制作图文套图</Link>
            </div>
          </div>

          <div className="gateway-preview" aria-label="Relay 请求路径示意">
            <div className="gateway-flow">
              <div className="flow-node"><span><Code2 size={20} /></span><strong>你的应用</strong><small>发起 API 请求</small></div>
              <ChevronRight className="flow-arrow" size={20} />
              <div className="flow-node featured"><span><ShieldCheck size={20} /></span><strong>Relay Gateway</strong><small>认证 · 限流 · 计费</small></div>
              <ChevronRight className="flow-arrow" size={20} />
              <div className="flow-node"><span><BrainCircuit size={20} /></span><strong>OpenAI</strong><small>官方 API</small></div>
            </div>
            <div className="hero-code">
              <div><span>curl</span><button type="button" title="复制示例" onClick={() => navigator.clipboard.writeText(curlExample)}><Copy size={15} /></button></div>
              <pre><code>{curlExample}</code></pre>
            </div>
          </div>
        </section>

        <section className="landing-container public-token-stats" aria-label="平台 Token 用量统计">
          <article><span className="public-token-icon"><Activity size={20} /></span><div><small>累计处理 Token</small><strong>{stats ? formatNumber(stats.total_tokens) : '—'}</strong><p>所有用户已完成请求</p></div></article>
          <article><span className="public-token-icon"><History size={20} /></span><div><small>今日处理 Token</small><strong>{stats ? formatNumber(stats.today_tokens) : '—'}</strong><p>数据最多延迟 30 秒</p></div></article>
          <article><span className="public-token-icon"><CircleDollarSign size={20} /></span><div><small>官方价累计估算</small><strong>{stats ? formatUSD(stats.total_official_cost_microusd, 4) : '—'}</strong><p>OpenAI 标准 1× 基准价</p></div></article>
          <article><span className="public-token-icon"><UsersRound size={20} /></span><div><small>产生用量用户</small><strong>{stats ? formatNumber(stats.users_with_usage) : '—'}</strong><p>{stats ? `${formatNumber(stats.completed_requests_with_usage)} 次有效请求` : platformStats.isError ? '统计暂不可用' : '正在读取统计'}</p></div></article>
        </section>

        <section id="capabilities" className="landing-container capability-band">
          {capabilities.map(({ icon: Icon, title, text }) => <article key={title}><Icon size={27} /><div><h2>{title}</h2><p>{text}</p></div></article>)}
        </section>

        <section id="workflow" className="landing-section landing-container workflow-section">
          <div className="landing-section-heading"><h2>三步接入，快速开始</h2><p>从受邀注册到第一次 API 请求，全程在一个控制台完成。</p></div>
          <div className="workflow-line">
            {steps.map(({ number, icon: Icon, title, text }, index) => (
              <article key={number} className="workflow-step">
                <span className="step-number">{number}</span><div className="step-icon"><Icon size={25} /></div>
                <div><h3>{title}</h3><p>{text}</p></div>
                {index < steps.length - 1 && <ArrowRight className="step-arrow" size={20} />}
              </article>
            ))}
          </div>
        </section>

        <section id="security" className="landing-container trust-band">
          <article><LockKeyhole size={29} /><div><h2>上游密钥加密存储</h2><p>OpenAI Key 使用 AES-256-GCM 保存，终端用户无法读取明文。</p></div></article>
          <article><CircleDollarSign size={29} /><div><h2>整数美元账本</h2><p>金额以 microusd 整数记录，避免浮点误差并保留完整审计轨迹。</p></div></article>
          <article><ReceiptText size={29} /><div><h2>预留额度，实际用量结算</h2><p>请求前预占额度，收到上游 usage 后结算，并自动退回差额。</p></div></article>
        </section>

        <section id="changelog" className="landing-section landing-container changelog-section">
          <div className="landing-section-heading changelog-heading">
            <span className="changelog-heading-icon"><History size={20} /></span>
            <div><h2>更新日志</h2><p>持续完善客户端接入、计费可见性与图片创作体验。</p></div>
          </div>
          <div className="changelog-board">
            {releaseNotes.map((release, index) => (
              <article className={`changelog-entry${index === 0 ? ' latest' : ''}`} key={release.date}>
                <div className="changelog-meta">
                  <time dateTime={release.date}>{release.displayDate}</time>
                  <span>{release.category}</span>
                  {index === 0 ? <strong>最新</strong> : null}
                </div>
                <div className="changelog-content">
                  <h3>{release.title}</h3>
                  <p>{release.summary}</p>
                  <ul>{release.items.map((item) => <li key={item}>{item}</li>)}</ul>
                </div>
              </article>
            ))}
            <footer className="changelog-footer"><span>需要完整参数和示例？</span><Link to="/console/docs">查看接入文档 <ArrowRight size={15} /></Link></footer>
          </div>
        </section>

        <section className="landing-cta">
          <div className="landing-cta-copy">
            <h2>已有邀请码？创建你的 Relay 账户</h2>
            <p>注册后即可领取管理员分配的额度并创建独立 API 密钥。</p>
            {!user && <InvitationHelp className="landing-invitation-help" />}
          </div>
          <Link className="button primary large" to={user ? '/console' : '/register'}>{user ? '进入控制台' : '凭邀请码注册'} <ArrowRight size={17} /></Link>
        </section>
      </main>

      <PublicFooter />
    </div>
  )
}
