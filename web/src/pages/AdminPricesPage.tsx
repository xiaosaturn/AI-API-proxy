import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleDollarSign, Image, MessageSquareText, Pencil, Plus, Trash2, TriangleAlert, UserRoundCog } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { APIError, apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { Modal } from '../components/Modal'
import { formatDateTime, formatUSD } from '../lib/format'
import { imagePriceSizes, imageQualities, imageQualityLabel } from '../lib/imageSpecs'
import type { ModelPrice, User, UserPriceOverride } from '../types'

const multiplierScale = 1_000_000
const decimalFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 6 })

type PriceInput = Omit<ModelPrice, 'id' | 'created_at'>
type PriceMutationInput = { priceID?: string; body: PriceInput }
type OverrideInput = Pick<UserPriceOverride, 'user_id' | 'model' | 'price_type' | 'image_size' | 'image_quality' | 'multiplier_ppm'>

function priceMicrousd(value: FormDataEntryValue | null) {
  return Math.round(Number(value) * 1_000_000)
}

function multiplierPPM(value: FormDataEntryValue | null) {
  return Math.round(Number(value) * multiplierScale)
}

function effectivePrice(baseMicrousd: number, multiplier: number) {
  return Math.ceil((baseMicrousd * multiplier) / multiplierScale)
}

function formatMultiplier(value: number) {
  const multiplier = value / multiplierScale
  const label = `${decimalFormatter.format(multiplier)}×`
  if (multiplier === 1) return `${label}（原价）`
  if (multiplier < 1) return `${label}（${decimalFormatter.format(multiplier * 10)} 折）`
  return label
}

function inputPrice(value: number) {
  return String(value / 1_000_000)
}

function errorMessage(reason: unknown, fallback: string) {
  return reason instanceof APIError ? reason.message : fallback
}

function priceIdentity(price: Pick<ModelPrice, 'model' | 'price_type' | 'image_size' | 'image_quality'>) {
  return `${price.model}\u0000${price.price_type}\u0000${price.image_size}\u0000${price.image_quality}`
}

function priceOptionLabel(price: ModelPrice) {
  if (price.price_type === 'image') {
    return `图片 · ${price.model} · ${price.image_size} · ${imageQualityLabel(price.image_quality)}`
  }
  return `文本 · ${price.model} · Token`
}

function EffectivePrice({ price, multiplier, longContext = false }: { price: ModelPrice; multiplier: number; longContext?: boolean }) {
  if (price.price_type === 'image') {
    return <>
      {price.output_per_million_microusd > 0 ? <>
        <span className="price-effective">文本输入 {formatUSD(effectivePrice(price.input_per_million_microusd, multiplier), 4)} / M</span>
        {price.model === 'gpt-image-2.5' && <span className="price-effective">图片输入 {formatUSD(effectivePrice(8_000_000, multiplier), 4)} / M</span>}
        <span className="price-effective">图片输出 {formatUSD(effectivePrice(price.output_per_million_microusd, multiplier), 4)} / M</span>
      </> : null}
      <span className="price-effective">回退 {formatUSD(effectivePrice(price.image_per_unit_microusd, multiplier), 6)} / 张</span>
    </>
  }
  const input = longContext ? price.long_context_input_per_million_microusd : price.input_per_million_microusd
  const cached = longContext ? price.long_context_cached_input_per_million_microusd : price.cached_input_per_million_microusd
  const output = longContext ? price.long_context_output_per_million_microusd : price.output_per_million_microusd
  return <>
    <span className="price-effective">输入 {formatUSD(effectivePrice(input, multiplier), 4)}</span>
    <span className="price-effective">缓存 {formatUSD(effectivePrice(cached, multiplier), 4)}</span>
    <span className="price-effective">输出 {formatUSD(effectivePrice(output, multiplier), 4)}</span>
  </>
}

