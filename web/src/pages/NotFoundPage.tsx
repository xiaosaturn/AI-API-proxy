import { Link } from 'react-router-dom'
import { ThemeToggle } from '../components/ThemeProvider'

export function NotFoundPage() {
  return <div className="not-found"><ThemeToggle className="not-found-theme-toggle" compact /><span>404</span><h1>页面不存在</h1><p>这个地址不在当前控制台中。</p><Link className="button primary" to="/">返回控制台</Link></div>
}
