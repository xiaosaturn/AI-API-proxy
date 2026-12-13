import { useQuery } from '@tanstack/react-query'
import { BadgePercent, Image, MessageSquareText, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { imageQualityLabel } from '../lib/imageSpecs'
import type { EffectivePriceMultiplier } from '../types'

const multiplierScale = 1_000_000
const decimalFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 6 })

function formatMultiplier(value: number) {
  const multiplier = value / multiplierScale
  const label = `${decimalFormatter.format(multiplier)} 倍`
  if (multiplier === 1) return `${label}（原价）`
  if (multiplier < 1) return `${label}（${decimalFormatter.format(multiplier * 10)} 折）`
  return label
}

const sourceLabels: Record<EffectivePriceMultiplier['source'], string> = {
  platform: '平台倍率',
  user: '个人专属倍率',
  organization: '公司专属倍率',
}

export function PricingPage() {
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState<'all' | 'text' | 'image'>('all')
  const prices = useQuery({
    queryKey: ['effective-prices'],
    queryFn: () => apiFetch<{ items: EffectivePriceMultiplier[] }>('/api/prices'),
  })
  const items = useMemo(() => {
    const keyword = query.trim().toLowerCase()
    return (prices.data?.items ?? []).filter((item) =>
      (kind === 'all' || item.price_type === kind) &&
      (!keyword || item.model.toLowerCase().includes(keyword) || item.image_size.includes(keyword)),
    )
  }, [kind, prices.data?.items, query])

  if (prices.isPending) return <Loading label="正在加载计费倍率" />
  if (prices.isError) return <ErrorNotice message="无法加载计费倍率，请稍后重试" />

  return (
    <div className="page">
      <header className="page-heading">
        <span className="eyebrow">计费规则</span>
        <h1>我的计费倍率</h1>
        <p>这里展示你当前实际生效的倍率。最终费用按照模型基准价格乘以下方倍率计算。</p>
      </header>

      <section className="pricing-explanation">
        <div className="pricing-explanation-icon"><BadgePercent size={25} /></div>
        <div><strong>倍率说明</strong><span>1 倍为基准价，0.5 倍代表按基准价的 5 折结算。个人或公司专属倍率会在这里直接显示。</span></div>
      </section>

      <section className="panel">
        <div className="pricing-toolbar">
          <label className="pricing-search"><Search size={17} /><input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索模型或图片尺寸" /></label>
          <div className="pricing-tabs" role="group" aria-label="价格类型">
            <button type="button" className={kind === 'all' ? 'active' : ''} onClick={() => setKind('all')}>全部</button>
            <button type="button" className={kind === 'text' ? 'active' : ''} onClick={() => setKind('text')}>文本</button>
            <button type="button" className={kind === 'image' ? 'active' : ''} onClick={() => setKind('image')}>图片</button>
          </div>
        </div>
        {items.length ? (
          <div className="table-scroll">
            <table>
              <thead><tr><th>模型</th><th>计费类型</th><th>规格</th><th>实际生效倍率</th><th>倍率来源</th></tr></thead>
              <tbody>{items.map((item) => (
                <tr key={`${item.model}-${item.price_type}-${item.image_size}-${item.image_quality}`}>
                  <td><strong className="model-name">{item.model}</strong></td>
                  <td><span className={`price-kind ${item.price_type}`}>{item.price_type === 'text' ? <MessageSquareText size={14} /> : <Image size={14} />}{item.price_type === 'text' ? '文本 Token' : '图片'}</span></td>
                  <td>{item.price_type === 'text' ? <span className="pricing-muted">按 Token 计费</span> : <><strong>{item.image_size}</strong><small className="table-subtitle">{imageQualityLabel(item.image_quality)}</small></>}</td>
                  <td><strong className="multiplier-value">{formatMultiplier(item.multiplier_ppm)}</strong></td>
                  <td><span className={`multiplier-source ${item.source}`}>{sourceLabels[item.source]}</span></td>
                </tr>
              ))}</tbody>
            </table>
          </div>
        ) : <EmptyState title="没有匹配的计费倍率" description="请调整搜索条件，或联系管理员确认模型价格配置。" />}
      </section>
    </div>
  )
}
