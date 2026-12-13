import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Copy, ExternalLink, Plus, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch } from '../api/client'
import { ErrorNotice, Loading } from '../components/Feedback'
import { catalogue, exampleURL, industries, matchesService, price, type Product, type Service } from '../data/marketplace'
import { formatDateTime } from '../lib/format'
import { stages, type Stage } from '../data/orders'
import { ReceiverSettings } from './OrderPayment'
import { OrderPanel } from './OrdersPage'
import { ProductEditor } from './ProductEditor'
import './adminMarketplace.css'

const fresh: Product = {
  id: '', name: '', industry: 'store', published: false, version: 0, priority: 150, priceFen: 990,
  description: '', delivery: '', materials: [], keywords: '', examples: [],
  fields: [{ key: 'request', label: '制作要求', type: 'textarea', required: true }],
  production: { textModel: 'gpt-5.6-sol', imageModel: 'gpt-image-2', quality: 'medium', images: [] },
  template: '制作任务：{{product_name}}\n交付内容：{{delivery}}\n客户要求：{{request}}',
}
const productsKey = ['admin-products']
const briefsKey = ['admin-briefs']

function Products() {
  const client = useQueryClient()
  const [editing, edit] = useState<Product>()
  const [query, search] = useState('')
  const [status, filter] = useState('all')
  const [notice, notify] = useState('')
  const list = useQuery({ queryKey: productsKey, queryFn: () => apiFetch<Product[]>('/api/admin/products') })
  const products = list.data ?? []
  const save = useMutation({
    mutationFn: (product: Product) => apiFetch<Product>('/api/admin/products' + (product.version ? '/' + product.id : ''), {
      method: product.version ? 'PUT' : 'POST', body: JSON.stringify(product),
    }),
    onSuccess: async product => {
      await Promise.all([client.invalidateQueries({ queryKey: productsKey }), client.invalidateQueries({ queryKey: catalogue.queryKey })])
      notify('已保存「' + product.name + '」 · ' + (product.published ? '已上架' : '已下架'))
      if (editing) { edit(undefined); window.scrollTo(0, 0) }
    },
  })
  const remove = useMutation({
    mutationFn: (product: Product) => apiFetch<void>('/api/admin/products/' + product.id + '?version=' + product.version, { method: 'DELETE' }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: productsKey })
      notify('已删除下架商品，已提交的需求不受影响')
    },
  })
  function open(item?: Product) {
    remove.reset()
    edit(item)
    save.reset()
    notify('')
    window.scrollTo(0, 0)
  }
  const visible = products.filter(p => (status === 'all' || p.published === (status === 'published')) && (matchesService(p, query) || p.id.includes(query.trim())))
  if (editing) return <ProductEditor initial={editing} products={products} onSave={product => save.mutate(product)}
    saving={save.isPending} close={() => open()} error={save.error?.message} />
  return <>
    <header className="page-heading action-heading">
      <div><span className="eyebrow">AI 超市</span><h1>商品管理</h1><p>已上架 {products.filter(p => p.published).length} / {products.length} 件，按排序数字升序展示，前 8 件进入首页。</p></div>
      <button className="button primary" disabled={save.isPending} onClick={() => open(fresh)}><Plus size={17} />新增商品</button>
    </header>
    <section className="panel mp-list">
      <div className="mp-row mp-filter">
        <input type="search" placeholder="搜索商品、标识或关键词" aria-label="搜索商品" value={query} onChange={e => search(e.target.value)} />
        <select value={status} aria-label="商品状态" onChange={e => filter(e.target.value)}><option value="all">全部状态</option><option value="published">已上架</option><option value="hidden">已下架</option></select>
        <Link className="button secondary" to="/shop" target="_blank">查看商城 <ExternalLink size={15} /></Link>
      </div>
      {remove.error && <ErrorNotice message={remove.error.message} />}
      {notice && !save.error && !remove.error && <div role="status">{notice}</div>}
      {(list.error || save.error) && <ErrorNotice message={(list.error ?? save.error)!.message} />}
      {list.isLoading ? <Loading /> : !visible.length && <p>暂无匹配商品</p>}
      {visible.map(p => <article key={p.id} className="mp-entry">
        <img src={exampleURL(p.examples[0], true)} alt="" />
        <div><strong>{p.name}</strong><small>{industries[p.industry]} · {p.id}</small></div>
        <div><strong>{price(p)}</strong><small>排序 {p.priority} · {p.fields.length} 个字段</small></div>
        <span className={p.published ? 'mp-live' : ''}>{p.published ? '已上架' : '已下架'}</span>
        <div className="mp-row">
          {!p.published && <button className="button compact danger" disabled={save.isPending || remove.isPending} onClick={() => {
            if (confirm('永久删除已下架的「' + p.name + '」？已提交的制作需求将保留。')) remove.mutate(p)
          }}>删除</button>}
          {p.published && <Link className="button secondary compact" target="_blank" to={'/product/' + p.id}>查看</Link>}
          <button className="button secondary compact" disabled={save.isPending} onClick={() => open(p)}>编辑</button>
          <button className="button secondary compact" disabled={save.isPending} onClick={() => open({ ...p, id: '', version: 0, name: p.name + ' 副本', published: false })}>复制</button>
          <button className="button secondary compact" disabled={save.isPending} onClick={() => {
            if (confirm('确认' + (p.published ? '下架' : '上架') + '「' + p.name + '」？')) save.mutate({ ...p, published: !p.published })
          }}>{p.published ? '下架' : '上架'}</button>
        </div>
      </article>)}
    </section>
  </>
}

