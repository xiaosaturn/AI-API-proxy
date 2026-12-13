import {
  AlertCircle,
  ArrowLeft,
  Check,
  Download,
  Eye,
  EyeOff,
  FileArchive,
  ImagePlus,
  KeyRound,
  LoaderCircle,
  Plus,
  RefreshCcw,
  ShieldCheck,
  Sparkles,
  Trash2,
  Upload,
  WandSparkles,
  X,
} from 'lucide-react'
import { type CSSProperties, type ChangeEvent, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { ThemeToggle } from '../components/ThemeProvider'
import {
  buildStudioCards,
  downloadBlob,
  normalizeStudioCustomSize,
  renderStudioCard,
  studioOutputSize,
  studioSamples,
  studioThemes,
  type StudioCard,
  type StudioContentKind,
  type StudioCustomSize,
  type StudioDraft,
  type StudioPlatform,
  type StudioThemeDefinition,
} from '../lib/contentStudio'

const imageEndpoint = '/api/public/images/generations'
// The backend owns the five-minute deadline; the browser keeps a small margin
// so it can receive the backend's structured timeout response.
const requestTimeoutMs = (5 * 60 + 15) * 1000
const maxContentPoints = 10
const customSizePresets: Array<StudioCustomSize & { label: string }> = [
	{ label: '1:1', width: 1024, height: 1024 },
	{ label: '3:4', width: 768, height: 1024 },
	{ label: '16:9', width: 1536, height: 864 },
	{ label: '公众号封面', width: 2016, height: 864 },
]
const defaultVisuals: Record<StudioContentKind, string> = {
  commerce: '/studio-assets/portable-blender.webp',
  education: '/studio-assets/fractions-learning.webp',
}

type ImageAPIResponse = {
  data?: Array<{ b64_json?: string; url?: string }>
}

type ImageAPIError = {
  error?: { code?: string; type?: string; message?: string }
}

type PreviewCardProps = {
  card: StudioCard
  index: number
  total: number
  platform: StudioPlatform
  customSize: StudioCustomSize
  theme: StudioThemeDefinition
  visual: string
  compact?: boolean
}

function PreviewCard({ card, index, total, platform, customSize, theme, visual, compact = false }: PreviewCardProps) {
  const outputSize = studioOutputSize(platform, index, customSize)
  const aspectRatio = outputSize.width / outputSize.height
  const customPreviewWidth = platform === 'custom' && !compact
    ? `min(100%, ${Math.round(Math.min(620, 520 * aspectRatio))}px)`
    : undefined
  const style = {
    '--studio-card-bg': theme.background,
    '--studio-card-surface': theme.surface,
    '--studio-card-accent': theme.accent,
    '--studio-card-ink': theme.ink,
    '--studio-card-muted': theme.muted,
    aspectRatio: `${outputSize.width} / ${outputSize.height}`,
    width: customPreviewWidth,
  } as CSSProperties
  return (
    <div className={`studio-artboard ${platform}${aspectRatio >= 1.25 ? ' wide' : ''} ${card.layout}${compact ? ' compact' : ''}`} style={style}>
      <img src={visual} alt="" aria-hidden="true" />
      <div className="studio-artboard-fade" />
      <div className="studio-artboard-copy">
        <div className="studio-artboard-meta"><span>{card.kicker}</span><strong>{String(index + 1).padStart(2, '0')} / {String(total).padStart(2, '0')}</strong></div>
        <h2>{card.title}</h2>
        <p>{card.body}</p>
        <i />
        <small>{card.label}</small>
      </div>
    </div>
  )
}

function parseImageResponse(payload: ImageAPIResponse) {
  return (payload.data ?? []).map((item) => {
    const remoteURL = item.url?.trim()
    if (remoteURL) {
      const parsed = new URL(remoteURL)
      return parsed.protocol === 'https:' ? parsed.toString() : ''
    }
    const base64 = item.b64_json?.replace(/\s/g, '')
    if (!base64) return ''
    const binary = window.atob(base64)
    const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0))
    return URL.createObjectURL(new Blob([bytes], { type: 'image/png' }))
  }).filter(Boolean)
}

