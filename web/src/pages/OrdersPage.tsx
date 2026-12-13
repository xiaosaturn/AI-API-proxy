import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, CheckCircle2, CircleAlert, Clock, Copy, Download, RefreshCw, Sparkles } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useParams } from 'react-router-dom'
import { apiFetch } from '../api/client'
import { contactEmail } from '../components/PublicFooter'
import { guestOrders, stages, uuid, type Order, type Delivery } from '../data/orders'
import { formatDateTime } from '../lib/format'
import { AdminPayment, CustomerPayment } from './OrderPayment'
import './orders.css'

type Access = { path: string; code: string }
async function getFile({ path, code }: Access, file: Delivery) {
  const res = await fetch(path + '/files/' + file.position, { headers: code ? { 'X-Order-Code': code } : {} })
  if (!res.ok || !res.headers.get('Content-Type')?.startsWith(file.mime)) throw new Error('无法读取成品，请刷新后重试')
  return res.blob()
}
function fileName(file: Delivery) {
  const ext = file.mime === 'text/plain' ? 'txt' : file.mime.split('/')[1]
  return (file.position + 1) + '-' + file.label.replace(/[^\p{L}\p{N} _-]/gu, '_') + '.' + ext
}
function download(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.download = name
  a.href = url
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 30000)
}
function CopyButton({ text, label }: { text: string; label: string }) {
  const [state, setState] = useState('')
  return <><button onClick={async () => {
    try { await navigator.clipboard.writeText(text); setState('已复制'); setTimeout(() => setState(''), 2500) }
    catch { setState('请手动复制') }
  }}><Copy size={16} />{state || label}</button>
    {state === '请手动复制' && <textarea readOnly value={text} onFocus={e => e.target.select()} />}</>
}

function Output({ access, file }: { access: Access; file: Delivery }) {
  const ref = useRef<HTMLImageElement>(null)
  const result = useQuery({
    queryKey: ['delivery', access.path, access.code, file.position], gcTime: 0, staleTime: Infinity,
    queryFn: async () => {
      const blob = await getFile(access, file)
      return { blob, text: file.mime === 'text/plain' ? await blob.text() : '' }
    },
  })
  const data = result.data
  useEffect(() => {
    if (!ref.current || !data || data.text) return
    const url = URL.createObjectURL(data.blob)
    ref.current.src = url
    return () => URL.revokeObjectURL(url)
  }, [data])
  return <article className={file.mime === 'text/plain' ? 'order-copy' : ''}>
    <strong>{file.label}</strong>
    {result.error && <button onClick={() => result.refetch()}>加载失败，重新加载</button>}
    {result.isPending && <p>正在加载成品…</p>}
    {data && <>
      {data.text ? <pre>{data.text}</pre> : <img ref={ref} alt={file.label} />}
      <div className="order-row">
        {data.text && <CopyButton text={data.text} label="复制文案" />}
        <button onClick={() => download(data.blob, fileName(file))}><Download size={16} />下载{data.text ? '文案' : '图片'}</button>
      </div>
    </>}
  </article>
}

function DownloadAll({ access, files, id }: { access: Access; files: Delivery[]; id: string }) {
  const client = useQueryClient()
  const save = useMutation({ mutationFn: async () => {
    const JSZip = (await import('jszip')).default
    const zip = new JSZip()
    for (const file of files) {
      const cached = client.getQueryData<{ blob: Blob }>(['delivery', access.path, access.code, file.position])
      zip.file(fileName(file), cached?.blob ?? await getFile(access, file))
    }
    download(await zip.generateAsync({ type: 'blob' }), '小土星-' + id + '.zip')
  } })
  return <button disabled={save.isPending} onClick={() => save.mutate()}><Download size={16} />{save.isPending ? '打包中…' : save.error ? '打包失败，重试' : '打包下载'}</button>
}

