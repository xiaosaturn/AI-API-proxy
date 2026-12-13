import { Mail, MessageCircle, QrCode, ShieldCheck } from 'lucide-react'
import { Link } from 'react-router-dom'

export const operatorName = '个人运营'
export const contactEmail = 'mpcexiao@gmail.com'

export function PolicyLinks({ className = '' }: { className?: string }) {
  return (
    <nav className={className} aria-label="协议与政策">
      <Link to="/terms">服务条款</Link>
      <Link to="/privacy">隐私政策</Link>
      <Link to="/refund-policy">退款与售后说明</Link>
    </nav>
  )
}

export function InvitationHelp({ className = '' }: { className?: string }) {
  const mailSubject = encodeURIComponent('申请 Relay 邀请码')
  const mailBody = encodeURIComponent('你好，我想申请 Relay 邀请码。')

  return (
    <aside className={`invitation-help ${className}`.trim()} aria-label="如何获取邀请码">
      <div className="invitation-help-copy">
        <strong>还没有邀请码？</strong>
        <span>添加微信申请，或发送邮件至 {contactEmail}。</span>
      </div>
      <div className="invitation-help-actions">
        <a href="/wechat-contact-qr.png" target="_blank" rel="noreferrer">
          <QrCode size={15} /> 查看微信二维码
        </a>
        <a href={`mailto:${contactEmail}?subject=${mailSubject}&body=${mailBody}`}>
          <Mail size={15} /> 邮件申请
        </a>
      </div>
    </aside>
  )
}

export function PublicFooter({ marketplace = false }: { marketplace?: boolean }) {
  return (
    <footer className="public-footer">
      <div className="public-footer-container public-footer-main">
        <div className="public-footer-brand">
          {marketplace ? <>
            <Link className="landing-brand" to="/"><img width="40" height="38" src="/saturn.svg" alt="" />小土星 AI 超市</Link>
            <p>为门店和企业制作商品图、营销海报与宣传文案。</p>
            <Link className="market-dev" to="/developer">Relay 开发者服务</Link>
          </> : <>
            <Link className="landing-brand" to="/developer" aria-label="Relay 开发者服务">
              <span className="brand-mark"><ShieldCheck size={18} /></span><strong>Relay</strong>
            </Link>
            <p>面向受邀用户和图片服务客户的 AI API 接入平台，提供统一鉴权、额度管理和用量结算。</p>
          </>}
        </div>
        <div className="public-footer-group">
          <strong>协议与政策</strong>
          <PolicyLinks />
        </div>
        <div className="public-footer-group public-footer-contact">
          <strong>联系我们</strong>
          <span>{operatorName}</span>
          <a href={`mailto:${contactEmail}`}><Mail size={14} /> {contactEmail}</a>
          <div className="public-account-card" aria-label="微信公众号：有招AI">
            <span className="public-account-icon"><MessageCircle size={19} /></span>
            <span><small>微信公众号</small><strong>有招AI</strong><em>微信内搜索“有招AI”关注</em></span>
          </div>
          <a className="wechat-contact-card" href="/wechat-contact-qr.png" target="_blank" rel="noreferrer" aria-label="查看有招AI微信二维码原图">
            <img src="/wechat-contact-qr-code.png" width="700" height="700" alt="有招AI微信二维码" loading="lazy" />
            <span><strong>微信联系</strong><small>扫码添加好友<br />点击查看大图</small></span>
          </a>
        </div>
      </div>
      <div className="public-footer-bottom">
        <div className="public-footer-container">
          <span>© 2026 {marketplace ? '小土星 AI 超市' : 'Relay'}</span>
          <span>{operatorName}</span>
        </div>
      </div>
    </footer>
  )
}