function revokeTemporaryImage(source: string) {
  if (source.startsWith('blob:')) URL.revokeObjectURL(source)
}

function generationError(code: string, fallback: string) {
  switch (code) {
    case 'invalid_api_key': return 'Key 无效或已失效，请核对后重试。'
    case 'key_already_used': return '这个一次性 Key 已成功使用，不能再次生成。'
    case 'key_in_use': return '这个 Key 已有请求正在处理中，请勿重复提交。'
    case 'key_needs_review': return '上次请求结果需要卖家核对，请联系卖家处理。'
    case 'image_publish_failed': return '图片已生成但上传图片存储失败，请联系卖家核对。'
    case 'rate_limit_exceeded': return '请求过于频繁，请稍后再试。'
    case 'channel_unavailable': return 'AI 视觉素材服务暂时不可用，请稍后重试。'
    default: return fallback || 'AI 视觉素材生成失败，请稍后重试。'
  }
}

function visualPrompt(draft: StudioDraft, platform: StudioPlatform, customSize: StudioCustomSize, kind: StudioContentKind, theme: StudioThemeDefinition) {
  const destination = platform === 'xiaohongshu'
    ? '小红书竖版图文套图'
    : platform === 'wechat'
      ? '公众号封面和正文配图'
      : `${customSize.width}×${customSize.height} 自定义图文套图`
  const subject = kind === 'commerce' ? '电商商品商业视觉' : '中小学教育主题插画'
  const composition = platform === 'xiaohongshu' || (platform === 'custom' && customSize.width <= customSize.height)
    ? '构图：竖版或方形构图，核心主体放在画面右侧，中左区域保留充足排版空间。'
    : '构图：横版构图，核心主体放在右侧，左侧保留充足排版空间。'
  return [
    `用途：${destination}的${subject}素材。`,
    `主题：${draft.title}。内容方向：${draft.subtitle}。`,
    `关键元素：${draft.points.join('、')}。`,
    `视觉：${theme.label}，主色接近${theme.background}，画面高级、干净、真实。`,
    composition,
    '限制：画面中不要出现任何文字、字母、数字、商标、品牌标识或水印；不要生成排版成品，只生成可供后期排版的主体和背景素材。',
  ].join('\n')
}

