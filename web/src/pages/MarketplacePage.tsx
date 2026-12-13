import { useQuery } from '@tanstack/react-query'
import { OrdersPage } from './OrdersPage'
import { BriefPage } from './BriefPage'
import { useRef, useState, type FormEvent } from 'react'
import { Link, NavLink, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  ArrowRight, ArrowUpRight, BriefcaseBusiness, Check, ChevronRight, CircleHelp, Grid2X2,
  Code2, ClipboardList, Home, Images, Mail, MessageCircle, Search, ShoppingBag, Sparkles, Store,
  Utensils, X, ZoomIn,
} from 'lucide-react'
import { ThemeToggle } from '../components/ThemeProvider'
import { contactEmail, PublicFooter } from '../components/PublicFooter'
import {
  exampleURL, getIndustry, catalogue, industries, matchesService, price, showcases, type Service,
} from '../data/marketplace'
import './marketplace.css'

const icons = { food: Utensils, retail: ShoppingBag, store: Store, social: MessageCircle, business: BriefcaseBusiness }

function SearchBar({ initial = '' }: { initial?: string }) {
  const navigate = useNavigate()
  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const query = String(new FormData(event.currentTarget).get('q')).trim()
    navigate(query ? '/shop?q=' + encodeURIComponent(query) : '/shop')
  }
  return (
    <form className="market-search" role="search" onSubmit={search}>
      <Search aria-hidden size={21} />
      <input name="q" type="search" aria-label="搜索服务" placeholder="搜海报、商品图、文案" defaultValue={initial} maxLength={80} />
      <button className="market-action">搜索</button>
    </form>
  )
}

function Hero() {
  return (
    <section className="market-hero">
      <div>
        <h1>今天想给店里<span>做点什么？</span></h1>
        <p>做海报、修商品图、写文案，为小店和企业提供按需制作服务。</p>
        <SearchBar />
        <div className="market-hot">
          <span>热门搜索</span>
          {['开业海报', '外卖主图', '小红书', '招聘'].map(term =>
            <Link key={term} to={'/shop?q=' + term}>{term}</Link>)}
        </div>
      </div>
      <div className="market-posters" aria-hidden="true">
        <i /><i /><i />
        {['ad-flower', 'ad-coffee', 'ad-tea'].map(image => <img key={image} src={exampleURL(image)} alt="" />)}
      </div>
    </section>
  )
}

function ServiceCard({ item }: { item: Service }) {
  return (
    <Link className="market-card" to={'/product/' + item.id}>
      <div className="market-photo">
        <img loading="lazy" src={exampleURL(item.examples[0])} alt="" />
      </div>
      <div className="market-info">
        <h3>{item.name}</h3>
        <p>{item.delivery}</p>
        <div className="market-value"><b><small>¥</small>{(item.priceFen / 100).toFixed(2)}</b><span>查看详情 <ChevronRight size={15} /></span></div>
      </div>
    </Link>
  )
}

function Catalogue({ home, services }: { home: boolean; services: Service[] }) {
  const { id } = useParams()
  const [params] = useSearchParams()
  const query = params.get('q')?.trim() ?? ''
  const industry = getIndustry(id)
  if (id && !industry) return <Unavailable />
  const path = (category?: string) => (category ? '/industry/' + category : '/shop') + (query ? '?q=' + encodeURIComponent(query) : '')
  const matches = services.filter(item => (!industry || item.industry === id) && matchesService(item, query))
  return (
    <>
      {home ? <Hero /> : <div className="market-catalog-head">
        <h1>{query ? '搜索结果' : industry || '全部服务'}</h1>
        <SearchBar initial={query} key={query} />
      </div>}
      <section aria-label="服务目录">
        {home && <div className="market-heading">
          <h2>精选服务</h2><Link to="/shop">全部服务 <ArrowRight size={16} /></Link>
        </div>}
        <div className="market-filter">
          <nav aria-label="行业分类">
            <Link to={path()} aria-current={!industry ? 'page' : undefined}><Grid2X2 />全部</Link>
            {Object.entries(industries).map(([key, name]) => {
              const Icon = icons[key as keyof typeof icons]
              return <Link key={key} to={path(key)} aria-current={id === key ? 'page' : undefined}><Icon />{name}</Link>
            })}
          </nav>
          <small>微信支付 · 按份计价</small>
        </div>
        {query && <div className="market-query" role="status">“{query}” · {matches.length} 项服务 <Link to={industry ? '/industry/' + id : '/shop'}>清除搜索 <X size={14} /></Link></div>}
        {matches.length ? <div className="market-grid">
          {(home ? matches.slice(0, 8) : matches).map(item => <ServiceCard key={item.id} item={item} />)}
        </div> : <section className="market-empty"><Search size={30} /><h2>没有找到匹配的服务</h2><p>可以试试“海报”“商品图”或“文案”。</p><Link className="market-action" to="/shop">查看全部服务</Link></section>}
        {home && <div className="market-all"><Link className="market-outline" to="/shop">浏览全部 {services.length} 项服务 <ArrowRight size={16} /></Link></div>}
      </section>
    </>
  )
}

