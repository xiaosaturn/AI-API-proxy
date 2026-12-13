import { Link } from 'react-router-dom'
import { ThemeToggle } from '../components/ThemeProvider'

export function NotFoundPage() {
  return <div className="not-found"><ThemeToggle className="not-found-theme-toggle" compact /><span>404</span><h1>页面不存在</h1><p>请检查访问地址，或返回首页。</p><Link className="button primary" to="/">返回首页</Link></div>
}