type Summary = { priceFen: number; orderStatus: Stage | ''; id: string; name: string; createdAt: string; handled: boolean }
type Detail = Omit<Summary, 'name' | 'orderStatus'> & { listing: Service; prompt: string; photos: number; answers: Record<string,string>; contact: string }

function BriefDetail({ id, hasOrder, close }: { id: string; hasOrder: boolean; close: () => void }) {
  const client = useQueryClient()
  const [message, setMessage] = useState('')
  const path = '/api/admin/briefs/' + id
  const detail = useQuery({ queryKey: ['admin-brief', id], queryFn: () => apiFetch<Detail>(path), gcTime: 0 })
  const update = useMutation({
    mutationFn: (handled?: boolean) => apiFetch<void>(path, handled === undefined ? { method: 'DELETE' } : { method: 'PUT', body: JSON.stringify({ handled }) }),
    onSuccess: () => { close(); void client.invalidateQueries({ queryKey: briefsKey }) },
  })
  const b = detail.data
  const remove = <button className="button danger" disabled={update.isPending} onClick={() => {
    if (confirm('将永久删除需求、订单、原图与交付结果，用户将无法取件。确定删除？')) update.mutate(undefined)
  }}>删除全部资料</button>
  if (!b) return <><button className="button secondary" onClick={close}>返回需求列表</button>{detail.error ? <ErrorNotice message={detail.error.message} /> : <Loading />}</>
  return <section className="panel mp-block">
    <div className="mp-row"><h2>{b.listing.name}</h2><button className="button secondary" onClick={close}>返回需求列表</button></div>
    <small>{formatDateTime(b.createdAt)} · 下单金额 {price(b.listing)} · 商品版本 {b.listing.version} · {b.id}</small>
    {hasOrder && <OrderPanel id={id} admin remove={remove} />}
    <strong>联系商户 · {b.contact}</strong>
    <p>交付内容 · {b.listing.delivery}</p>
    <dl>{b.listing.fields.map(f => <div key={f.key}><dt>{f.label}</dt>
      <dd>{f.type === 'images' ? (b.photos ? <div className="mp-row">{Array.from({ length: b.photos }, (_, i) =>
        <a key={i} href={path + '/photos/' + i} target="_blank" rel="noreferrer"><img alt={'查看参考图 ' + (i + 1)} src={path + '/photos/' + i} /></a>)}</div> : '未提供') : b.answers[f.key] || '未提供'}</dd></div>)}</dl>
    <div className="mp-row"><h2>合成提示词</h2>
      <button className="button secondary compact" onClick={async () => {
        try { await navigator.clipboard.writeText(b.prompt); setMessage('已复制') } catch { setMessage('请手动选中下方提示词复制') }
      }}><Copy size={15} />复制提示词</button><small role="status">{message}</small></div>
    <pre>{b.prompt}</pre>
    {update.error && <ErrorNotice message={update.error.message} />}
    <div className="mp-row">
      <button className="button primary" disabled={update.isPending} onClick={() => update.mutate(!b.handled)}>{b.handled ? '重新跟进' : '标记已处理'}</button>
      {!hasOrder && remove}
    </div>
  </section>
}