export function ContentStudioPage() {
  const [platform, setPlatform] = useState<StudioPlatform>('xiaohongshu')
	const [customSizeInput, setCustomSizeInput] = useState({ width: '1024', height: '1024' })
  const [kind, setKind] = useState<StudioContentKind>('commerce')
  const [draft, setDraft] = useState<StudioDraft>(studioSamples.commerce)
  const [themeID, setThemeID] = useState<StudioThemeDefinition['id']>('fresh')
  const [selectedCard, setSelectedCard] = useState(0)
  const [mobilePanel, setMobilePanel] = useState<'edit' | 'preview'>('preview')
  const [apiKey, setAPIKey] = useState('')
  const [showKey, setShowKey] = useState(false)
  const [generatedVisuals, setGeneratedVisuals] = useState<string[]>([])
  const [uploadedVisual, setUploadedVisual] = useState('')
  const [isGenerating, setIsGenerating] = useState(false)
  const [isExporting, setIsExporting] = useState(false)
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const generatedVisualsRef = useRef<string[]>([])
  const uploadedVisualRef = useRef('')

  const cards = useMemo(() => buildStudioCards(draft, platform, kind), [draft, platform, kind])
  const theme = studioThemes.find((item) => item.id === themeID) ?? studioThemes[0]
  const customSize = normalizeStudioCustomSize({ width: Number(customSizeInput.width), height: Number(customSizeInput.height) })
  const currentIndex = Math.min(selectedCard, cards.length - 1)
  const visualForCard = (index: number) => uploadedVisual || generatedVisuals[index % Math.max(1, generatedVisuals.length)] || defaultVisuals[kind]
  const outputSpec = studioOutputSize(platform, currentIndex, customSize)

  useEffect(() => {
    generatedVisualsRef.current = generatedVisuals
  }, [generatedVisuals])

  useEffect(() => {
    uploadedVisualRef.current = uploadedVisual
  }, [uploadedVisual])

  useEffect(() => () => {
    generatedVisualsRef.current.forEach(revokeTemporaryImage)
    if (uploadedVisualRef.current) URL.revokeObjectURL(uploadedVisualRef.current)
  }, [])

  const chooseKind = (nextKind: StudioContentKind) => {
    setKind(nextKind)
    setDraft(studioSamples[nextKind])
    setSelectedCard(0)
    setError('')
    setSuccess('')
  }

  const choosePlatform = (nextPlatform: StudioPlatform) => {
    setPlatform(nextPlatform)
    setSelectedCard(0)
    setError('')
    setSuccess('')
  }

  const updatePoint = (index: number, value: string) => {
    setDraft((current) => {
      const points = [...current.points]
      points[index] = value
      return { ...current, points }
    })
  }

  const addPoint = () => {
    setDraft((current) => current.points.length >= maxContentPoints
      ? current
      : { ...current, points: [...current.points, ''] })
    setSuccess('已增加一个内容要点，套图页数会自动更新。')
    setError('')
  }

  const removePoint = (index: number) => {
    setDraft((current) => current.points.length <= 1
      ? current
      : { ...current, points: current.points.filter((_, pointIndex) => pointIndex !== index) })
    setSelectedCard(0)
    setSuccess('已删除内容要点，套图页数已自动更新。')
    setError('')
  }

  const updateCustomSize = (dimension: 'width' | 'height', value: string) => {
    if (!/^\d{0,4}$/.test(value)) return
    setCustomSizeInput((current) => ({ ...current, [dimension]: value }))
  }

  const commitCustomSize = (dimension: 'width' | 'height') => {
    setCustomSizeInput((current) => ({ ...current, [dimension]: String(customSize[dimension]) }))
  }

  const applyCustomSizePreset = (size: StudioCustomSize) => {
    setCustomSizeInput({ width: String(size.width), height: String(size.height) })
    setSelectedCard(0)
  }

  const useExample = () => {
    setDraft(studioSamples[kind])
    setSelectedCard(0)
    setError('')
    setSuccess('已填入示例内容，可直接修改或预览。')
  }

  const uploadProduct = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    if (!file.type.startsWith('image/')) {
      setError('请选择 JPG、PNG 或 WebP 图片。')
      return
    }
    if (file.size > 20 * 1024 * 1024) {
      setError('商品图片不能超过 20 MiB。')
      return
    }
    if (uploadedVisualRef.current) URL.revokeObjectURL(uploadedVisualRef.current)
    const source = URL.createObjectURL(file)
    uploadedVisualRef.current = source
    setUploadedVisual(source)
    setError('')
    setSuccess('图片已加载，只保留在当前浏览器页面。')
  }

  const removeUploadedVisual = () => {
    if (uploadedVisualRef.current) URL.revokeObjectURL(uploadedVisualRef.current)
    uploadedVisualRef.current = ''
    setUploadedVisual('')
  }

  const generateVisual = async () => {
    const key = apiKey.trim()
    if (!key || isGenerating) return
    setError('')
    setSuccess('')
    setIsGenerating(true)
    const controller = new AbortController()
    const timeout = window.setTimeout(() => controller.abort(), requestTimeoutMs)
    try {
      const response = await fetch(imageEndpoint, {
        method: 'POST',
        headers: {
          Authorization: `Bearer ${key}`,
          'Content-Type': 'application/json',
          'Idempotency-Key': crypto.randomUUID(),
        },
		body: JSON.stringify({
			prompt: visualPrompt(draft, platform, customSize, kind, theme),
		}),
        signal: controller.signal,
      })
      if (!response.ok) {
        let payload: ImageAPIError = {}
        try { payload = await response.json() as ImageAPIError } catch { payload = {} }
        const code = payload.error?.code ?? payload.error?.type ?? 'request_failed'
        throw new Error(generationError(code, payload.error?.message ?? ''))
      }
      const sources = parseImageResponse(await response.json() as ImageAPIResponse)
      if (!sources.length) throw new Error('服务没有返回可用的视觉素材。')
      generatedVisualsRef.current.forEach(revokeTemporaryImage)
      generatedVisualsRef.current = sources
      setGeneratedVisuals(sources)
      setAPIKey('')
      setShowKey(false)
		setSuccess(`已生成 ${sources.length} 张 AI 视觉素材，套图仍按 ${outputSpec.width} × ${outputSpec.height} px 排版导出。`)
    } catch (caught) {
      if (caught instanceof DOMException && caught.name === 'AbortError') setError('等待生成结果超时，请联系卖家核对后再重试。')
      else if (caught instanceof TypeError) setError('无法连接生图服务，请检查网络后重试。')
      else setError(caught instanceof Error ? caught.message : '生成失败，请稍后重试。')
    } finally {
      window.clearTimeout(timeout)
      setIsGenerating(false)
    }
  }

  const downloadCurrent = async () => {
    setError('')
    setSuccess('')
    setIsExporting(true)
    try {
      const blob = await renderStudioCard(cards[currentIndex], currentIndex, cards.length, platform, theme, visualForCard(currentIndex), customSize)
      downloadBlob(blob, `relay-${platform}-${String(currentIndex + 1).padStart(2, '0')}-${cards[currentIndex].id}.png`)
      setSuccess(`已导出 ${outputSpec.label} PNG 图片。`)
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : '图片导出失败。')
    } finally {
      setIsExporting(false)
    }
  }

  const downloadAll = async () => {
    setError('')
    setSuccess('')
    setIsExporting(true)
    try {
      const { default: JSZip } = await import('jszip')
      const zip = new JSZip()
      const blobs = await Promise.all(cards.map((card, index) => renderStudioCard(card, index, cards.length, platform, theme, visualForCard(index), customSize)))
      blobs.forEach((blob, index) => zip.file(`${String(index + 1).padStart(2, '0')}-${cards[index].label}.png`, blob))
      downloadBlob(await zip.generateAsync({ type: 'blob' }), `relay-${platform}-${kind}-套图.zip`)
      setSuccess(`已导出包含 ${cards.length} 张图片的 ZIP 压缩包。`)
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : '套图导出失败。')
    } finally {
      setIsExporting(false)
    }
  }

  return (
    <div className="studio-page">
      <header className="studio-header">
        <div className="studio-container studio-nav">
          <Link className="landing-brand" to="/" aria-label="Relay 首页"><span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong></Link>
          <nav aria-label="图文创作导航">
            <Link to="/"><ArrowLeft size={16} /> 返回首页</Link>
            <Link to="/generate"><ImagePlus size={16} /> 在线生图</Link>
            <ThemeToggle compact />
          </nav>
        </div>
      </header>

      <main className="studio-container studio-main">
        <div className="studio-heading">
          <h1>图文创作</h1>
          <p>把准确中文和 AI 视觉组合成可直接发布的成套图片。</p>
        </div>

        <section className="studio-modebar" aria-label="创作类型">
          <div><strong>平台</strong><button type="button" className={platform === 'xiaohongshu' ? 'active' : ''} onClick={() => choosePlatform('xiaohongshu')}>小红书</button><button type="button" className={platform === 'wechat' ? 'active' : ''} onClick={() => choosePlatform('wechat')}>公众号</button><button type="button" className={platform === 'custom' ? 'active' : ''} onClick={() => choosePlatform('custom')}>自定义</button></div>
          <span />
          <div><strong>内容</strong><button type="button" className={kind === 'commerce' ? 'active' : ''} onClick={() => chooseKind('commerce')}>电商</button><button type="button" className={kind === 'education' ? 'active' : ''} onClick={() => chooseKind('education')}>教育</button></div>
        </section>

        {platform === 'custom' ? <section className="studio-sizebar" aria-label="自定义图片尺寸">
          <div className="studio-size-fields">
            <strong>输出尺寸</strong>
			<label>宽度<input type="number" inputMode="numeric" min="256" max="4096" step="16" value={customSizeInput.width} onChange={(event) => updateCustomSize('width', event.target.value)} onBlur={() => commitCustomSize('width')} aria-label="自定义图片宽度" /><span>px</span></label>
            <i>×</i>
			<label>高度<input type="number" inputMode="numeric" min="256" max="4096" step="16" value={customSizeInput.height} onChange={(event) => updateCustomSize('height', event.target.value)} onBlur={() => commitCustomSize('height')} aria-label="自定义图片高度" /><span>px</span></label>
          </div>
          <div className="studio-size-presets" aria-label="常用尺寸">{customSizePresets.map((size) => <button type="button" key={size.label} className={customSize.width === size.width && customSize.height === size.height ? 'active' : ''} onClick={() => applyCustomSizePreset(size)}>{size.label}</button>)}</div>
		  <small>支持 256–4096 px，宽和高都必须是 16 的倍数；预览和下载都会使用该尺寸。</small>
        </section> : null}

        <div className="studio-mobile-tabs" role="tablist" aria-label="移动端工作区">
          <button type="button" role="tab" aria-selected={mobilePanel === 'edit'} className={mobilePanel === 'edit' ? 'active' : ''} onClick={() => setMobilePanel('edit')}>编辑内容</button>
          <button type="button" role="tab" aria-selected={mobilePanel === 'preview'} className={mobilePanel === 'preview' ? 'active' : ''} onClick={() => setMobilePanel('preview')}>预览套图</button>
        </div>

        <section className="studio-workspace">
          <aside className={`studio-inspector${mobilePanel === 'edit' ? ' mobile-active' : ''}`}>
            <div className="studio-inspector-title"><strong>内容与样式</strong><button type="button" onClick={useExample}><RefreshCcw size={14} /> 填入示例</button></div>
            <label>主标题<input value={draft.title} maxLength={36} onChange={(event) => setDraft((current) => ({ ...current, title: event.target.value }))} /></label>
            <label>副标题<input value={draft.subtitle} maxLength={48} onChange={(event) => setDraft((current) => ({ ...current, subtitle: event.target.value }))} /></label>
            <fieldset className="studio-points-field">
              <legend><span>内容要点</span><small>{draft.points.length} / {maxContentPoints}</small></legend>
              {draft.points.map((point, index) => <div className="studio-point-row" key={index}><span>{index + 1}</span><input aria-label={`内容要点 ${index + 1}`} value={point} maxLength={48} onChange={(event) => updatePoint(index, event.target.value)} /><button type="button" onClick={() => removePoint(index)} disabled={draft.points.length <= 1} aria-label={`删除内容要点 ${index + 1}`}><Trash2 size={14} /></button></div>)}
              <button className="studio-add-point" type="button" onClick={addPoint} disabled={draft.points.length >= maxContentPoints}><Plus size={14} /> 添加内容要点</button>
            </fieldset>
            <fieldset className="studio-theme-field"><legend>视觉风格</legend><div>{studioThemes.map((item) => <button type="button" className={theme.id === item.id ? 'active' : ''} aria-pressed={theme.id === item.id} key={item.id} onClick={() => setThemeID(item.id)}><i style={{ background: item.background }} /><span>{item.label}</span>{theme.id === item.id ? <Check size={13} /> : null}</button>)}</div></fieldset>
            <div className="studio-upload-field">
              <div><strong>{kind === 'commerce' ? '商品图片' : '教学插图'}（可选）</strong><small>图片只在当前页面处理</small></div>
              {uploadedVisual ? <div className="studio-upload-preview"><img src={uploadedVisual} alt="已上传视觉素材" /><button type="button" onClick={removeUploadedVisual} aria-label="移除图片"><X size={15} /></button></div> : <label><Upload size={18} /><span>上传 JPG / PNG / WebP</span><input type="file" accept="image/jpeg,image/png,image/webp" onChange={uploadProduct} /></label>}
            </div>
          </aside>

          <div className={`studio-stage${mobilePanel === 'preview' ? ' mobile-active' : ''}`}>
            <div className="studio-stage-head"><div><strong>{cards[currentIndex].label}</strong><span>{platform === 'xiaohongshu' ? '小红书竖版套图' : platform === 'wechat' ? currentIndex === 0 ? '公众号文章封面' : '公众号正文配图' : '自定义尺寸套图'}</span></div><code>{outputSpec.label}</code></div>
            <div className="studio-stage-canvas"><PreviewCard card={cards[currentIndex]} index={currentIndex} total={cards.length} platform={platform} customSize={customSize} theme={theme} visual={visualForCard(currentIndex)} /></div>
          </div>

          <aside className={`studio-card-rail${mobilePanel === 'preview' ? ' mobile-active' : ''}`} aria-label="套图页面">
            {cards.map((card, index) => <button type="button" className={currentIndex === index ? 'active' : ''} aria-pressed={currentIndex === index} key={card.id} onClick={() => setSelectedCard(index)}><span><PreviewCard card={card} index={index} total={cards.length} platform={platform} customSize={customSize} theme={theme} visual={visualForCard(index)} compact /></span><strong>{card.label}</strong><small>{String(index + 1).padStart(2, '0')}</small></button>)}
          </aside>
        </section>

        <section className="studio-actionbar">
          <div className="studio-ai-panel">
            <div className="studio-ai-copy"><WandSparkles size={21} /><span><strong>AI 视觉素材</strong><small>本地模板预览不消耗 Key，仅点击生成时消耗</small></span></div>
            <label className="studio-key-input"><KeyRound size={17} /><input type={showKey ? 'text' : 'password'} value={apiKey} onChange={(event) => setAPIKey(event.target.value)} placeholder="一次性图片 Key" autoComplete="off" spellCheck={false} disabled={isGenerating} /><button type="button" onClick={() => setShowKey((current) => !current)} aria-label={showKey ? '隐藏 Key' : '显示 Key'}>{showKey ? <EyeOff size={16} /> : <Eye size={16} />}</button></label>
            <button className="button primary studio-generate" type="button" onClick={() => void generateVisual()} disabled={!apiKey.trim() || isGenerating}>{isGenerating ? <><LoaderCircle className="spin" size={17} /> 正在生成</> : <><Sparkles size={17} /> 生成 AI 视觉素材</>}</button>
          </div>
          <div className="studio-downloads"><button className="button secondary" type="button" onClick={() => void downloadCurrent()} disabled={isExporting}><Download size={17} /> 下载当前图</button><button className="button primary" type="button" onClick={() => void downloadAll()} disabled={isExporting}>{isExporting ? <LoaderCircle className="spin" size={17} /> : <FileArchive size={17} />} 下载整套图片</button></div>
        </section>

        {error || success ? <div className={`studio-feedback ${error ? 'error' : 'success'}`} role={error ? 'alert' : 'status'}>{error ? <AlertCircle size={17} /> : <Check size={17} />}<span>{error || success}</span></div> : null}
      </main>
    </div>
  )
}