function Comparison({ item, service, detail = false }: { item: typeof showcases[number]; service: Service; detail?: boolean }) {
  const [split, setSplit] = useState(32)
  const src = exampleURL(service.examples[0])
  return (
    <article className="market-case">
      <div className="market-compare">
        <img src={src} alt={item.title + '素材'} loading="lazy" />
        <div className={'market-design ' + item.tone} style={{ clipPath: 'inset(0 0 0 ' + split + '%)' }}>
          <strong>{item.heading}</strong><span>{item.caption}</span>
        </div>
        <span className="market-divider" hidden={split === 0 || split === 100} style={{ left: split + '%' }}></span>
        <input aria-label={item.title + '素材和排版对比'} type="range" min="0" max="100" value={split} onChange={e => setSplit(Number(e.target.value))} />
      </div>
      <div className="market-case-label"><button onClick={() => setSplit(100)}>看原图</button><button onClick={() => setSplit(0)}>看排版</button></div>
      {!detail && <Link to={'/product/' + service.id}>{item.title}<ArrowUpRight size={18} /></Link>}
    </article>
  )
}

function Cases({ services, home = false }: { services: Service[]; home?: boolean }) {
  const available = showcases.flatMap(item => {
    const service = services.find(s => s.id === item.product)
    return service ? [<Comparison key={item.product} service={service} item={item} />] : []
  })
  if (!available.length) return home ? null : <section className="market-empty">暂无制作案例</section>
  return (
    <section className="market-cases">
      <div className="market-heading">
        {home ? <h2>制作案例</h2> : <h1>制作案例</h1>}
        {home && <Link to="/cases">全部案例 <ArrowRight size={16} /></Link>}
      </div>
      <p>拖动滑块，对比素材和排版示例。内容仅供参考。</p>
      <div className="market-case-grid">{home ? available.slice(0, 2) : available}</div>
    </section>
  )
}

function Unavailable() {
  return <section className="market-empty"><CircleHelp size={30} /><h1>未找到该服务或分类</h1><Link className="market-action" to="/shop">返回全部服务</Link></section>
}

