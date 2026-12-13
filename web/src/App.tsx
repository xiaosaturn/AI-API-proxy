import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { lazy, Suspense, useEffect } from 'react'
import { Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { apiFetch } from './api/client'
import { Loading } from './components/Feedback'
import { Shell } from './components/Shell'
import { AuthPage } from './pages/AuthPage'
import { DashboardPage } from './pages/DashboardPage'
import { KeysPage } from './pages/KeysPage'
import { LandingPage } from './pages/LandingPage'
import { MarketplacePage } from './pages/MarketplacePage'
import { catalogue, getIndustry } from './data/marketplace'
import { LegalPage } from './pages/LegalPage'
import { NotFoundPage } from './pages/NotFoundPage'
import { PricingPage } from './pages/PricingPage'
import { UsagePage } from './pages/UsagePage'
import type { User } from './types'

const ImageGeneratorPage = lazy(() => import('./pages/ImageGeneratorPage').then(m => ({ default: m.ImageGeneratorPage })))
const DocsPage = lazy(() => import('./pages/DocsPage').then(m => ({ default: m.DocsPage })))
const AdminMarketplacePage = lazy(() => import('./pages/AdminMarketplacePage'))
const AdminPricesPage = lazy(() => import('./pages/AdminPricesPage').then(m => ({ default: m.AdminPricesPage })))
const AdminUsersPage = lazy(() => import('./pages/AdminUsersPage').then(m => ({ default: m.AdminUsersPage })))
const AdminImageKeysPage = lazy(() => import('./pages/AdminImageKeysPage').then(m => ({ default: m.AdminImageKeysPage })))
const AdminSystemPage = lazy(() => import('./pages/AdminSystemPage').then(m => ({ default: m.AdminSystemPage })))
const AdminOpenAIPage = lazy(() => import('./pages/AdminOpenAIPage').then(m => ({ default: m.AdminOpenAIPage })))
const AdminAuditPage = lazy(() => import('./pages/AdminAuditPage').then(m => ({ default: m.AdminAuditPage })))
const AdminCallLogsPage = lazy(() => import('./pages/AdminCallLogsPage').then(m => ({ default: m.AdminCallLogsPage })))
const ContentStudioPage = lazy(() => import('./pages/ContentStudioPage').then((module) => ({ default: module.ContentStudioPage })))
const CommerceStudioPage = lazy(() => import('./pages/CommerceStudioPage').then((module) => ({ default: module.CommerceStudioPage })))
const OrganizationsPage = lazy(() => import('./pages/OrganizationsPage').then(m=>({default:m.OrganizationsPage})))
const OrganizationWorkspace = lazy(() => import('./pages/OrganizationsPage').then(m=>({default:m.OrganizationWorkspace})))
const ChangePasswordPage = lazy(() => import('./pages/OrganizationsPage').then(m=>({default:m.ChangePasswordPage})))
const ReferralsPage = lazy(() => import('./pages/ReferralsPage').then(m=>({default:m.ReferralsPage})))

type MeResult = { user: User }

const marketRoutes = ['/', '/shop', '/industry/:id', '/product/:id', '/create/:id', '/orders', '/orders/:id', '/cases']
const pageTitles: Record<string, string> = {
  '/developer': '开发者服务',
  '/generate': '在线生图',
  '/commerce-studio': '电商做图',
  '/content-studio': '图文创作',
  '/terms': '服务条款',
  '/privacy': '隐私政策',
  '/refund-policy': '退款与售后说明',
  '/login': '登录',
  '/register': '注册',
  '/console': '控制台概览',
  '/console/keys': 'API 密钥',
  '/console/usage': '用量明细',
  '/console/pricing': '计费倍率',
  '/console/docs': '接入文档',
  '/console/admin/products': '商品管理',
  '/console/admin/briefs': '订单与需求',
  '/console/admin/users': '用户与邀请',
  '/console/admin/openai': 'OpenAI 渠道',
  '/console/admin/prices': '模型价格',
  '/console/admin/image-keys': '一次性图片 Key',
  '/console/admin/call-logs': '调用日志',
  '/console/admin/audit': '审计记录',
  '/console/admin/system': '系统监控',
  '/console/admin/organizations': '公司管理',
  '/console/password': '修改密码',
  '/console/referrals': '邀请好友',
  '/console/admin/referrals': '邀请与充值',
}

export default function App() {
  const client = useQueryClient()
  const me = useQuery({ queryKey: ['me'], queryFn: () => apiFetch<MeResult>('/api/me'), retry: false })
  const user = me.data?.user
  const { pathname, hash } = useLocation()
  const logout = useMutation({
    mutationFn: () => apiFetch<void>('/api/auth/logout', { method: 'POST' }),
    onSettled: () => {
      client.clear()
      void client.invalidateQueries({ queryKey: ['me'] })
    },
  })
  const authenticated = (nextUser: User) => client.setQueryData<MeResult>(['me'], { user: nextUser })

  // Keep bookmarked Relay sections reachable after moving the landing page.
  if (pathname === '/' && ['#capabilities', '#workflow', '#security'].includes(hash)) {
    return <Navigate to={'/developer' + hash} replace />
  }

  return (
    <>
      <PageMetadata />
      <ScrollToTop />
      <Routes>
        {marketRoutes.map(path => <Route key={path} path={path} element={me.isPending && (path.startsWith('/create') || path.startsWith('/orders')) ? <AuthLoading /> : <MarketplacePage signedIn={!!user} />} />)}
        <Route path="/developer" element={<LandingPage user={user} />} />
        <Route path="/generate" element={<Suspense fallback={<AuthLoading />}><ImageGeneratorPage /></Suspense>} />
        <Route path="/commerce-studio" element={<Suspense fallback={<AuthLoading />}><CommerceStudioPage /></Suspense>} />
        <Route path="/content-studio" element={<Suspense fallback={<AuthLoading />}><ContentStudioPage /></Suspense>} />
        <Route path="/terms" element={<LegalPage kind="terms" />} />
        <Route path="/privacy" element={<LegalPage kind="privacy" />} />
        <Route path="/refund-policy" element={<LegalPage kind="refund" />} />
        <Route path="/login" element={me.isPending ? <AuthLoading /> : user ? <Navigate to="/console" replace /> : <AuthPage mode="login" onAuthenticated={authenticated} />} />
        <Route path="/register" element={me.isPending ? <AuthLoading /> : user ? <Navigate to="/console" replace /> : <AuthPage mode="register" onAuthenticated={authenticated} />} />
        <Route path="/console/*" element={me.isPending ? <AuthLoading /> : user ? <Suspense fallback={<AuthLoading />}><ConsoleRoutes user={user} onLogout={() => logout.mutate()} /></Suspense> : <Navigate to="/login" replace />} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </>
  )
}

function PageMetadata() {
  const { pathname } = useLocation()
  const { data } = useQuery({ ...catalogue, enabled: /^\/(product|create)\//i.test(pathname), staleTime: 15000 })
  useEffect(() => {
    const normalizedPath = pathname.length > 1 ? pathname.replace(/\/$/, '') : pathname
    const [, section, id] = normalizedPath.toLowerCase().split('/')
    const service = data?.find(item => item.id === id)
    const marketTitle = section === 'product' ? service?.name ?? (data ? '服务未找到' : '商品详情')
      : section === 'orders' ? (id ? '订单与取件' : '我的订单')
      : section === 'create' ? '填写制作需求' + (service ? ' · ' + service.name : '')
      : section === 'industry' ? getIndustry(id) ?? '分类未找到'
      : section === 'shop' ? '全部服务' : section === 'cases' ? '制作案例' : ''
    const market = normalizedPath === '/' || !!marketTitle
    document.title = market
      ? marketTitle ? marketTitle + ' · 小土星 AI 超市' : '小土星 AI 超市 · 商户与企业服务'
      : `${normalizedPath.startsWith('/console/admin/organizations/') ? '公司详情' : normalizedPath.startsWith('/console/organization') ? '公司工作台' : pageTitles[normalizedPath] ?? '页面未找到'} · Relay`
    document.querySelector('link[rel="icon"]')?.setAttribute('href', market ? '/saturn.svg' : '/favicon.svg')
    document.querySelector('meta[name="description"]')?.setAttribute('content', market
      ? (section === 'product' && service?.description) || '小土星 AI 超市，为门店与企业提供餐饮美图、电商主图、促销海报与图文服务。'
      : 'Relay API 接入与管理控制台')
  }, [pathname, data])
  return null
}

function ScrollToTop() {
  const { pathname, hash } = useLocation()
  useEffect(() => {
    const target = hash && document.getElementById(hash.slice(1))
    if (target) target.scrollIntoView()
    else window.scrollTo({ top: 0, left: 0, behavior: 'auto' })
  }, [pathname, hash])
  return null
}

function AuthLoading() {
  return <div className="boot-screen"><Loading label="正在连接 Relay" /></div>
}

function ConsoleRoutes({ user, onLogout }: { user: User; onLogout: () => void }) {
  const client=useQueryClient()
  const passwordChanged=()=>{client.setQueryData(['me'],{user:null});client.removeQueries({predicate:q=>q.queryKey[0]!=='me'})}
  const enterpriseAdmin=user.status==='active'&&user.organization?.role==='admin'&&user.organization.status==='active'&&user.organization.organization_status==='active'
  if(user.must_change_password)return <Shell user={user} onLogout={onLogout}><Suspense fallback={<AuthLoading/>}><ChangePasswordPage onLogout={passwordChanged}/></Suspense></Shell>
  return (
    <Shell user={user} onLogout={onLogout}>
      <Routes>
        <Route index element={enterpriseAdmin?<Navigate to="/console/organization/summary" replace/>:<DashboardPage isAdmin={user.role === 'admin'} enterprise={!!user.organization} />} />
        <Route path="password" element={<Suspense fallback={<AuthLoading/>}><ChangePasswordPage onLogout={passwordChanged}/></Suspense>}/>
        <Route path="organization/:section?" element={enterpriseAdmin?<Suspense fallback={<AuthLoading/>}><OrganizationWorkspace user={user}/></Suspense>:<Navigate to="/console" replace/>}/>
        <Route path="admin/organizations" element={user.role==='admin'?<Suspense fallback={<AuthLoading/>}><OrganizationsPage/></Suspense>:<Navigate to="/console" replace/>}/>
        <Route path="admin/organizations/:organizationID/:section?" element={user.role==='admin'?<Suspense fallback={<AuthLoading/>}><OrganizationWorkspace user={user}/></Suspense>:<Navigate to="/console" replace/>}/>
        <Route path="keys" element={<KeysPage />} />
        <Route path="usage" element={<UsagePage isAdmin={user.role === 'admin'} />} />
        <Route path="pricing" element={<PricingPage />} />
        <Route path="referrals" element={user.role==='user'&&!user.organization?<Suspense fallback={<AuthLoading/>}><ReferralsPage/></Suspense>:<Navigate to="/console" replace/>}/>
        <Route path="admin/referrals" element={user.role==='admin'?<Suspense fallback={<AuthLoading/>}><ReferralsPage admin/></Suspense>:<Navigate to="/console" replace/>}/>
        <Route path="docs" element={<DocsPage />} />
        <Route path="admin/products" element={user.role === 'admin' ? <AdminMarketplacePage /> : <Navigate to="/console" replace />} />
        <Route path="admin/briefs" element={user.role === 'admin' ? <AdminMarketplacePage briefs /> : <Navigate to="/console" replace />} />
        <Route path="admin/users" element={user.role === 'admin' ? <AdminUsersPage /> : <Navigate to="/console" replace />} />
        <Route path="admin/openai" element={user.role === 'admin' ? <AdminOpenAIPage /> : <Navigate to="/console" replace />} />
        <Route path="admin/prices" element={user.role === 'admin' ? <AdminPricesPage /> : <Navigate to="/console" replace />} />
		<Route path="admin/image-keys" element={user.role === 'admin' ? <AdminImageKeysPage /> : <Navigate to="/console" replace />} />
		<Route path="admin/call-logs" element={user.role === 'admin' ? <AdminCallLogsPage /> : <Navigate to="/console" replace />} />
		<Route path="admin/audit" element={user.role === 'admin' ? <AdminAuditPage /> : <Navigate to="/console" replace />} />
		<Route path="admin/system" element={user.role === 'admin' ? <AdminSystemPage /> : <Navigate to="/console" replace />} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </Shell>
  )
}
