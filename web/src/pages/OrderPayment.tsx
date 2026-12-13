import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, Clock, QrCode } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { apiFetch } from '../api/client'
import { contactEmail } from '../components/PublicFooter'
import type { Order } from '../data/orders'
import { formatDateTime } from '../lib/format'
import './orderPayment.css'

type PaymentProps = { order: Order; path: string; code: string; refresh: () => void }
const money = (fen: number) => '¥' + (fen / 100).toFixed(2)
function reference(id: string) {
  return id.replaceAll('-', '').slice(0, 12).toUpperCase()
}

function PaymentCode({ path, code, version }: { path: string; code: string; version: string }) {
  const ref = useRef<HTMLImageElement>(null)
  const qr = useQuery({
    queryKey: ['market-qr', path, code, version], retry: false, gcTime: 0, staleTime: 30000,
    queryFn: async () => {
      const res = await fetch(path + '/qr/' + version, { headers: code ? { 'X-Order-Code': code } : {} })
      if (!res.ok || !res.headers.get('Content-Type')?.startsWith('image/')) throw new Error()
      return res.blob()
    },
  })
  useEffect(() => {
    if (!qr.data || !ref.current || qr.isError) return
    const url = URL.createObjectURL(qr.data)
    ref.current.src = url
    return () => URL.revokeObjectURL(url)
  }, [qr.data, qr.isError])
  if (qr.isError) return <button onClick={() => qr.refetch()}>收款码加载失败，点击重试</button>
  if (!qr.data) return <p>正在获取收款码…</p>
  return <img ref={ref} alt="微信收款码" className="pay-qr" />
}

export function CustomerPayment({ order: o, path, code, refresh }: PaymentProps) {
  const [note, setNote] = useState('')
  const report = useMutation({
    mutationFn: () => apiFetch<void>(path + '/payment', { method: 'POST',
      headers: code ? { 'X-Order-Code': code } : {}, body: JSON.stringify({ claim: o.claim, note: note.trim() }) }),
    onSuccess: refresh,
  })
  const reviewing = o.status === 'payment_review'
  const issue = o.status === 'payment_issue'
  return <div className="pay-box">
    <div className="order-row"><strong>{reviewing || issue ? '订单金额' : '微信扫码支付'}</strong>
      <b className="pay-price">{money(o.priceFen)}</b></div>
    {reviewing ? <div className="pay-notice"><Clock size={21} /><div>
      <strong>已提交，等待商家核实到账</strong>
      <p>请勿重复付款。核实后自动开始制作，你可以稍后回来取件。</p>
      {o.claimedAt && <small>提交时间 {formatDateTime(o.claimedAt)}</small>}
    </div></div> : <>
      {issue ? <div role="alert">商家需要补充信息 · {o.reviewNote}<p>请勿再次付款，补充说明后重新提交即可。</p></div>
        : o.receiverId ? <div className="pay-scan">
          <PaymentCode path={path} code={code} version={o.receiverId} />
          <div>
            <h3>请核对收款人「{o.payee}」</h3>
            <p>使用微信扫码，按上方金额支付一次。手机上可截图后用微信扫一扫识别。</p>
            <p>付款时请尽量备注以下订单识别码</p>
            <code>{reference(o.id)}</code>
            <small>收款人或金额不符时请停止付款并联系商家。</small>
          </div>
        </div> : <div role="alert">当前收款码不可用，请勿使用之前的截图付款。已付款可继续提交说明，未付款请联系商家。</div>}
      <form onSubmit={e => { e.preventDefault(); if (confirm('请确认已通过微信实际付款。提交后由商家核对到账情况。')) report.mutate() }}>
        <label>付款说明<input value={note} onChange={e => setNote(e.target.value)} required maxLength={100} placeholder="如 14:30 付款，微信昵称小李" /></label>
        <small>仅供商家核对。请勿填写支付密码、验证码或银行卡信息。</small>
        {report.error && <p role="alert">{report.error.message}</p>}
        <button className="pay-action" disabled={!note.trim() || report.isPending || report.isSuccess}>
          {report.isPending ? '正在提交…' : issue ? '重新提交核对' : '我已付款，提交核对'}
        </button>
      </form>
    </>}
    <small>付款问题请<a href={'mailto:' + contactEmail + '?subject=' + encodeURIComponent('订单付款 ' + o.id)}>联系商家</a>，并提供订单号。</small>
  </div>
}

