import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Copy, Gift, Settings, Wallet, UsersRound } from 'lucide-react'
import { apiFetch } from '../api/client'
import { ErrorNotice, Loading } from '../components/Feedback'
import { Modal } from '../components/Modal'
import { formatDateTime, formatUSD } from '../lib/format'
import './referrals.css'

type Rules = { enabled: boolean; rate_ppm: number; window_days: number; hold_days: number; default_quota: number; exchange_cny_micros: number; min_reward_micros: number; registration_bonus_microusd: number }
type Overview = { settings: Rules; invitation?: { code: string; max_uses: number; used_count: number; revoked: boolean }; summary?: { invited_count: number; pending_cny_micros: number; available_cny_micros: number; redeemed_cny_micros: number } }
type Row = { id: string; user_id?: string; email: string; referrer_email?: string; status: string; created_at: string; expires_at?: string; available_at?: string; max_uses?: number; used_count?: number; rate_ppm?: number; hold_days?: number; request_id?: string; paid_cny_fen?: number; paid_cny_micros?: number; paid_microusd?: number; bonus_microusd?: number; reward_cny_micros?: number; credit_microusd?: number; exchange_cny_micros?: number; note?: string; revoke_note?: string; refund_note?: string; payment_reference?: string }
type Collection = 'relations' | 'commissions' | 'exchanges' | 'invitations' | 'recharges'
type Page = { items: Row[]; total: number; page: number; page_size: number }
type Dialog = { kind: 'settings' | 'recharge' | 'exchange' | 'quota' | 'revoke'; row?: Row }
const titles: Record<Collection, string> = { relations: '邀请关系', commissions: '奖励明细', exchanges: '兑换记录', invitations: '个人邀请码', recharges: '实付充值' }
const statuses: Record<string, string> = { active: '有效', expired: '已过有效期', disabled: '已停用', pending: '等待期', available: '可兑换', redeemed: '已兑换', revoked: '已撤销', credited: '已入账', refunded: '已退款登记' }
const cny = (n = 0) => `¥${(n / 1_000_000).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 6 })}`
const number = (data: FormData, key: string, scale = 1) => Math.round(Number(data.get(key)) * scale)
const text = (data: FormData, key: string) => String(data.get(key) ?? '').trim()