export function AdminPricesPage() {
  const client = useQueryClient()
  const [priceOpen, setPriceOpen] = useState(false)
  const [editingPrice, setEditingPrice] = useState<ModelPrice | null>(null)
  const [priceType, setPriceType] = useState<'text' | 'image'>('text')
  const [priceError, setPriceError] = useState('')
  const [overrideOpen, setOverrideOpen] = useState(false)
  const [editingOverride, setEditingOverride] = useState<UserPriceOverride | null>(null)
  const [overrideUserID, setOverrideUserID] = useState('')
  const [overridePriceID, setOverridePriceID] = useState('')
  const [overrideError, setOverrideError] = useState('')

  const prices = useQuery({
    queryKey: ['prices'],
    queryFn: () => apiFetch<{ items: ModelPrice[] }>('/api/admin/prices'),
  })
  const users = useQuery({
    queryKey: ['admin-users'],
    queryFn: () => apiFetch<{ items: User[] }>('/api/admin/users'),
  })
  const overrides = useQuery({
    queryKey: ['price-overrides'],
    queryFn: () => apiFetch<{ items: UserPriceOverride[] }>('/api/admin/price-overrides'),
  })

  const savePrice = useMutation({
    mutationFn: ({ priceID, body }: PriceMutationInput) => apiFetch<ModelPrice>(
      priceID ? `/api/admin/prices/${priceID}` : '/api/admin/prices',
      { method: priceID ? 'PUT' : 'POST', body: JSON.stringify(body) },
    ),
    onSuccess: () => {
      setPriceOpen(false)
      setEditingPrice(null)
      void client.invalidateQueries({ queryKey: ['prices'] })
      void client.invalidateQueries({ queryKey: ['dashboard'] })
    },
    onError: (reason) => setPriceError(errorMessage(reason, '保存失败')),
  })
  const saveOverride = useMutation({
    mutationFn: (body: OverrideInput) => apiFetch<UserPriceOverride>('/api/admin/price-overrides', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
    onSuccess: () => {
      setOverrideOpen(false)
      setEditingOverride(null)
      void client.invalidateQueries({ queryKey: ['price-overrides'] })
    },
    onError: (reason) => setOverrideError(errorMessage(reason, '保存失败')),
  })
  const removeOverride = useMutation({
    mutationFn: (id: string) => apiFetch<void>(`/api/admin/price-overrides/${id}`, { method: 'DELETE' }),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['price-overrides'] }),
    onError: (reason) => setOverrideError(errorMessage(reason, '停用失败')),
  })

  const activeUsers = users.data?.items.filter((user) => user.status === 'active' && !user.organization_id) ?? []
  const selectedOverridePrice = prices.data?.items.find((price) => price.id === overridePriceID)
  const priceByIdentity = new Map(prices.data?.items.map((price) => [priceIdentity(price), price]) ?? [])

  function showCreatePrice() {
    setEditingPrice(null)
    setPriceType('text')
    setPriceError('')
    setPriceOpen(true)
  }

  function showEditPrice(price: ModelPrice) {
    setEditingPrice(price)
    setPriceType(price.price_type)
    setPriceError('')
    setPriceOpen(true)
  }

  function showCreateOverride() {
    setEditingOverride(null)
    setOverrideUserID(activeUsers[0]?.id ?? '')
    setOverridePriceID(prices.data?.items[0]?.id ?? '')
    setOverrideError('')
    setOverrideOpen(true)
  }

  function showEditOverride(item: UserPriceOverride) {
    const globalPrice = priceByIdentity.get(priceIdentity(item))
    setEditingOverride(item)
    setOverrideUserID(item.user_id)
    setOverridePriceID(globalPrice?.id ?? '')
    setOverrideError('')
    setOverrideOpen(true)
  }

  function submitPrice(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const multiplier = multiplierPPM(form.get('multiplier'))
    const input = priceMicrousd(form.get(priceType === 'text' ? 'input' : 'image_input'))
    const cached = priceMicrousd(form.get(priceType === 'text' ? 'cached' : 'image_cached'))
    const output = priceMicrousd(form.get(priceType === 'text' ? 'output' : 'image_output'))
    const longThreshold = priceType === 'text' ? Number(form.get('long_threshold')) : 0
    const longInput = priceType === 'text' ? priceMicrousd(form.get('long_input')) : 0
    const longCached = priceType === 'text' ? priceMicrousd(form.get('long_cached')) : 0
    const longOutput = priceType === 'text' ? priceMicrousd(form.get('long_output')) : 0
    const image = priceType === 'image' ? priceMicrousd(form.get('image')) : 0
    if (![input, cached, output, longThreshold, longInput, longCached, longOutput, image, multiplier].every(Number.isSafeInteger)) {
      setPriceError('价格或倍率格式无效')
      return
    }
    setPriceError('')
    savePrice.mutate({
      priceID: editingPrice?.id,
      body: {
        model: editingPrice?.model ?? String(form.get('model')).trim(),
        price_type: priceType,
        input_per_million_microusd: input,
        cached_input_per_million_microusd: cached,
        output_per_million_microusd: output,
        long_context_threshold_tokens: longThreshold,
        long_context_input_per_million_microusd: longInput,
        long_context_cached_input_per_million_microusd: longCached,
        long_context_output_per_million_microusd: longOutput,
        image_per_unit_microusd: image,
        image_size: priceType === 'image' ? (editingPrice?.image_size ?? String(form.get('image_size'))) : '',
        image_quality: priceType === 'image' ? (editingPrice?.image_quality ?? String(form.get('image_quality'))) : '',
        multiplier_ppm: multiplier,
        active: true,
      },
    })
  }

  function submitOverride(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!selectedOverridePrice || !overrideUserID) {
      setOverrideError('请选择用户和模型价格')
      return
    }
    const form = new FormData(event.currentTarget)
    const multiplier = multiplierPPM(form.get('multiplier'))
    if (!Number.isSafeInteger(multiplier)) {
      setOverrideError('倍率格式无效')
      return
    }
    setOverrideError('')
    saveOverride.mutate({
      user_id: overrideUserID,
      model: selectedOverridePrice.model,
      price_type: selectedOverridePrice.price_type,
      image_size: selectedOverridePrice.image_size,
      image_quality: selectedOverridePrice.image_quality,
      multiplier_ppm: multiplier,
    })
  }

  function confirmRemoveOverride(item: UserPriceOverride) {
    if (window.confirm(`确认停用 ${item.user_name} 对 ${item.model} 的专属倍率？停用后将恢复全局倍率。`)) {
      setOverrideError('')
      removeOverride.mutate(item.id)
    }
  }

  return (
    <div className="page">
      <header className="page-heading action-heading">
        <div><span className="eyebrow">计费规则</span><h1>模型价格</h1><p>维护全局价格，并按用户覆盖指定模型或图片规格的最终计费倍率。</p></div>
        <button className="button primary" onClick={showCreatePrice}><Plus size={17} /> 添加价格</button>
      </header>
      <div className="notice notice-warning"><TriangleAlert size={18} /> 修改全局价格会生成新版本并保留历史；用户专属倍率会覆盖对应规格的全局倍率。</div>

      <section className="panel">
        <div className="panel-heading"><div><h2>全局模型价格</h2><p>所有未设置专属倍率的用户按这里的生效价格结算。</p></div></div>
        {prices.isPending ? <Loading /> : prices.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(prices.error, '无法加载价格')} /></div>
        ) : !prices.data.items.length ? (
          <EmptyState title="还没有可用模型" description="添加第一条价格后，该模型才会出现在 /v1/models 并允许请求。" />
        ) : (
          <div className="table-scroll">
            <table>
              <thead><tr><th>类型</th><th>模型</th><th>计费规格</th><th>基准价格</th><th>倍率</th><th>折后价格</th><th>生效时间</th><th /></tr></thead>
              <tbody>{prices.data.items.map((price) => (
                <tr key={price.id}>
                  <td><span className={`price-kind ${price.price_type}`}>{price.price_type === 'image' ? <Image size={13} /> : <MessageSquareText size={13} />}{price.price_type === 'image' ? '图片' : '文本'}</span></td>
                  <td><span className="model-name">{price.model}</span></td>
                  <td>{price.price_type === 'image' ? <><strong>{price.image_size}</strong><small className="table-subtitle">{imageQualityLabel(price.image_quality)}</small></> : <><strong>Token</strong><small className="table-subtitle">每 100 万</small></>}</td>
                  <td>{price.price_type === 'image' ? <>{price.output_per_million_microusd > 0 ? <><span className="price-effective">文本输入 {formatUSD(price.input_per_million_microusd, 4)} / M</span>{price.model === 'gpt-image-2.5' ? <span className="price-effective">图片输入 {formatUSD(8_000_000, 4)} / M</span> : <span className="price-effective">缓存文本 {formatUSD(price.cached_input_per_million_microusd, 4)} / M</span>}<span className="price-effective">图片输出 {formatUSD(price.output_per_million_microusd, 4)} / M</span></> : null}<small className="table-subtitle">无 Token 计量时兼容价</small><span>{formatUSD(price.image_per_unit_microusd, 6)} / 张</span></> : <><small className="table-subtitle">标准上下文</small><span className="price-effective">输入 {formatUSD(price.input_per_million_microusd, 4)}</span><span className="price-effective">缓存 {formatUSD(price.cached_input_per_million_microusd, 4)}</span><span className="price-effective">输出 {formatUSD(price.output_per_million_microusd, 4)}</span>{price.long_context_threshold_tokens > 0 ? <><small className="table-subtitle">超过 {decimalFormatter.format(price.long_context_threshold_tokens)} 输入 Token</small><span className="price-effective">输入 {formatUSD(price.long_context_input_per_million_microusd, 4)}</span><span className="price-effective">缓存 {formatUSD(price.long_context_cached_input_per_million_microusd, 4)}</span><span className="price-effective">输出 {formatUSD(price.long_context_output_per_million_microusd, 4)}</span></> : null}</>}</td>
                  <td><strong>{formatMultiplier(price.multiplier_ppm)}</strong></td>
                  <td><EffectivePrice price={price} multiplier={price.multiplier_ppm} />{price.price_type === 'text' && price.long_context_threshold_tokens > 0 ? <><small className="table-subtitle">长上下文折后</small><EffectivePrice price={price} multiplier={price.multiplier_ppm} longContext /></> : null}</td>
                  <td>{formatDateTime(price.created_at)}</td>
                  <td><button className="button compact secondary" onClick={() => showEditPrice(price)}><Pencil size={14} /> 修改</button></td>
                </tr>
              ))}</tbody>
            </table>
          </div>
        )}
      </section>

      <section className="panel">
        <div className="panel-heading">
          <div><h2>用户专属倍率</h2><p>只覆盖所选用户和模型规格；未设置的价格继续使用全局倍率。</p></div>
          <button className="button compact secondary" disabled={!activeUsers.length || !prices.data?.items.length} onClick={showCreateOverride}><UserRoundCog size={15} /> 设置用户倍率</button>
        </div>
        {overrideError && !overrideOpen ? <div className="panel-notice"><ErrorNotice message={overrideError} /></div> : null}
        {overrides.isPending || users.isPending ? <Loading /> : overrides.isError || users.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(overrides.error ?? users.error, '无法加载用户专属倍率')} /></div>
        ) : !overrides.data.items.length ? (
          <EmptyState title="还没有用户专属倍率" description="设置后，该用户调用对应模型或图片规格时会使用专属倍率。" />
        ) : (
          <div className="table-scroll">
            <table>
              <thead><tr><th>用户</th><th>类型</th><th>模型与规格</th><th>全局倍率</th><th>专属倍率</th><th>专属价格</th><th>生效时间</th><th /></tr></thead>
              <tbody>{overrides.data.items.map((item) => {
                const globalPrice = priceByIdentity.get(priceIdentity(item))
                return (
                  <tr key={item.id}>
                    <td><strong>{item.user_name}</strong><small className="table-subtitle">{item.user_email}</small></td>
                    <td><span className={`price-kind ${item.price_type}`}>{item.price_type === 'image' ? <Image size={13} /> : <MessageSquareText size={13} />}{item.price_type === 'image' ? '图片' : '文本'}</span></td>
                    <td><span className="model-name">{item.model}</span><small className="table-subtitle">{item.price_type === 'image' ? `${item.image_size} · ${imageQualityLabel(item.image_quality)}` : 'Token · 每 100 万'}</small></td>
                    <td>{globalPrice ? formatMultiplier(globalPrice.multiplier_ppm) : '全局价格已停用'}</td>
                    <td><strong>{formatMultiplier(item.multiplier_ppm)}</strong></td>
                    <td>{globalPrice ? <EffectivePrice price={globalPrice} multiplier={item.multiplier_ppm} /> : '—'}</td>
                    <td>{formatDateTime(item.created_at)}</td>
                    <td><div className="table-actions"><button className="button compact secondary" disabled={!globalPrice} onClick={() => showEditOverride(item)}><Pencil size={14} /> 修改</button><button className="button compact danger" disabled={removeOverride.isPending} onClick={() => confirmRemoveOverride(item)}><Trash2 size={14} /> 停用</button></div></td>
                  </tr>
                )
              })}</tbody>
            </table>
          </div>
        )}
      </section>

      {priceOpen && <Modal
        title={editingPrice ? '修改模型价格' : '添加模型价格'}
        description={editingPrice ? '保存后生成新版本，旧价格会保留为历史记录。' : '先选择计费类型，再填写对应的价格字段。'}
        onClose={() => setPriceOpen(false)}
      >
        <form key={editingPrice?.id ?? `create-${priceType}`} className="stack-form" onSubmit={submitPrice}>
          {priceError && <ErrorNotice message={priceError} />}
          {!editingPrice ? <div className="price-type-picker" role="group" aria-label="价格类型">
            <button type="button" className={priceType === 'text' ? 'active' : ''} onClick={() => setPriceType('text')}><MessageSquareText size={17} /><span><strong>文本模型</strong><small>按输入与输出 Token</small></span></button>
            <button type="button" className={priceType === 'image' ? 'active' : ''} onClick={() => setPriceType('image')}><Image size={17} /><span><strong>图片模型</strong><small>按图片输出 Token</small></span></button>
          </div> : <div className="fixed-sku"><span>正在修改</span><strong>{priceOptionLabel(editingPrice)}</strong><small>模型和计费规格保持不变，只修改价格与倍率。</small></div>}
          {!editingPrice ? <label>精确模型名称<input name="model" required maxLength={120} defaultValue={priceType === 'image' ? 'gpt-image-2' : ''} placeholder="从 OpenAI 官方文档复制" /></label> : null}
          {priceType === 'text' ? <>
            <div className="form-grid"><label>基准输入价格<input name="input" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.input_per_million_microusd) : undefined} required /></label><label>基准缓存输入价格<input name="cached" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.cached_input_per_million_microusd) : undefined} required /></label></div>
            <label>基准输出价格<input name="output" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.output_per_million_microusd) : undefined} required /></label>
            <label>长上下文阈值（输入 Token）<input name="long_threshold" type="number" min={0} step={1} defaultValue={editingPrice?.long_context_threshold_tokens ?? 0} required /><small>0 表示没有长上下文第二档；OpenAI 当前部分模型为 272000。</small></label>
            <div className="form-grid"><label>长上下文输入价格<input name="long_input" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.long_context_input_per_million_microusd) : 0} required /></label><label>长上下文缓存输入价格<input name="long_cached" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.long_context_cached_input_per_million_microusd) : 0} required /></label></div>
            <label>长上下文输出价格<input name="long_output" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.long_context_output_per_million_microusd) : 0} required /></label>
          </> : <>
            {!editingPrice ? <div className="form-grid"><label>倍率参考规格<select name="image_size" defaultValue="1024x1024">{imagePriceSizes.map((size) => <option key={size.value} value={size.value}>{size.label}</option>)}</select><small>自定义画布按方向匹配这里的倍率；实际费用按输出 Token 计算。</small></label><label>生成质量<select name="image_quality" defaultValue="medium">{imageQualities.map((quality) => <option key={quality.value} value={quality.value}>{quality.label}</option>)}</select></label></div> : null}
            <div className="form-grid"><label>文本输入（USD / 100万 Token）<input name="image_input" type="number" min={0.000001} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.input_per_million_microusd) : 5} required /></label><label>缓存文本输入（USD / 100万 Token）<input name="image_cached" type="number" min={0} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.cached_input_per_million_microusd) : 1.25} required /></label></div>
            {editingPrice?.model === 'gpt-image-2.5' && <small>直接调用图片接口不享受缓存折扣。参考图输入按 $8 / 100 万 Token 计费，统一应用倍率。</small>}
            <label>图片输出（USD / 100万 Token）<input name="image_output" type="number" min={0.000001} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.output_per_million_microusd) : 30} required /><small>GPT Image 2 和 2.5 标准图片输出价为 $30 / 100 万 Token。</small></label>
            <label>兼容回退单张价（USD）<input name="image" type="number" min={0.000001} step="0.000001" defaultValue={editingPrice ? inputPrice(editingPrice.image_per_unit_microusd) : 0.053} required /><small>GPT Image 2.5 用此价格预留额度，用量不完整时按此价结算。GPT Image 2 缺少用量时优先按画布估算。</small></label>
          </>}
          <label>计费倍率<input name="multiplier" type="number" min={0.000001} max={100} step="0.000001" defaultValue={editingPrice ? editingPrice.multiplier_ppm / multiplierScale : 1} required /><small>0.5 表示 5 折，1 表示原价，1.2 表示原价的 1.2 倍。</small></label>
          <div className="modal-actions"><button type="button" className="button secondary" onClick={() => setPriceOpen(false)}>取消</button><button className="button primary" disabled={savePrice.isPending}><CircleDollarSign size={16} /> {savePrice.isPending ? '保存中…' : editingPrice ? '保存新版本' : '启用此价格'}</button></div>
        </form>
      </Modal>}

      {overrideOpen && <Modal
        title={editingOverride ? '修改用户专属倍率' : '设置用户专属倍率'}
        description="专属倍率会替代该用户在对应模型规格上的全局倍率。"
        onClose={() => setOverrideOpen(false)}
      >
        <form key={editingOverride?.id ?? 'create-override'} className="stack-form" onSubmit={submitOverride}>
          {overrideError && <ErrorNotice message={overrideError} />}
          <label>用户<select value={overrideUserID} disabled={Boolean(editingOverride)} onChange={(event) => setOverrideUserID(event.target.value)}>{activeUsers.map((user) => <option key={user.id} value={user.id}>{user.name} · {user.email}</option>)}</select></label>
          <label>模型价格<select value={overridePriceID} disabled={Boolean(editingOverride)} onChange={(event) => setOverridePriceID(event.target.value)}>{prices.data?.items.map((price) => <option key={price.id} value={price.id}>{priceOptionLabel(price)}</option>)}</select></label>
          {selectedOverridePrice ? <div className="fixed-sku"><span>当前全局倍率</span><strong>{formatMultiplier(selectedOverridePrice.multiplier_ppm)}</strong><small>下面的专属倍率保存后会直接覆盖它，不会与它相乘。</small></div> : null}
          <label>用户专属倍率<input name="multiplier" type="number" min={0.000001} max={100} step="0.000001" defaultValue={editingOverride ? editingOverride.multiplier_ppm / multiplierScale : 1} required /><small>例如填写 0.8，该用户最终按基准价的 0.8 倍计费。</small></label>
          <div className="modal-actions"><button type="button" className="button secondary" onClick={() => setOverrideOpen(false)}>取消</button><button className="button primary" disabled={saveOverride.isPending || !selectedOverridePrice || !overrideUserID}><UserRoundCog size={16} /> {saveOverride.isPending ? '保存中…' : '保存专属倍率'}</button></div>
        </form>
      </Modal>}
    </div>
  )
}