export function AdminPayment({ order: o, path, refresh }: Omit<PaymentProps, 'code'>) {
  const [amount, setAmount] = useState('')
  const [transaction, setTransaction] = useState('')
  const [reason, setReason] = useState('')
  const [returning, setReturning] = useState(false)
  const [yuan, fraction = ''] = amount.split('.')
  const fen = /^\d{1,6}(\.\d{1,2})?$/.test(amount) ? Number(yuan) * 100 + Number(fraction.padEnd(2, '0')) : 0
  const review = useMutation({
    mutationFn: () => apiFetch<void>(path + '/review', { method: 'POST', body: JSON.stringify(returning
      ? { decision: 'return', claim: o.claim, reason: reason.trim() }
      : { decision: 'confirm', claim: o.claim, amountFen: fen, transaction: transaction.trim() }) }),
    onSuccess: refresh,
  })
  const ready = returning ? !!reason.trim() : fen === o.priceFen && /^[a-zA-Z0-9]{10,64}$/.test(transaction.trim())
  if (o.paidAt) return <div className="order-row"><CheckCircle2 size={19} />已核实到账 {money(o.priceFen)} · 微信交易单号尾号 {o.receiptTail} · {formatDateTime(o.paidAt)}</div>
  return <div className="pay-box">
    <div className="order-row"><strong>微信收款核对</strong><b className="pay-price">{money(o.priceFen)}</b></div>
    <p>收款人 {o.payee} · 订单识别码 <code>{reference(o.id)}</code></p>
    {o.claimedAt && <p>客户说明（{formatDateTime(o.claimedAt)}）<br />{o.claimNote}</p>}
    {o.reviewNote && <p>退回原因 · {o.reviewNote}</p>}
    {o.status === 'payment_review' ? <form onSubmit={e => {
      e.preventDefault()
      if (!ready || review.isPending) return
      if (confirm(returning ? '确认退回，请用户补充信息？' : '确认微信账单已收到 ' + money(o.priceFen) + ' 且对应本订单？确认后将自动调用 AI。')) review.mutate()
    }}>
      {returning ? <label>退回原因（用户可见）<input required maxLength={160} value={reason} onChange={e => setReason(e.target.value)} placeholder="例如，请补充付款时间和昵称" /></label> : <>
        <small>请在微信收款账单中核实交易。客户说明不能作为到账凭证。</small>
        <div className="mp-pair">
          <label>微信实收金额（元）<input required inputMode="decimal" value={amount} maxLength={9} placeholder="按账单填写" onChange={e => setAmount(e.target.value)} /></label>
          <label>微信交易单号<input required value={transaction} autoComplete="off" maxLength={64} placeholder="收款方账单中的完整单号" onChange={e => setTransaction(e.target.value)} /></label>
        </div>
        {amount && fen !== o.priceFen && <small role="alert">实收金额必须与订单金额一致</small>}
        <small>请使用收款方的同一种单号。系统仅保留单号摘要及尾号，同一笔收款只能核销一次。</small>
      </>}
      {review.error && <p role="alert">{review.error.message}</p>}
      <div className="order-row">
        <button className="pay-action" disabled={!ready || review.isPending || review.isSuccess}>{returning ? '确认退回' : '确认到账并制作'}</button>
        <button type="button" disabled={review.isPending} onClick={() => { setReturning(!returning); review.reset() }}>{returning ? '返回核对' : '退回补充信息'}</button>
      </div>
    </form> : <small>等待客户提交付款说明，尚未进入 AI 制作队列。</small>}
  </div>
}

export function ReceiverSettings() {
  const client = useQueryClient()
  const path = '/api/admin/market-receiver'
  const receiver = useQuery({ queryKey: ['market-receiver'], queryFn: () => apiFetch<{ id: string; name: string }>(path), staleTime: 0 })
  const current = receiver.data
  const form = useRef<HTMLFormElement>(null)
  const save = useMutation({
    mutationFn: (body?: FormData) => apiFetch<void>(path, body ? { method: 'PUT', body } : { method: 'DELETE' }),
    onSuccess: () => { form.current?.reset(); void receiver.refetch(); void client.invalidateQueries({ queryKey: ['checkout'] }) },
  })
  return <details className="panel mp-block pay-settings">
    <summary><QrCode size={20} />微信收款设置 · {receiver.isPending ? '加载中' : receiver.isError ? '读取失败' : current?.name || '未配置，暂不接单'}</summary>
    {receiver.error && <p role="alert">{receiver.error.message}</p>}
    {current && <form ref={form} onSubmit={e => {
      e.preventDefault()
      const data = new FormData(e.currentTarget)
      if (confirm('确认上传可自填金额的微信收款码？请先核对收款人，旧码会立即停止展示。')) save.mutate(data)
    }}>
      {current.id && <div className="mp-row"><img src={path + '/' + current.id} className="pay-qr" alt="当前微信收款码" />
        <button type="button" className="button danger" disabled={save.isPending} onClick={() => { if (confirm('停用收款码后将暂停新订单，已付款仍可提交核对。')) save.mutate(undefined) }}>停用收款码</button></div>}
      <small>请上传可自填金额的微信收款码，勿上传好友名片。保存前请自行扫码核对。更换后旧订单不再展示旧码，已付款的客户仍可提交核对。</small>
      <div className="mp-pair">
        <label>收款人名称<input name="name" key={current.id} defaultValue={current.name} required maxLength={50} placeholder="填写扫码后微信显示的名称" /></label>
        <label>收款码图片（不超过 2 MiB）<input type="file" name="qr" required accept="image/png,image/jpeg,image/webp" /></label>
      </div>
      {save.error && <p role="alert">{save.error.message}</p>}
      <div className="mp-row"><button className="button primary" disabled={save.isPending}>保存收款设置</button>{save.isSuccess && <small role="status">收款设置已更新</small>}</div>
    </form>}
  </details>
}
