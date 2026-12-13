import {
  Activity,
  Store,
  ClipboardList,
  Ban,
  BookOpenText,
  ChevronRight,
  CircleDollarSign,
  Gauge,
  KeyRound,
  ImageIcon,
  ListChecks,
  LogOut,
  Menu,
  RadioTower,
  BadgePercent,
  ScrollText,
  ServerCog,
  ShieldCheck,
  UsersRound,
  Building2,
  X,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { NavLink, useLocation } from 'react-router-dom'
import type { User } from '../types'
import { ThemeToggle } from './ThemeProvider'

type ShellProps = {
  user: User
  children: ReactNode
  onLogout: () => void
}

const userItems = [
  { to: '/console', label: '控制台概览', icon: Gauge },
  { to: '/orders', label: '我的订单', icon: ClipboardList },
  { to: '/console/keys', label: 'API 密钥', icon: KeyRound },
  { to: '/console/usage', label: '用量明细', icon: Activity },
  { to: '/console/pricing', label: '计费倍率', icon: BadgePercent },
  { to: '/console/docs', label: '接入文档', icon: BookOpenText },
  { to: '/console/password', label: '修改密码', icon: ShieldCheck },
]

const adminItems = [
  { to: '/console/admin/products', label: '商品管理', icon: Store },
  { to: '/console/admin/briefs', label: '订单与需求', icon: ClipboardList },
  { to: '/console/admin/organizations', label: '公司管理', icon: Building2 },
  { to: '/console/admin/users', label: '用户与邀请', icon: UsersRound },
  { to: '/console/admin/referrals', label: '邀请与充值', icon: CircleDollarSign },
  { to: '/console/admin/openai', label: 'OpenAI 渠道', icon: RadioTower },
  { to: '/console/admin/prices', label: '模型价格', icon: CircleDollarSign },
  { to: '/console/admin/image-keys', label: '图片售卖 Key', icon: ImageIcon },
  { to: '/console/admin/call-logs', label: '调用日志', icon: ListChecks },
  { to: '/console/admin/system', label: '系统监控', icon: ServerCog },
  { to: '/console/admin/audit', label: '审计记录', icon: ScrollText },
]

function NavItem({ to, label, icon: Icon, onClick }: (typeof userItems)[number] & { onClick?: () => void }) {
  return (
    <NavLink to={to} end={to === '/console'} onClick={onClick} className={({ isActive }) => `nav-item${isActive ? ' active' : ''}`}>
      <span className="nav-icon"><Icon size={19} strokeWidth={1.9} /></span>
      <span>{label}</span>
      <ChevronRight className="nav-arrow" size={17} />
    </NavLink>
  )
}

export function Shell({ user, children, onLogout }: ShellProps) {
  const [mobileOpen, setMobileOpen] = useState(false)
  const location = useLocation()

  const sidebar = (
    <aside className={`sidebar${mobileOpen ? ' mobile-open' : ''}`}>
      <div className="brand-row">
        <div className="brand-mark"><ShieldCheck size={23} strokeWidth={2} /></div>
        <div><strong>Relay</strong><span>AI API Gateway</span></div>
        <button className="mobile-close" type="button" onClick={() => setMobileOpen(false)} title="关闭导航"><X size={20} /></button>
      </div>
      <nav aria-label="主要导航">
        <section className="nav-section" aria-labelledby="workspace-navigation">
          <span className="nav-label" id="workspace-navigation">工作台</span>
          <div className="nav-list">
            {userItems.map((item) => <NavItem key={item.to} {...item} onClick={() => setMobileOpen(false)} />)}
            {user.role==='user'&&!user.organization&&<NavItem to="/console/referrals" label="邀请好友" icon={UsersRound} onClick={()=>setMobileOpen(false)}/>}
          </div>
        </section>
        {user.role === 'admin' && (
          <section className="nav-section" aria-labelledby="admin-navigation">
            <span className="nav-label" id="admin-navigation">平台超级管理</span>
            <div className="nav-list">
              {adminItems.map((item) => <NavItem key={item.to} {...item} onClick={() => setMobileOpen(false)} />)}
            </div>
          </section>
        )}
        {user.organization?.role==='admin'?<section className="nav-section"><span className="nav-label">公司管理</span><div className="nav-list"><NavItem to="/console/organization/summary" label="公司工作台" icon={Building2} onClick={()=>setMobileOpen(false)}/></div></section>:null}
      </nav>
      <ThemeToggle className="sidebar-theme-toggle" />
      <div className="sidebar-profile">
        <div className="avatar">{user.name.slice(0, 1).toUpperCase()}</div>
        <div className="profile-copy"><strong>{user.name}</strong><span>{user.email}</span></div>
        <button className="profile-logout" type="button" onClick={onLogout} title="退出登录"><LogOut size={17} /></button>
      </div>
    </aside>
  )

  return (
    <div className="app-shell">
      {sidebar}
      {mobileOpen && <button className="sidebar-scrim" type="button" aria-label="关闭导航" onClick={() => setMobileOpen(false)} />}
      <main className="main-content" key={location.pathname}>
        <header className="mobile-header">
          <button className="mobile-menu" type="button" onClick={() => setMobileOpen(true)}><Menu size={22} /> 导航</button>
          <div className="mobile-brand"><span className="brand-mark"><ShieldCheck size={20} /></span><span><strong>Relay</strong><small>AI API Gateway</small></span></div>
          <div className="mobile-header-actions">
            <ThemeToggle compact />
            <span className="mobile-avatar" aria-hidden="true">{user.name.slice(0, 1).toUpperCase()}</span>
          </div>
        </header>
        {user.status === 'disabled' ? (
          <div className="account-disabled-banner" role="alert">
            <Ban size={19} />
            <div><strong>你已被禁用</strong><span>当前账号仍可登录和查看控制台，但所有 API Key 已暂停调用；请联系管理员恢复。</span></div>
          </div>
        ) : null}
        {user.organization?<div className="enterprise-identity" role="status"><Building2 size={18}/><div><strong>{user.organization.organization_name} · {user.organization.role==='admin'?'公司管理员':'公司员工'}</strong><span>{user.organization.status!=='active'||user.organization.organization_status!=='active'?'你已被禁用：公司或员工账号已停用，不能发起新的 API 请求。':'使用公司共享余额；个人可用限额受公司余额和管理员设置共同限制。'}</span></div></div>:null}
        {children}
      </main>
    </div>
  )
}