function Briefs() {
  const [page, setPage] = useState(1)
  const [selected, choose] = useState<Summary>()
  const [status, setStatus] = useState('')
  const [order, setOrder] = useState('')
  const list = useQuery({ queryKey: [...briefsKey, page, status, order], queryFn: () => apiFetch<{ items: Summary[]; more: boolean; dailyLimit: number }>('/api/admin/briefs?' + new URLSearchParams({ page: String(page), status, order })), staleTime: 0, refetchInterval: selected ? false : 12000 })
  if (selected) return <BriefDetail id={selected.id} hasOrder={!!selected.orderStatus} close={() => { choose(undefined); void list.refetch() }} />
  return <>
    <header className="page-heading action-heading">
      <div><span className="eyebrow">AI 超市</span><h1>订单与需求</h1><p>微信收款需人工核对，确认到账后自动制作。{list.data && (list.data.dailyLimit ? '每天最多调用 ' + list.data.dailyLimit + ' 次，超出后次日继续。' : '自动制作已暂停。')}成品交付后保留 30 天。</p></div>
      <button className="button secondary" onClick={() => list.refetch()}><RefreshCw size={16} />刷新</button>
    </header>
    <ReceiverSettings />
    <section className="panel mp-list">
      <div className="mp-row mp-filter">
        <select aria-label="订单状态" value={status} onChange={e => { setPage(1); setStatus(e.target.value) }}>
          <option value="">全部状态</option>
          {Object.entries(stages).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>
        <input aria-label="搜索订单" placeholder="搜索订单号或付款备注识别码" value={order} maxLength={36} onChange={e => { setPage(1); setOrder(e.target.value.trim()) }} />
        <button className="button secondary compact" onClick={() => { setPage(1); setStatus('payment_review'); setOrder('') }}>只看待核款</button>
      </div>
      {list.error && <ErrorNotice message={list.error.message} />}
      {list.isLoading ? <Loading /> : !list.data?.items.length && <p>暂无制作需求</p>}
      {list.data?.items.map(item => <article key={item.id} className="mp-row mp-brief">
        <div><strong>{item.name}</strong><small>{item.id}</small></div><small>{formatDateTime(item.createdAt)}</small>
        <strong>¥{(item.priceFen / 100).toFixed(2)}</strong>
        <span>{item.orderStatus ? stages[item.orderStatus] : '历史需求'}</span>
        <b className={item.handled ? '' : 'mp-live'}>{item.handled ? '已处理' : '待跟进'}</b>
        <button className="button secondary compact" onClick={() => { choose(item); window.scrollTo(0,0) }}>{item.orderStatus ? '查看订单' : '查看需求'}</button>
      </article>)}
      <div className="mp-row mp-filter"><button className="button secondary compact" disabled={page <= 1} onClick={() => setPage(page - 1)}>上一页</button>第 {page} 页
        <button className="button secondary compact" disabled={!list.data?.more} onClick={() => setPage(page + 1)}>下一页</button></div>
    </section>
  </>
}

export default function AdminMarketplacePage({ briefs }: { briefs?: boolean }) {
  return <div className="mp-admin">{briefs ? <Briefs /> : <Products />}</div>
}