export function OrderPanel({ id, admin = false, code = '', remove }: { id: string; admin?: boolean; code?: string; remove?: ReactNode }) {
  const path = (admin ? '/api/admin/orders/' : code ? '/api/public/orders/' : '/api/orders/') + id
  const access = { path, code }
  const client = useQueryClient()
  const query = useQuery({
    queryKey: ['market-order', path, code], gcTime: 0, retry: false,
    queryFn: () => apiFetch<Order>(path, { headers: code ? { 'X-Order-Code': code } : {} }),
    refetchInterval: q => q.state.data?.deferred ? 60000 : q.state.data?.status === 'failed' ? 30000 : q.state.data && !q.state.data.deliveredAt ? 4000 : false,
  })
  const refresh = () => {
    void query.refetch()
    void client.invalidateQueries({ queryKey: ['admin-briefs'] })
    void client.invalidateQueries({ queryKey: ['my-orders'] })
  }
  const retry = useMutation({
    mutationFn: () => apiFetch<void>(path + '/retry', { method: 'POST' }),
    onSuccess: refresh,
  })
  const o = query.data
  if (!o) return <section className="order-card">{query.isPending ? '正在读取订单…' : <>
    <p>无法查看订单。请检查取件链接，或登录下单时使用的账号。订单保留 30 天。</p>
    <button onClick={() => query.refetch()}>重新加载</button>
    {!admin && <Link to="/login">控制台登录</Link>}
  </>}</section>
  const done = o.status === 'delivered'
  const failed = o.status === 'failed'
  const pending = o.paymentRequired && !o.paidAt
  const Icon = done ? CheckCircle2 : failed ? CircleAlert : o.status === 'making' ? Sparkles : Clock
  return <section className="order-card">
    <div className="order-row">
      <span className={'order-status ' + o.status} role="status"><Icon size={18} />{stages[o.status]}</span>
      {!pending && <span>已完成 {o.completed} / {o.total} 项</span>}
      {!done && <button onClick={() => query.refetch()}><RefreshCw size={15} />刷新进度</button>}
      {done && o.files && o.files.length > 1 && <DownloadAll id={id} files={o.files} access={access} />}
      {admin && (done || (failed && !o.paymentRequired)) && remove}
    </div>
    {!admin && <div><h1>{o.name}</h1><p>{o.delivery}{o.paidAt ? ' · 已付 ¥' + (o.priceFen / 100).toFixed(2) : !o.paymentRequired ? ' · 历史订单，无需支付' : ''}</p></div>}
    {admin && o.paymentRequired && <AdminPayment key={o.claim + o.status} order={o} path={path} refresh={refresh} />}
    {!admin && pending && <CustomerPayment key={o.claim + o.status} order={o} path={path} code={code} refresh={refresh} />}
    {!pending && <progress max={o.total} value={o.completed} aria-label="订单进度" />}
    {admin && !pending && <small>已尝试 {o.attempts ?? 0} 次 · {o.production?.textModel} {o.production?.images.length ? o.production.imageModel : ''} {o.channel && ' · 最近渠道 ' + o.channel}</small>}
    {admin && o.lastError && <p role="alert">{o.lastError}</p>}
    {pending ? null : failed ? (admin ? <div className="order-row">
      <button disabled={retry.isPending} onClick={() => { if (confirm('仅继续未完成的部分。请先核对上游，重新调用可能产生费用。')) retry.mutate() }}>继续制作</button>{retry.error?.message}
    </div> : <p>本次制作未完成，平台可从中断处继续。请保留订单号，<a href={'mailto:' + contactEmail + '?subject=' + encodeURIComponent('制作异常 ' + id)}>联系商家</a>，无需重新下单。</p>)
      : done ? <p>已于 {formatDateTime(o.deliveredAt!)} 交付。请核对文字与商品细节，并及时下载保存。</p>
      : o.deferred ? <p>今天的制作名额已用完，你的订单已保留。北京时间次日零点后继续排队。</p>
      : <p>订单已创建，后台将分项制作，全部完成后在这里交付。进度会自动刷新，可稍后回来查看。</p>}
    {!admin && <small>订单号 {id}<br />下单时间 {formatDateTime(o.createdAt)} · {done ? "成品交付后保留 30 天" : pending ? "请及时完成付款核对" : "交付后请及时下载"}</small>}
    {code && <div className="order-key">
      <strong>请保存专属取件链接</strong>
      <p>持有链接的人可以查看和下载成品。游客关闭标签页后，请用此链接取件。</p>
      <CopyButton text={window.location.href} label="复制取件链接" />
    </div>}
    {!!o.files?.length && <div className="order-files">{o.files.map(file => <Output key={file.position} access={access} file={file} />)}</div>}
  </section>
}

export function OrdersPage({ signedIn }: { signedIn: boolean }) {
  const { id } = useParams()
  const { hash } = useLocation()
  const code = hash.slice(1)
  const guest = guestOrders()
  const list = useQuery({ queryKey: ['my-orders'], enabled: signedIn && !id, gcTime: 0, staleTime: 0,
    queryFn: () => apiFetch<Order[]>('/api/orders'),
    refetchInterval: q => q.state.data?.some(o => ['payment_review','queued','making'].includes(o.status)) ? 8000 : false })
  return <div className="order-page">
    {id ? <>
      <Link to="/orders">← 我的订单</Link>
      {uuid.test(id) && (!code || uuid.test(code)) ? <OrderPanel key={id + code} id={id} code={code} /> : <p>取件链接格式不正确</p>}
    </> : <>
      <h1>我的订单</h1>
      {signedIn && list.isPending && <p>正在加载…</p>}
      {signedIn && list.error && <p role="alert">{list.error.message}</p>}
      {signedIn && list.data?.map(o => <Link className="order-listing" key={o.id} to={'/orders/' + o.id}>
        <div><strong>{o.name}</strong><small>{formatDateTime(o.createdAt)} · {o.id}</small></div>
        <span>{stages[o.status]} · {o.paymentRequired && !o.paidAt ? '¥' + (o.priceFen / 100).toFixed(2) : o.completed + '/' + o.total}</span><ArrowRight size={18} />
      </Link>)}
      {!!guest.length && <h2>当前标签页的游客订单</h2>}
      {guest.map(item => <Link className="order-listing" key={item.id} to={'/orders/' + item.id + '#' + item.code}>
        <div><strong>{item.name}</strong><small>{formatDateTime(item.createdAt)} · {item.id}</small></div>查看进度<ArrowRight size={18} />
      </Link>)}
      {!guest.length && (!signedIn || list.data?.length === 0) && <p>这里还没有订单。游客可通过下单时保存的专属链接取件。</p>}
      <div className="order-row">{!signedIn && <Link className="market-action" to="/login">登录查看账号订单</Link>}<Link className="market-outline" to="/shop">浏览服务</Link></div>
    </>}
  </div>
}
