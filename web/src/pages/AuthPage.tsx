import { useState, type FormEvent } from 'react'
import { ArrowRight, KeyRound, ShieldCheck, Sparkles } from 'lucide-react'
import { Link, useSearchParams } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import type { User } from '../types'
import { ErrorNotice } from '../components/Feedback'
import { contactEmail, InvitationHelp, PolicyLinks } from '../components/PublicFooter'
import { ThemeToggle } from '../components/ThemeProvider'

export function AuthPage({ mode, onAuthenticated }: { mode: 'login' | 'register'; onAuthenticated: (user: User) => void }) {
  const [params]=useSearchParams()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    const form = new FormData(event.currentTarget)
    const body = mode === 'login'
      ? { email: form.get('email'), password: form.get('password') }
      : { invite_code: form.get('invite_code'), email: form.get('email'), name: form.get('name'), password: form.get('password') }
    try {
      const result = await apiFetch<{ user: User }>(`/api/auth/${mode}`, { method: 'POST', body: JSON.stringify(body) })
      onAuthenticated(result.user)
    } catch (reason) {
      setError(reason instanceof APIError ? reason.message : '请求失败，请稍后重试')
    } finally {
      setBusy(false)
    }
  }

  return (
    <main className="auth-layout">
      <section className="auth-story">
        <div className="auth-brand"><span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong></div>
        <div className="auth-story-copy">
          <span className="eyebrow"><Sparkles size={15} /> 邀请制 AI API 服务</span>
          <h1>一个密钥，可靠接入 OpenAI。</h1>
          <p>统一认证、余额控制和逐次计费，让团队把精力放在产品，而不是重复搭建 API 基础设施。</p>
          <ul>
            <li><KeyRound size={18} /><span><strong>虚拟密钥隔离</strong>上游官方密钥不会暴露给终端用户</span></li>
            <li><ShieldCheck size={18} /><span><strong>人工额度控制</strong>邀请制开放，管理员逐笔调整可审计</span></li>
          </ul>
        </div>
        <p className="auth-footnote">Responses API · Chat Completions · 流式响应</p>
      </section>
      <section className="auth-panel">
        <ThemeToggle className="auth-theme-toggle" compact />
        <form className="auth-form" onSubmit={submit}>
          <div className="auth-mobile-brand"><span className="brand-mark"><ShieldCheck size={19} /></span><strong>Relay</strong></div>
          <span className="eyebrow">{mode === 'login' ? '欢迎回来' : '仅限受邀用户'}</span>
          <h2>{mode === 'login' ? '登录控制台' : '创建你的账户'}</h2>
          <p>{mode === 'login' ? '使用管理员或受邀用户账户继续。' : '注册成功后自动核销邀请码，并生成默认 API 密钥。'}</p>
          {error && <ErrorNotice message={error} />}
          {mode === 'register' && (
            <>
              <label>邀请码<input name="invite_code" defaultValue={params.get('invite')||''} required autoComplete="one-time-code" placeholder="管理员邀请码 / 个人邀请码 / 公司邀请码" /></label>
              <p className="auth-invite-note">任选一种有效邀请码即可注册。使用个人邀请码将绑定邀请人，注册后不可更换；不会影响你的模型价格。</p>
              <InvitationHelp className="auth-invitation-help" />
              <label>用户名<input name="name" required minLength={2} maxLength={80} autoComplete="username" placeholder="请输入用户名" /></label>
            </>
          )}
          <label>邮箱<input name="email" type="email" required autoComplete="email" placeholder="name@company.com" /></label>
          <label>密码<input name="password" type="password" required minLength={12} autoComplete={mode === 'login' ? 'current-password' : 'new-password'} placeholder="至少 12 个字符" /></label>
          <button className="button primary auth-submit" type="submit" disabled={busy}>
            {busy ? '请稍候…' : mode === 'login' ? '登录' : '注册并登录'} <ArrowRight size={17} />
          </button>
          <Link className="text-button" to={mode === 'login' ? '/register' : '/login'} onClick={() => setError('')}>
            {mode === 'login' ? '已有邀请码？创建账户' : '已有账户？返回登录'}
          </Link>
          <Link className="auth-home-link" to="/">返回首页</Link>
          <div className="auth-policy-area">
            <PolicyLinks className="auth-policy-links" />
            <a href={`mailto:${contactEmail}`}>联系邮箱</a>
          </div>
        </form>
      </section>
    </main>
  )
}