export function ReferralsPage({ admin = false }: { admin?: boolean }) {
  const [params] = useSearchParams()
  const client = useQueryClient()
  const [collection, setCollection] = useState<Collection>(admin ? (params.get('tab') === 'recharges' ? 'recharges' : 'invitations') : 'relations')
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [filters, setFilters] = useState({ search: '', status: '', from: '', until: '' })
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [message, setMessage] = useState('')
  const [copyError, setCopyError] = useState('')
  const [exchangeKey, setExchangeKey] = useState(() => crypto.randomUUID())
  const base = admin ? '/api/admin/referrals' : '/api/referrals'
  const overview = useQuery({ queryKey: ['referrals', base], queryFn: () => apiFetch<Overview>(base), refetchInterval: 30_000 })
  const query = new URLSearchParams({ page: String(page), page_size: String(size), search: filters.search, status: filters.status })
  if (filters.from) query.set('from', new Date(`${filters.from}T00:00:00`).toISOString())
  if (filters.until) { const end = new Date(`${filters.until}T00:00:00`); end.setDate(end.getDate() + 1); query.set('until', end.toISOString()) }
  const list = useQuery({ queryKey: ['referrals', base, collection, query.toString()], queryFn: () => apiFetch<Page>(`${base}/${collection}?${query}`), refetchInterval: 30_000 })
  const mutation = useMutation({
    mutationFn: ({ path, body, method = 'POST' }: { path: string; body?: unknown; method?: string }) => apiFetch(path, { method, body: body === undefined ? undefined : JSON.stringify(body) }),
    onSuccess: () => {
      setMessage('操作成功，记录已更新。'); setDialog(null); setExchangeKey(crypto.randomUUID())
      void client.invalidateQueries({ queryKey: ['referrals'] })
      void client.invalidateQueries({ queryKey: ['me'] })
      void client.invalidateQueries({ queryKey: ['admin-users'] })
      void client.invalidateQueries({ queryKey: ['dashboard'] })
    },
  })
  const open = (value: Dialog) => { mutation.reset(); setMessage(''); setDialog(value) }
  const copy = async (value: string) => {
    try { await navigator.clipboard.writeText(value); setCopyError(''); setMessage('已复制') }
    catch { setCopyError('复制失败，请手动选择下方内容复制。') }
  }
  const changeCollection = (value: Collection) => { setCollection(value); setPage(1); setFilters({ search: '', status: '', from: '', until: '' }) }
  const submitFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); const data = new FormData(event.currentTarget)
    setFilters({ search: text(data, 'search'), status: text(data, 'status'), from: text(data, 'from'), until: text(data, 'until') }); setPage(1)
  }
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!dialog) return
    const data = new FormData(event.currentTarget)
    if (dialog.kind === 'settings') mutation.mutate({ path: `${base}/settings`, method: 'PUT', body: { enabled: data.get('enabled') === 'on', rate_ppm: number(data, 'rate', 10000), window_days: number(data, 'window'), hold_days: number(data, 'hold'), default_quota: number(data, 'quota'), exchange_cny_micros: number(data, 'exchange', 1e6), min_reward_micros: number(data, 'minimum', 1e6) } })
    if (dialog.kind === 'recharge') mutation.mutate({ path: `${base}/recharges`, body: { email: text(data, 'email'), payment_reference: text(data, 'reference'), paid_cny_fen: number(data, 'cny', 100), paid_microusd: number(data, 'usd', 1e6), bonus_microusd: number(data, 'bonus', 1e6), note: text(data, 'note') } })
    if (dialog.kind === 'quota') mutation.mutate({ path: `${base}/invitations/${dialog.row?.user_id}`, method: 'PUT', body: { max_uses: number(data, 'quota'), enabled: data.get('enabled') === 'on' } })
    if (dialog.kind === 'revoke') mutation.mutate({ path: `${base}/${collection}/${dialog.row?.id}/revoke`, body: { note: text(data, 'note') } })
    if (dialog.kind === 'exchange') mutation.mutate({ path: `${base}/exchange`, body: { idempotency_key: exchangeKey } })
  }
  if (overview.isPending) return <Loading label="正在加载邀请奖励" />
  if (overview.isError) return <ErrorNotice message={overview.error.message} />
  const rules = overview.data.settings
  const invite = overview.data.invitation
  const summary = overview.data.summary
  const pages = Math.max(1, Math.ceil((list.data?.total ?? 0) / size))
  const link = invite?.code ? `${window.location.origin}/register?invite=${encodeURIComponent(invite.code)}` : ''
  return <div className="page referral-page">
    <header className="page-heading"><div><span className="eyebrow">邀请 · 消费奖励</span><h1>{admin ? '邀请与充值' : '邀请好友'}</h1><p>{admin ? '管理个人邀请码、实付充值和可追溯的消费奖励。' : '分享邀请码，好友使用实付本金消费后，你可获得站内额度奖励。'}</p></div>
      {admin && <div className="referral-actions"><button className="button secondary" onClick={() => open({ kind: 'settings' })}><Settings size={18} />活动设置</button><button className="button primary" onClick={() => open({ kind: 'recharge' })}><Wallet size={18} />登记实付充值</button></div>}
    </header>
    {message && <div className="referral-notice" role="status">{message}</div>}
    {copyError && <ErrorNotice message={copyError} />}
    {mutation.isError && !dialog && <ErrorNotice message={mutation.error.message} />}
    <section className="panel referral-rules"><Gift size={24} /><div><strong>{rules.enabled ? '邀请奖励已开启' : '新邀请与新奖励已暂停'} · 新邀请奖励比例 {rules.rate_ppm / 10000}%</strong><p>注册后 {rules.window_days} 天内，实付本金消耗按对应实付人民币计算奖励；结算后等待 {rules.hold_days} 天。仅直接邀请，奖励不提现、不再返佣。</p><p>当前兑换：¥{rules.exchange_cny_micros / 1e6} = US$1 额度，最低 {cny(rules.min_reward_micros)}。已有邀请关系沿用注册时的比例和有效期。</p></div></section>
    {!admin && summary && <>
      <section className="referral-metrics">{[['已邀请人数', String(summary.invited_count)], ['等待期奖励', cny(summary.pending_cny_micros)], ['可兑换奖励', cny(summary.available_cny_micros)], ['已兑换奖励', cny(summary.redeemed_cny_micros)]].map(([label, value]) => <div className="panel" key={label}><span>{label}</span><strong>{value}</strong></div>)}</section>
      <section className="panel referral-share"><div><h2><UsersRound size={22} />我的邀请码</h2><p>管理员邀请码和个人邀请码任选其一注册。使用个人邀请码即绑定邀请人，注册后不可更换。</p>{invite?.code ? <><code>{invite.code}</code><p>已使用 {invite.used_count} / {invite.max_uses} 次{invite.revoked ? ' · 已停用，请联系管理员' : ''}</p><input readOnly value={link} aria-label="邀请注册链接" /></> : <p>每个个人账号仅有一个邀请码，默认可邀请 {rules.default_quota} 位好友。需要增加名额请联系管理员。</p>}</div><div className="referral-actions">{invite?.code ? <><button className="button secondary" onClick={() => void copy(invite.code)}><Copy size={17} />复制邀请码</button><button className="button primary" onClick={() => void copy(link)}>复制邀请链接</button></> : <button className="button primary" disabled={!rules.enabled || mutation.isPending} onClick={() => mutation.mutate({ path: `${base}/invitation` })}>获取我的邀请码</button>}<button className="button secondary" disabled={summary.available_cny_micros < rules.min_reward_micros} onClick={() => open({ kind: 'exchange' })}>兑换站内额度</button></div></section>
    </>}
    <nav className="referral-tabs" aria-label="邀请管理分类">{(admin ? ['invitations', 'relations', 'commissions', 'recharges', 'exchanges'] : ['relations', 'commissions', 'exchanges']).map(key => <button className={collection === key ? 'active' : ''} key={key} onClick={() => changeCollection(key as Collection)}>{titles[key as Collection]}</button>)}</nav>
    <section className="panel">
      <form className="referral-filters" key={collection} onSubmit={submitFilters}>
        {admin && <label>用户邮箱<input name="search" placeholder="邀请人或被邀请人邮箱" maxLength={200} /></label>}
        <label>状态<select name="status"><option value="">全部状态</option>{(collection === 'relations' ? ['active', 'expired'] : collection === 'invitations' ? ['active', 'disabled'] : collection === 'recharges' ? ['credited', 'refunded'] : collection === 'exchanges' ? ['redeemed'] : ['pending', 'available', 'redeemed', 'revoked']).map(key => <option value={key} key={key}>{statuses[key]}</option>)}</select></label>
        <label>开始日期<input type="date" name="from" /></label><label>结束日期<input type="date" name="until" /></label><button className="button secondary" disabled={list.isFetching}>查询</button>
      </form>
      {list.isPending ? <Loading label="正在加载记录" /> : list.isError ? <ErrorNotice message={list.error.message} /> : <>
        <div className="table-scroll"><table className="referral-table"><thead><tr><th>用户 / 时间</th><th>{titles[collection]}</th><th>状态</th><th>{admin ? '操作 / 备注' : '说明'}</th></tr></thead><tbody>{list.data.items.map(row => <tr key={row.id}>
          <td><strong>{row.email}</strong>{admin && row.referrer_email && collection !== 'invitations' && <small>邀请人：{row.referrer_email}</small>}<small>{formatDateTime(row.created_at)}</small></td>
          <td>{collection === 'invitations' && <><strong>已使用 {row.used_count} / {row.max_uses} 次</strong><small>个人注册邀请码</small></>}
            {collection === 'relations' && <><strong>奖励比例 {(row.rate_ppm ?? 0) / 10000}%</strong><small>有效至 {formatDateTime(row.expires_at!)}</small><small>结算后等待 {row.hold_days} 天</small></>}
            {collection === 'commissions' && <><strong>{cny(row.reward_cny_micros)}</strong><small>可兑换时间 {formatDateTime(row.available_at!)}</small>{admin && <small>实付消耗 {cny(row.paid_cny_micros)} · 请求 {row.request_id}</small>}</>}
            {collection === 'recharges' && <><strong>实付 ¥{(row.paid_cny_fen! / 100).toFixed(2)}</strong><small>本金 {formatUSD(row.paid_microusd!)} · 赠送 {formatUSD(row.bonus_microusd!)}</small><small>流水：{row.payment_reference}</small></>}
            {collection === 'exchanges' && <><strong>{cny(row.reward_cny_micros)} → {formatUSD(row.credit_microusd!)}</strong><small>兑换比例 ¥{row.exchange_cny_micros! / 1e6} / US$1</small></>}
          </td><td><span className={`referral-status ${row.status}`}>{statuses[row.status]}</span></td><td>
            {admin && collection === 'invitations' && <button className="button secondary" onClick={() => open({ kind: 'quota', row })}>调整名额 / 状态</button>}
            {admin && collection === 'commissions' && ['pending', 'available'].includes(row.status) && <button className="button secondary" onClick={() => open({ kind: 'revoke', row })}>撤销奖励</button>}
            {admin && collection === 'recharges' && row.status === 'credited' && <button className="button secondary" onClick={() => open({ kind: 'revoke', row })}>未消耗退款登记</button>}
            <small>{row.revoke_note || row.refund_note || row.note || (collection === 'relations' ? '仅本人的直接邀请产生奖励' : collection === 'commissions' && row.status === 'redeemed' ? '已兑换奖励如有争议，需人工核对' : '—')}</small>
          </td></tr>)}{!list.data.items.length && <tr><td colSpan={4} className="referral-empty">暂无记录</td></tr>}</tbody></table></div>
        <footer className="referral-pagination"><span>第 {page} / {pages} 页 · 共 {list.data.total} 条</span><div><label>每页<select aria-label="每页记录数" value={size} onChange={e => { setSize(Number(e.target.value)); setPage(1) }}>{[20, 50, 100].map(n => <option key={n} value={n}>{n} 条</option>)}</select></label><button className="button secondary" disabled={page <= 1 || list.isFetching} onClick={() => setPage(p => p - 1)}>上一页</button><button className="button secondary" disabled={page >= pages || list.isFetching} onClick={() => setPage(p => p + 1)}>下一页</button></div></footer>
      </>}
    </section>
    {dialog && <Modal title={{ settings: '活动设置', recharge: '登记实付充值', exchange: '兑换站内额度', quota: '调整邀请资格', revoke: collection === 'recharges' ? '未消耗充值退款登记' : '撤销奖励' }[dialog.kind]} onClose={() => { if (!mutation.isPending) setDialog(null) }}>
      <form className="referral-form" onSubmit={submit}><fieldset disabled={mutation.isPending}>
        {dialog.kind === 'settings' && <><label className="referral-check"><input name="enabled" type="checkbox" defaultChecked={rules.enabled} />开启新邀请与新奖励</label><div className="referral-form-grid"><label>奖励比例（%）<input name="rate" type="number" min="0" max="50" step="0.01" required defaultValue={rules.rate_ppm / 10000} /></label><label>注册后有效天数<input name="window" type="number" min="1" max="365" required defaultValue={rules.window_days} /></label><label>结算后等待天数<input name="hold" type="number" min="0" max="90" required defaultValue={rules.hold_days} /></label><label>新邀请码默认名额<input name="quota" type="number" min="1" max="1000" required defaultValue={rules.default_quota} /></label><label>兑换 US$1 所需奖励（元）<input name="exchange" type="number" min="0.1" max="100" step="0.000001" required defaultValue={rules.exchange_cny_micros / 1e6} /></label><label>最低兑换奖励（元）<input name="minimum" type="number" min="0.01" max="1000" step="0.01" required defaultValue={rules.min_reward_micros / 1e6} /></label></div><p>比例、有效期、等待期只影响新注册绑定的关系；默认名额只影响新生成的邀请码。兑换比例按兑换时生效的设置执行。暂停活动不会撤销已获得的奖励。</p></>}
        {dialog.kind === 'recharge' && <><p>仅用于真实收款后的入账。不要把已有余额重新登记为充值；普通额度调整和赠送都不参与返佣。</p><label>个人用户邮箱<input name="email" type="email" required defaultValue={params.get('email') ?? ''} /></label><label>唯一支付流水号<input name="reference" required maxLength={120} placeholder="真实支付流水号，防止重复入账" /></label><div className="referral-form-grid"><label>实际收款（人民币元）<input name="cny" type="number" min="0.01" max="1000000" step="0.01" required /></label><label>购买的本金额度（美元）<input name="usd" type="number" min="0.000001" max="1000000" step="0.000001" required /></label><label>额外赠送额度（美元）<input name="bonus" type="number" min="0" max="1000000" step="0.000001" required defaultValue="0" /></label></div><label>充值备注<textarea name="note" maxLength={1000} /></label><p>系统将本金与赠送分别入账。按入账先后消耗，历史余额优先于后录入的充值；奖励以实际消耗本金对应的实付人民币为基数。</p></>}
        {dialog.kind === 'quota' && <><p>{dialog.row?.email}，已使用 {dialog.row?.used_count} 次。</p><label>总邀请名额<input name="quota" type="number" min={Math.max(1, dialog.row?.used_count ?? 0)} max="1000" required defaultValue={dialog.row?.max_uses} /></label><label className="referral-check"><input name="enabled" type="checkbox" defaultChecked={dialog.row?.status === 'active'} />启用个人邀请码及后续消费奖励</label><p>停用后不可用此码注册，已有关系的后续消费也不再产生奖励。已产生的奖励不受影响，可单独撤销。</p></>}
        {dialog.kind === 'revoke' && <><p>{dialog.row?.email} · {collection === 'recharges' ? '仅本金与赠送都未消耗、可用余额足够时支持；登记将扣回全部对应额度，不会自动向支付平台退款。请确认已完成或安排线下退款。' : '撤销后不能兑换，请填写可追溯的原因。此操作不退还 API 请求费用。'}</p><label>原因<textarea name="note" required maxLength={1000} /></label></>}
        {dialog.kind === 'exchange' && <><p>将全部可兑换奖励 {cny(summary?.available_cny_micros)} 转为站内额度，预计 {formatUSD(Math.floor((summary?.available_cny_micros ?? 0) * 1e6 / rules.exchange_cny_micros))}。</p><p>兑换按提交时可用奖励和生效比例结算；兑换不可撤回，不支持提现。奖励额度不再产生返佣。</p></>}
        {mutation.isError && <ErrorNotice message={mutation.error.message} />}
        <div className="referral-actions"><button type="button" className="button secondary" onClick={() => setDialog(null)}>取消</button><button className="button primary">{mutation.isPending ? '处理中…' : '确认提交'}</button></div>
      </fieldset></form>
    </Modal>}
  </div>
}
