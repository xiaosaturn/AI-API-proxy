import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Eye, EyeOff, ImagePlus, RefreshCcw, ShieldAlert, Trash2, TriangleAlert } from 'lucide-react'
import { useMemo, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { Modal } from '../components/Modal'
import { publicAPIBaseURL } from '../config'
import { formatDateTime, formatUSD } from '../lib/format'
import { imageDimensionLimits, imageFormats, imageOutputTokens, imagePricingSize, imageQualities, imageQualityLabel, imageTargetPresetGroups, imageTargetPresets, imageUpstreamSize, parseImageSize } from '../lib/imageSpecs'
import type { ModelPrice, SingleUseImageKey } from '../types'

function errorMessage(reason: unknown, fallback: string) {
  return reason instanceof APIError ? reason.message : fallback
}

function displayState(key: SingleUseImageKey) {
  if (key.state === 'unused' && key.key_status === 'revoked') return { className: 'status-revoked', label: '已吊销' }
  if (key.state === 'unused' && key.expires_at && new Date(key.expires_at).getTime() <= Date.now()) return { className: 'status-expired', label: '已过期' }
  return {
    unused: { className: 'status-active', label: '待使用' },
    processing: { className: 'status-reserved', label: '生成中' },
    consumed: { className: 'status-completed', label: '已使用' },
    reconcile: { className: 'status-reconcile', label: '待核对' },
    revoked: { className: 'status-revoked', label: '已吊销' },
  }[key.state]
}

function effectiveImageTokenPrice(price: ModelPrice, outputTokens: number) {
  const base = Math.ceil((outputTokens * price.output_per_million_microusd) / 1_000_000)
  return Math.ceil((base * price.multiplier_ppm) / 1_000_000)
}

function effectiveFixedTotalPrice(price: ModelPrice, count: number) {
  return Math.ceil((price.image_per_unit_microusd * count * price.multiplier_ppm) / 1_000_000)
}

export function AdminImageKeysPage() {
  const client = useQueryClient()
  const [createOpen, setCreateOpen] = useState(false)
  const [created, setCreated] = useState<{ key: SingleUseImageKey; secret: string } | null>(null)
  const [revealed, setRevealed] = useState<Record<string, string>>({})
  const [copied, setCopied] = useState('')
  const [error, setError] = useState('')
  const [selectedWidth, setSelectedWidth] = useState('1024')
  const [selectedHeight, setSelectedHeight] = useState('1024')
  const [selectedQuality, setSelectedQuality] = useState('medium')
  const [selectedCount, setSelectedCount] = useState(1)
  const [selectedFormat, setSelectedFormat] = useState('png')

  const keys = useQuery({ queryKey: ['admin-image-keys'], queryFn: () => apiFetch<{ items: SingleUseImageKey[] }>('/api/admin/image-keys') })
  const prices = useQuery({ queryKey: ['prices'], queryFn: () => apiFetch<{ items: ModelPrice[] }>('/api/admin/prices') })
  const create = useMutation({
    mutationFn: (body: { order_reference: string; expires_in_days: number; image_size: string; quality: string; image_count: number; output_format: string }) =>
      apiFetch<{ key: SingleUseImageKey; secret: string }>('/api/admin/image-keys', { method: 'POST', body: JSON.stringify(body) }),
    onSuccess: (result) => {
      setCreateOpen(false)
      setCreated(result)
      void client.invalidateQueries({ queryKey: ['admin-image-keys'] })
    },
    onError: (reason) => setError(errorMessage(reason, '创建图片 Key 失败')),
  })
  const reveal = useMutation({
    mutationFn: (id: string) => apiFetch<{ secret: string }>(`/api/keys/${id}/reveal`, { method: 'POST' }),
    onSuccess: (result, id) => setRevealed((current) => ({ ...current, [id]: result.secret })),
    onError: (reason) => setError(errorMessage(reason, '无法查看密钥')),
  })
  const revoke = useMutation({
    mutationFn: (id: string) => apiFetch<void>(`/api/admin/image-keys/${id}`, { method: 'DELETE' }),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['admin-image-keys'] }),
    onError: (reason) => setError(errorMessage(reason, '吊销失败')),
  })
  const resolve = useMutation({
    mutationFn: (input: { id: string; action: 'retry' | 'consume' }) => apiFetch(`/api/admin/image-keys/${input.id}/resolve`, { method: 'POST', body: JSON.stringify({ action: input.action }) }),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['admin-image-keys'] }),
    onError: (reason) => setError(errorMessage(reason, '人工核对处理失败')),
  })

  const totals = useMemo(() => {
    const items = keys.data?.items ?? []
    return {
      unused: items.filter((key) => displayState(key).label === '待使用').length,
      consumed: items.filter((key) => key.state === 'consumed').length,
      reconcile: items.filter((key) => key.state === 'reconcile').length,
    }
  }, [keys.data?.items])

  const selectedSize = `${selectedWidth}x${selectedHeight}`
  const parsedSize = parseImageSize(selectedSize)
  const outputPixels = parsedSize ? parsedSize.width * parsedSize.height * selectedCount : 0
  const sizeAndCountValid = Boolean(parsedSize) && outputPixels <= 50_000_000
  const billingSize = parsedSize ? imagePricingSize(parsedSize.value) : ''
  const upstreamSize = parsedSize ? imageUpstreamSize(parsedSize.value) : ''
  const outputTokensPerImage = upstreamSize ? imageOutputTokens(upstreamSize, selectedQuality) : 0
  const estimatedOutputTokens = outputTokensPerImage * selectedCount
  const matchedPrice = prices.data?.items.find((price) => price.price_type === 'image' && price.model === 'gpt-image-2' && price.image_size === billingSize && price.image_quality === selectedQuality)
  const tokenPriced = Boolean(matchedPrice && matchedPrice.output_per_million_microusd > 0 && estimatedOutputTokens > 0)
  const estimatedCost = matchedPrice
    ? tokenPriced
      ? effectiveImageTokenPrice(matchedPrice, estimatedOutputTokens)
      : effectiveFixedTotalPrice(matchedPrice, selectedCount)
    : 0
  const estimatedUnitCost = selectedCount > 0 ? Math.ceil(estimatedCost / selectedCount) : 0

  function showCreate() {
    setError('')
    setSelectedWidth('1024')
    setSelectedHeight('1024')
    setSelectedQuality('medium')
    setSelectedCount(1)
    setSelectedFormat('png')
    setCreateOpen(true)
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setError('')
    if (!sizeAndCountValid) {
		setError('图片宽和高都必须是 16 的倍数并位于 256–4096 px，且单次输出总像素不能超过 5000 万。')
      return
    }
    create.mutate({
      order_reference: String(form.get('order_reference')).trim(),
      expires_in_days: Number(form.get('expires_in_days')),
      image_size: selectedSize,
      quality: selectedQuality,
      image_count: selectedCount,
      output_format: selectedFormat,
    })
  }

  function toggleReveal(key: SingleUseImageKey) {
    if (revealed[key.id]) {
      setRevealed((current) => {
        const next = { ...current }
        delete next[key.id]
        return next
      })
    } else {
      reveal.mutate(key.id)
    }
  }

  async function copyText(text: string, id: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(id)
    } catch {
      setError('复制失败，请手动选择内容复制')
    }
  }

  const imageEndpoint = `${publicAPIBaseURL}/images/generations`
  const deliveryText = created ? `API URL: ${imageEndpoint}\nAPI Key: ${created.secret}\n模型: ${created.key.model}\n规格: ${created.key.image_size} / ${created.key.quality} / ${created.key.output_format.toUpperCase()} / ${created.key.image_count} 张\n有效期: ${formatDateTime(created.key.expires_at)}\n说明: 请求成功后 Key 失效；明确失败时可继续重试。` : ''

  return (
    <div className="page">
      <header className="page-heading action-heading">
        <div><span className="eyebrow">闲鱼图片服务</span><h1>一次性图片 Key</h1><p>宽高可按订单任意设置，系统会生成并处理为精确像素，创建后规格不可扩大。</p></div>
        <button className="button primary" onClick={showCreate}><ImagePlus size={17} /> 新建订单 Key</button>
      </header>
      <div className="notice notice-neutral"><ShieldAlert size={18} /> 创建时按官方输出 Token 公式冻结折后总价；收到全部有效图片并完成结算后 Key 才会失效。<Link to="/console/admin/prices">管理图片价格</Link></div>
      {error && <ErrorNotice message={error} />}

      <section className="sales-summary" aria-label="图片 Key 概览">
        <div><span>待使用</span><strong>{totals.unused}</strong></div><div><span>已完成</span><strong>{totals.consumed}</strong></div><div className={totals.reconcile ? 'needs-attention' : ''}><span>待人工核对</span><strong>{totals.reconcile}</strong></div><div><span>可选规格</span><strong className="summary-sku">1–10 张</strong></div>
      </section>

      <section className="panel">
        <div className="panel-heading"><div><h2>订单 Key</h2><p>完整 Key 可持续查看；订单编号不可重复。</p></div></div>
        {keys.isPending ? <Loading label="正在加载订单 Key" /> : keys.isError ? <div className="panel-notice"><ErrorNotice message={errorMessage(keys.error, '无法加载订单 Key')} /></div> : !keys.data.items.length ? <EmptyState title="还没有图片订单 Key" description="客户下单后，在这里选择交付规格并生成 Key。" /> : <div className="table-scroll"><table>
          <thead><tr><th>订单</th><th>密钥</th><th>规格</th><th>状态</th><th>有效期 / 完成</th><th>冻结成本</th><th /></tr></thead>
          <tbody>{keys.data.items.map((key) => {
            const state = displayState(key)
            const secret = revealed[key.id]
            const isExpired = state.label === '已过期'
            return <tr key={key.id}>
              <td><strong>{key.order_reference}</strong><small className="table-subtitle">{formatDateTime(key.created_at)}</small></td>
              <td><div className="sales-key-value"><code>{secret ?? `${key.prefix}••••••••${key.suffix}`}</code><button className="icon-button small" title={secret ? '隐藏完整 Key' : '查看完整 Key'} onClick={() => toggleReveal(key)}>{secret ? <EyeOff size={15} /> : <Eye size={15} />}</button>{secret ? <button className="icon-button small" title="复制完整 Key" onClick={() => void copyText(secret, key.id)}>{copied === key.id ? <Check size={15} /> : <Copy size={15} />}</button> : null}</div></td>
              <td><span className="sku-line">{key.image_size} · {key.image_count} 张</span><small className="table-subtitle">{imageQualityLabel(key.quality)} · {key.output_format.toUpperCase()}</small></td>
              <td><span className={`status ${state.className}`}>{state.label}</span>{key.error_code ? <small className="table-subtitle">{key.error_code}</small> : null}</td>
              <td>{key.consumed_at ? formatDateTime(key.consumed_at) : formatDateTime(key.expires_at)}</td>
              <td>{formatUSD(key.max_cost_microusd, 6)}{key.state === 'consumed' && key.cost_microusd !== key.max_cost_microusd ? <small className="table-subtitle">实扣 {formatUSD(key.cost_microusd, 6)}</small> : null}</td>
              <td><div className="table-actions">{key.state === 'reconcile' ? <><button className="button compact secondary" onClick={() => { if (window.confirm('确认上游未成功出图，并恢复该 Key 继续重试？')) resolve.mutate({ id: key.id, action: 'retry' }) }}><RefreshCcw size={14} /> 恢复重试</button><button className="button compact secondary" onClick={() => { if (window.confirm('确认上游已经成功返回全部图片？系统将按创建 Key 时冻结的总价结算。')) resolve.mutate({ id: key.id, action: 'consume' }) }}><Check size={14} /> 确认已用</button></> : null}{key.state === 'unused' && !isExpired ? <button className="icon-button danger" title="吊销 Key" onClick={() => { if (window.confirm(`确认吊销订单 ${key.order_reference} 的 Key？`)) revoke.mutate(key.id) }}><Trash2 size={16} /></button> : null}</div></td>
            </tr>
          })}</tbody>
        </table></div>}
      </section>

      {createOpen ? <Modal title="新建一次性图片 Key" description="目标宽高可在 256–4096 px 之间设置，宽和高都必须是 16 的倍数。" onClose={() => setCreateOpen(false)}><form className="stack-form" onSubmit={submit}>
        {error ? <ErrorNotice message={error} /> : null}
        <label>闲鱼订单编号<input name="order_reference" minLength={2} maxLength={120} required autoFocus placeholder="例如：XY-20260821-001" /></label>
        <label>常用目标尺寸<select value={imageTargetPresets.some((size) => size.value === selectedSize) ? selectedSize : 'custom'} onChange={(event) => {
          if (event.target.value === 'custom') return
          const size = parseImageSize(event.target.value)
          if (!size) return
          setSelectedWidth(String(size.width))
          setSelectedHeight(String(size.height))
        }}>{imageTargetPresetGroups.map((group) => <optgroup key={group.name} label={group.label}>{group.sizes.map((size) => <option key={size.value} value={size.value}>{size.scene} · {size.value.replace('x', ' × ')}</option>)}</optgroup>)}<option value="custom">自定义宽高</option></select></label>
        <div className="form-grid image-dimension-fields"><label>目标宽度（px）<input type="number" inputMode="numeric" min={imageDimensionLimits.min} max={imageDimensionLimits.max} step={imageDimensionLimits.step} value={selectedWidth} onChange={(event) => setSelectedWidth(event.target.value)} required /></label><label>目标高度（px）<input type="number" inputMode="numeric" min={imageDimensionLimits.min} max={imageDimensionLimits.max} step={imageDimensionLimits.step} value={selectedHeight} onChange={(event) => setSelectedHeight(event.target.value)} required /></label></div>
        <div className="form-grid"><label>生成质量<select value={selectedQuality} onChange={(event) => setSelectedQuality(event.target.value)}>{imageQualities.map((quality) => <option key={quality.value} value={quality.value}>{quality.label}</option>)}</select></label><label>输出格式<select value={selectedFormat} onChange={(event) => setSelectedFormat(event.target.value)}>{imageFormats.map((format) => <option key={format.value} value={format.value}>{format.label}</option>)}</select></label></div>
        <div className="form-grid"><label>图片数量<input type="number" min={1} max={10} step={1} value={selectedCount} onChange={(event) => setSelectedCount(Number(event.target.value))} required /></label><label>有效天数<input name="expires_in_days" type="number" min={1} max={365} defaultValue={7} required /></label></div>
        {!sizeAndCountValid ? <div className="notice notice-warning inline-notice"><TriangleAlert size={17} /> 宽和高都必须是 16 的倍数并位于 256–4096 px，且图片数量 × 单张像素不能超过 5000 万。</div> : matchedPrice ? <div className="fixed-sku"><span>本单冻结价格</span><strong>约单张 {formatUSD(estimatedUnitCost, 6)} × {selectedCount} 张 = {formatUSD(estimatedCost, 6)}</strong><small>交付 {selectedSize} · 上游画布 {upstreamSize} · 预计图片输出 {estimatedOutputTokens.toLocaleString('zh-CN')} Token</small><small>倍率参考 {billingSize} · {imageQualityLabel(selectedQuality)} · {selectedFormat.toUpperCase()}{tokenPriced ? '' : ' · 当前使用兼容单张价'}</small></div> : <div className="notice notice-warning inline-notice"><TriangleAlert size={17} /> 匹配的倍率参考规格 {billingSize || '—'} 尚未配置价格，请先去“模型价格”添加。</div>}
        <div className="modal-actions"><button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button><button className="button primary" disabled={create.isPending || !matchedPrice || !sizeAndCountValid}>{create.isPending ? '生成中…' : '生成 Key'}</button></div>
      </form></Modal> : null}

      {created ? <Modal title="订单 Key 已生成" description="可直接复制下面的交付信息发给客户；后台之后仍可查看完整 Key。" onClose={() => setCreated(null)}><div className="delivery-box"><div><span>API URL</span><code>{imageEndpoint}</code></div><div><span>API Key</span><code>{created.secret}</code></div><div><span>交付规格</span><p>{created.key.image_size} · {imageQualityLabel(created.key.quality)} · {created.key.output_format.toUpperCase()} · {created.key.image_count} 张</p></div><div><span>使用规则</span><p>成功返回全部 {created.key.image_count} 张图片后失效；明确失败可继续请求。</p></div></div><div className="modal-actions"><button className="button secondary" onClick={() => void copyText(deliveryText, 'delivery')}>{copied === 'delivery' ? <Check size={16} /> : <Copy size={16} />} {copied === 'delivery' ? '已复制' : '复制交付信息'}</button><button className="button primary" onClick={() => setCreated(null)}>完成</button></div></Modal> : null}
    </div>
  )
}