function ServiceDetail({ item, services }: { item: Service; services: Service[] }) {
  const [image, setImage] = useState(item.examples[0])
  const contact = useRef<HTMLDialogElement>(null)
  const preview = useRef<HTMLDialogElement>(null)
  const email = 'mailto:' + contactEmail + '?subject=' + encodeURIComponent('咨询制作 · ' + item.name)
    + '&body=' + encodeURIComponent('你好，我想咨询「' + item.name + '」。请确认报价和制作时间。\n' + window.location.href)
  const related = services.filter(other => other.id !== item.id && other.industry === item.industry)
  const showcase = showcases.find(example => example.product === item.id)
  return (
    <>
      <nav className="market-crumbs" aria-label="面包屑">
        <Link to="/shop">全部服务</Link><ChevronRight size={15} /><Link to={'/industry/' + item.industry}>{industries[item.industry]}</Link><ChevronRight size={15} />{item.name}
      </nav>
      <article className="market-detail">
        <div>
          <button type="button" className="market-preview" onClick={() => preview.current?.showModal()} aria-label="放大素材示例">
            <img src={exampleURL(image)} alt={item.name + '素材示例'} /><span>素材示例 <ZoomIn size={16} /></span>
          </button>
          {item.examples.length > 1 && <div className="market-thumbs">{item.examples.map((example, index) =>
            <button key={example} aria-label={'查看素材 ' + (index + 1)} aria-pressed={example === image} onClick={() => setImage(example)}>
              <img src={exampleURL(example)} alt="" />
            </button>)}</div>}
        </div>
        <div className="market-brief">
          <h1>{item.name}</h1>
          <p>{item.description}</p>
          <div className="market-rate"><span>售价</span><b>{price(item)}</b> / 份</div>
          <h2>交付内容</h2>
          <p>{item.delivery}</p>
          <h2>请准备</h2>
          <ul>{item.materials.map(material => <li key={material}><Check size={17} />{material}</li>)}</ul>
          <div className="market-buttons">
            <Link className="market-action" to={'/create/' + item.id}>填写制作需求 <ArrowRight size={17} /></Link>
            <button className="market-outline" onClick={() => contact.current?.showModal()}><MessageCircle size={18} />咨询制作</button>
            {item.studio && <Link className="market-outline" to={item.studio}>自己动手做 <ArrowUpRight size={16} /></Link>}
          </div>
          <small>下单后微信扫码付款，商家确认到账后由 AI 制作，完成后在线取件。{item.studio && '自助工具中的 AI 生图需另备图片 Key。'}</small>
        </div>
      </article>
      {item.id === 'company-profile' && <section className="market-copy">
        <h2>文案示例 · 微信短版</h2>
        <p>你好，我们是云帆空间设计，专做社区小店的空间改造。从门头到货架，我们会根据店铺面积、客流和预算安排布局。如果你正准备开店，欢迎发张平面图来聊聊。</p>
      </section>}
      {showcase && <section className="market-single-case"><h2>排版示例</h2><Comparison item={showcase} service={item} detail /></section>}
      {related.length > 0 && <section><div className="market-heading"><h2>同类服务</h2></div><div className="market-grid">{related.map(other => <ServiceCard key={other.id} item={other} />)}</div></section>}
      <dialog className="market-dialog" ref={contact} aria-label="咨询制作">
        <div className="market-between"><h2>咨询制作</h2><button aria-label="关闭" onClick={() => contact.current?.close()}><X size={20} /></button></div>
        <p>微信扫码添加「有招AI」，备注“{item.name}”，或发邮件咨询。</p>
        <a href="/wechat-contact-qr.png" target="_blank" rel="noreferrer"><img width="190" src="/wechat-contact-qr-code.png" alt="微信二维码，查看大图" /></a>
        <a className="market-outline" href={email}><Mail size={16} />邮件咨询</a>
      </dialog>
      <dialog className="market-dialog large" ref={preview} aria-label="素材大图">
        <div className="market-between">素材示例<button aria-label="关闭" onClick={() => preview.current?.close()}><X size={20} /></button></div>
        <img src={exampleURL(image)} alt={item.name + '素材大图'} />
      </dialog>
    </>
  )
}

export function MarketplacePage({ signedIn }: { signedIn: boolean }) {
  const location = useLocation()
  const { id } = useParams()
  const part = location.pathname.split('/')[1].toLowerCase()
  const query = useQuery({ ...catalogue, enabled: part !== 'orders' })
  const services = query.data ?? []
  const service = services.find(s => s.id === id)
  return (
    <div className="market">
      <header className="market-top">
        <div className="market-wrap">
          <Link className="market-brand" to="/"><img width="46" height="44" alt="" src="/saturn.svg" />小土星<span>AI 超市</span></Link>
          <nav aria-label="商城导航">
            <NavLink to="/"><Home />首页</NavLink>
            <NavLink to="/shop" className={({ isActive }) => isActive || part === 'industry' || part === 'product' || part === 'create' ? 'active' : ''}><Grid2X2 />全部服务</NavLink>
            <NavLink to="/cases"><Images />制作案例</NavLink>
            <NavLink to="/orders"><ClipboardList />我的订单</NavLink>
            <Link to="/developer"><Code2 />开发者服务<ArrowUpRight size={14} /></Link>
          </nav>
          <div className="market-account"><ThemeToggle compact /><Link className="market-action" to={signedIn ? '/console' : '/login'}>{signedIn ? '进入控制台' : '控制台登录'}<ArrowRight size={16} /></Link></div>
        </div>
      </header>
      <main className="market-wrap">
        {part === 'orders' ? <OrdersPage signedIn={signedIn} /> : query.isPending ? <section className="market-empty">正在加载服务…</section>
          : query.isError && !query.data ? <section className="market-empty"><h2>暂时无法加载服务</h2><button className="market-action" onClick={() => query.refetch()}>重新加载</button></section>
          : part === 'create' ? (service ? <BriefPage signedIn={signedIn} key={service.id} service={service} /> : <Unavailable />)
          : part === 'product' ? (service ? <ServiceDetail key={service.version} item={service} services={services} /> : <Unavailable />)
          : part === 'cases' ? <Cases services={services} /> : <Catalogue services={services} home={!part} />}
        {!part && query.data && <>
          <Cases home services={services} />
          <div className="market-update" id="changelog"><Sparkles size={18} /><span>2026.12.13 · 支持微信扫码付款与自动交付，图片接口新增 GPT Image 2.5</span><Link to="/developer#changelog">更新日志 <ArrowRight size={15} /></Link></div>
        </>}
      </main>
      <PublicFooter marketplace />
    </div>
  )
}
