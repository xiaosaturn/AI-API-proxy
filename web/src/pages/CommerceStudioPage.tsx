import {
  AlertCircle,
  ArrowLeft,
  Check,
  Download,
  Eye,
  EyeOff,
  ImagePlus,
  KeyRound,
  LoaderCircle,
  LockKeyhole,
  Plus,
  ShieldCheck,
  ShoppingBag,
  Sparkles,
  Trash2,
  Upload,
} from 'lucide-react'
import { FormEvent, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { PublicFooter } from '../components/PublicFooter'
import { ThemeToggle } from '../components/ThemeProvider'
import {
  buildCommercePrompt,
  commerceCategories,
  commerceOutputSize,
  commercePlatforms,
  commerceScenes,
  commerceStyles,
  type CommerceCategory,
  type CommercePlatform,
  type CommerceResolution,
  type CommerceScene,
  type CommerceStyle,
} from '../lib/commerceStudio'

const endpoint = '/api/public/images/edits'
const requestTimeoutMs = (5 * 60 + 15) * 1000
const maxUploadBytes = 20 * 1024 * 1024

type ImageAPIResponse = { data?: Array<{ b64_json?: string; url?: string; revised_prompt?: string }> }
type ImageAPIError = { error?: { code?: string; type?: string; message?: string } }
type ResultImage = { id: string; url: string; extension: 'png' | 'jpg' | 'webp'; temporary: boolean }

function responseImage(item: NonNullable<ImageAPIResponse['data']>[number], index: number): ResultImage {
  const remote = item.url?.trim()
  if (remote) {
    const parsed = new URL(remote)
    if (parsed.protocol !== 'https:') throw new Error('图片服务返回了不安全的地址')
    const path = parsed.pathname.toLowerCase()
    const extension = path.endsWith('.webp') ? 'webp' : path.endsWith('.jpg') || path.endsWith('.jpeg') ? 'jpg' : 'png'
    return { id: `${Date.now()}-${index}`, url: parsed.toString(), extension, temporary: false }
  }
  const encoded = item.b64_json?.replace(/\s/g, '')
  if (!encoded) throw new Error('图片服务没有返回有效图片')
  const binary = window.atob(encoded)
  const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0))
  const isJPEG = bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff
  const signature = String.fromCharCode(...bytes.slice(0, 12))
  const extension = isJPEG ? 'jpg' : signature.startsWith('RIFF') && signature.endsWith('WEBP') ? 'webp' : 'png'
  const mime = extension === 'jpg' ? 'image/jpeg' : `image/${extension}`
  return { id: `${Date.now()}-${index}`, url: URL.createObjectURL(new Blob([bytes], { type: mime })), extension, temporary: true }
}

function readableError(code: string, fallback: string) {
  switch (code) {
    case 'invalid_api_key': return 'Key 无效或已失效，请核对后重试。'
    case 'key_already_used': return '这个一次性 Key 已成功使用，不能再次提交。'
    case 'key_in_use': return '这个 Key 已有任务正在处理中，请勿重复提交。'
    case 'key_needs_review':
    case 'upstream_result_uncertain': return '上次任务结果需要卖家核对，请把请求编号发给卖家。'
    case 'image_key_invalid': return fallback || '一次性 Key 的订单规格无效，请联系卖家。'
    case 'image_publish_failed': return '图片已完成，但保存到图片空间失败，请联系卖家核对。'
    case 'channel_unavailable': return '电商做图服务暂时不可用，请稍后再试。'
    case 'rate_limit_exceeded': return '请求过于频繁，请稍后再试。'
    default: return fallback || '生成失败，请稍后再试。'
  }
}

export function CommerceStudioPage() {
  const [apiKey, setAPIKey] = useState('')
  const [showKey, setShowKey] = useState(false)
  const [source, setSource] = useState<File | null>(null)
  const [sourcePreview, setSourcePreview] = useState('')
  const [category, setCategory] = useState<CommerceCategory>('beauty')
  const [scene, setScene] = useState<CommerceScene>('main')
  const [style, setStyle] = useState<CommerceStyle>('clean')
  const [platform, setPlatform] = useState<CommercePlatform>('square')
  const [resolution, setResolution] = useState<CommerceResolution>('1k')
  const [productName, setProductName] = useState('')
  const [headline, setHeadline] = useState('')
  const [points, setPoints] = useState(['核心卖点'])
  const [instructions, setInstructions] = useState('')
  const [results, setResults] = useState<ResultImage[]>([])
  const [isGenerating, setIsGenerating] = useState(false)
  const [elapsed, setElapsed] = useState(0)
  const [error, setError] = useState('')
  const [requestID, setRequestID] = useState('')
  const resultsRef = useRef<ResultImage[]>([])
  const controllerRef = useRef<AbortController | null>(null)

  const outputSize = commerceOutputSize(platform, resolution)
  const prompt = useMemo(() => buildCommercePrompt({
    category, scene, style, platform, resolution, productName, headline, points, instructions,
  }), [category, headline, instructions, platform, points, productName, resolution, scene, style])

  useEffect(() => {
    resultsRef.current = results
  }, [results])

  useEffect(() => () => {
    controllerRef.current?.abort()
    resultsRef.current.forEach((image) => image.temporary && URL.revokeObjectURL(image.url))
  }, [])

  useEffect(() => () => {
    if (sourcePreview) URL.revokeObjectURL(sourcePreview)
  }, [sourcePreview])

  useEffect(() => {
    if (!isGenerating) return
    const started = Date.now()
    const timer = window.setInterval(() => setElapsed(Math.floor((Date.now() - started) / 1000)), 1000)
    return () => window.clearInterval(timer)
  }, [isGenerating])

  const replaceResults = (next: ResultImage[]) => {
    resultsRef.current.forEach((image) => image.temporary && URL.revokeObjectURL(image.url))
    resultsRef.current = next
    setResults(next)
  }

  const selectSource = (file?: File) => {
    if (!file) return
    if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type)) {
      setError('商品原图只支持 PNG、JPG 或 WebP。')
      return
    }
    if (file.size > maxUploadBytes) {
      setError('商品原图不能超过 20 MiB。')
      return
    }
    if (sourcePreview) URL.revokeObjectURL(sourcePreview)
    setSource(file)
    setSourcePreview(URL.createObjectURL(file))
    setError('')
  }

  const updatePoint = (index: number, value: string) => setPoints((current) => current.map((item, itemIndex) => itemIndex === index ? value : item))
  const removePoint = (index: number) => setPoints((current) => current.filter((_, itemIndex) => itemIndex !== index))

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const key = apiKey.trim()
    if (!key || !source || isGenerating) return
    setError('')
    setRequestID('')
    setElapsed(0)
    replaceResults([])
    setIsGenerating(true)
    const controller = new AbortController()
    controllerRef.current = controller
    const timeout = window.setTimeout(() => controller.abort(), requestTimeoutMs)
    const form = new FormData()
    form.append('image', source, source.name)
    form.append('prompt', prompt)
    form.append('model', 'gpt-image-2')
    form.append('size', outputSize)
    form.append('quality', 'medium')
    form.append('output_format', 'png')
    form.append('n', '1')

    try {
      const response = await fetch(endpoint, {
        method: 'POST',
        headers: { Authorization: `Bearer ${key}`, 'Idempotency-Key': crypto.randomUUID() },
        body: form,
        signal: controller.signal,
      })
      const relayRequestID = response.headers.get('X-Relay-Request-Id') ?? ''
      setRequestID(relayRequestID)
      if (!response.ok) {
        let payload: ImageAPIError = {}
        try { payload = await response.json() as ImageAPIError } catch { payload = {} }
        const code = payload.error?.code ?? payload.error?.type ?? 'request_failed'
        throw new Error(readableError(code, payload.error?.message ?? ''))
      }
      const payload = await response.json() as ImageAPIResponse
      if (!payload.data?.length) throw new Error('图片服务没有返回生成结果，请联系卖家核对。')
      replaceResults(payload.data.map(responseImage))
      setAPIKey('')
      setShowKey(false)
    } catch (caught) {
      if (caught instanceof DOMException && caught.name === 'AbortError') {
        setError('等待结果超过 5 分钟。请先联系卖家核对请求状态，不要立即重复使用 Key。')
      } else if (caught instanceof TypeError) {
        setError('无法连接电商做图服务，请检查网络后重试。')
      } else {
        setError(caught instanceof Error ? caught.message : '生成失败，请稍后重试。')
      }
    } finally {
      window.clearTimeout(timeout)
      controllerRef.current = null
      setIsGenerating(false)
    }
  }

  const download = async (image: ResultImage, index: number) => {
    let url = image.url
    let temporary = ''
    if (!image.temporary) {
      try {
        const response = await fetch(image.url)
        if (!response.ok) throw new Error('download failed')
        temporary = URL.createObjectURL(await response.blob())
        url = temporary
      } catch {
        window.open(image.url, '_blank', 'noopener,noreferrer')
        return
      }
    }
    const link = document.createElement('a')
    link.href = url
    link.download = `${productName.trim() || '商品图'}-${index + 1}.${image.extension}`
    document.body.appendChild(link)
    link.click()
    link.remove()
    if (temporary) window.setTimeout(() => URL.revokeObjectURL(temporary), 1000)
  }

  return (
    <div className="commerce-page">
      <header className="commerce-header">
        <div className="commerce-container commerce-nav">
          <Link className="landing-brand" to="/" aria-label="Relay 首页"><span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong></Link>
          <nav aria-label="电商做图页面导航">
            <Link to="/"><ArrowLeft size={15} /> 首页</Link>
            <Link to="/generate">在线生图</Link>
            <Link to="/content-studio">图文创作</Link>
            <ThemeToggle compact />
          </nav>
        </div>
      </header>

      <main className="commerce-container commerce-main">
        <section className="commerce-hero">
          <span><ShoppingBag size={16} /> 商品视觉工作台</span>
          <h1>上传商品原图，生成可用的电商素材</h1>
          <p>保留商品包装、颜色和结构，按白底主图、场景种草、卖点海报等用途制作，并将结果保存到图片 CDN。</p>
          <div><span><Check size={14} /> 原图一致性优先</span><span><Check size={14} /> 中文场景模板</span><span><Check size={14} /> COS 永久链接</span></div>
        </section>

        <form className="commerce-workspace" onSubmit={submit}>
          <section className="commerce-controls">
            <div className="commerce-section-title"><span>01</span><div><h2>商品与用途</h2><p>先上传清晰、无遮挡的商品原图</p></div></div>
            <label className={`commerce-upload ${sourcePreview ? 'has-image' : ''}`}>
              <input type="file" accept="image/png,image/jpeg,image/webp" onChange={(event) => selectSource(event.target.files?.[0])} disabled={isGenerating} />
              {sourcePreview ? <img src={sourcePreview} alt="商品原图预览" /> : <span><Upload size={24} /><strong>上传商品原图</strong><small>PNG / JPG / WebP，最大 20 MiB</small></span>}
              {sourcePreview ? <em><ImagePlus size={15} /> 更换图片</em> : null}
            </label>

            <div className="commerce-field-grid">
              <label><span>商品名称</span><input value={productName} onChange={(event) => setProductName(event.target.value)} placeholder="例如：玻尿酸保湿精华" maxLength={80} disabled={isGenerating} /></label>
              <label><span>商品品类</span><select value={category} onChange={(event) => setCategory(event.target.value as CommerceCategory)} disabled={isGenerating}>{commerceCategories.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}</select></label>
            </div>

            <fieldset className="commerce-choice"><legend>制作类型</legend><div className="commerce-scene-grid">{commerceScenes.map((item) => <button key={item.id} type="button" className={scene === item.id ? 'active' : ''} onClick={() => setScene(item.id)} disabled={isGenerating}><strong>{item.label}</strong><small>{item.description}</small></button>)}</div></fieldset>

            <fieldset className="commerce-choice"><legend>视觉风格</legend><div className="commerce-style-grid">{commerceStyles.map((item) => <button key={item.id} type="button" className={style === item.id ? 'active' : ''} onClick={() => setStyle(item.id)} disabled={isGenerating}><i style={{ background: item.swatch }} /><span>{item.label}</span></button>)}</div></fieldset>

            <div className="commerce-section-title compact"><span>02</span><div><h2>文案与卖点</h2><p>中文文案可选，生成后请人工检查字形</p></div></div>
            <label className="commerce-wide-field"><span>画面标题（可选）</span><input value={headline} onChange={(event) => setHeadline(event.target.value)} placeholder="例如：一抹水润，整日透亮" maxLength={30} disabled={isGenerating} /></label>
            <div className="commerce-points"><div><span>内容卖点</span><small>最多 5 项</small></div>{points.map((point, index) => <div className="commerce-point" key={index}><input value={point} onChange={(event) => updatePoint(index, event.target.value)} placeholder={`卖点 ${index + 1}`} maxLength={60} disabled={isGenerating} /><button type="button" onClick={() => removePoint(index)} aria-label={`删除卖点 ${index + 1}`} disabled={isGenerating || points.length === 1}><Trash2 size={15} /></button></div>)}<button className="commerce-add" type="button" onClick={() => setPoints((current) => [...current, ''])} disabled={isGenerating || points.length >= 5}><Plus size={15} /> 添加卖点</button></div>
            <label className="commerce-wide-field"><span>补充要求（可选）</span><textarea value={instructions} onChange={(event) => setInstructions(event.target.value)} placeholder="例如：背景加入水波纹和透明亚克力台，商品位于画面中央" maxLength={1000} disabled={isGenerating} /></label>
          </section>

          <aside className="commerce-output-panel">
            <div className="commerce-section-title"><span>03</span><div><h2>平台与输出</h2><p>选择用途比例和清晰度</p></div></div>
            <div className="commerce-platforms">{commercePlatforms.map((item) => <button type="button" key={item.id} className={platform === item.id ? 'active' : ''} onClick={() => setPlatform(item.id)} disabled={isGenerating}><span>{item.label}</span><small>{item.ratio}</small></button>)}</div>
            <div className="commerce-resolutions">{(['1k', '2k', '4k'] as CommerceResolution[]).map((item) => <button type="button" key={item} className={resolution === item ? 'active' : ''} onClick={() => setResolution(item)} disabled={isGenerating}><strong>{item.toUpperCase()}</strong><small>{commerceOutputSize(platform, item)}</small></button>)}</div>
            <p className="commerce-spec-note">一次性图片 Key 的最终尺寸、质量和张数以卖家配置的订单规格为准。</p>

            <div className="commerce-key-block">
              <label htmlFor="commerce-key">图片 API Key</label>
              <div><KeyRound size={17} /><input id="commerce-key" type={showKey ? 'text' : 'password'} value={apiKey} onChange={(event) => setAPIKey(event.target.value)} placeholder="rly_live_••••••••" autoComplete="off" autoCapitalize="none" spellCheck={false} required disabled={isGenerating} /><button type="button" onClick={() => setShowKey((value) => !value)} aria-label={showKey ? '隐藏 Key' : '显示 Key'} disabled={isGenerating}>{showKey ? <EyeOff size={17} /> : <Eye size={17} />}</button></div>
              <small><LockKeyhole size={13} /> Key 仅用于本次请求，不会保存在浏览器</small>
            </div>

            {error ? <div className="commerce-error" role="alert"><AlertCircle size={17} /><div><strong>没有生成成功</strong><span>{error}</span>{requestID ? <code>请求编号：{requestID}</code> : null}</div></div> : null}

            <button className="commerce-submit" type="submit" disabled={isGenerating || !source || !apiKey.trim()}>{isGenerating ? <><LoaderCircle className="spin" size={19} /> 正在制作 · {elapsed}s</> : <><Sparkles size={19} /> 开始制作商品图</>}</button>
          </aside>
        </form>

        <section className="commerce-results" aria-live="polite" aria-busy={isGenerating}>
          <div className="commerce-results-head"><div><span>生成结果</span><h2>{results.length ? `${results.length} 张商品素材已保存` : '等待生成商品素材'}</h2></div>{requestID ? <code>请求编号：{requestID}</code> : null}</div>
          {results.length ? <div className="commerce-result-grid">{results.map((image, index) => <figure key={image.id}><img src={image.url} alt={`生成的商品图 ${index + 1}`} /><figcaption><span>{outputSize} · {image.extension.toUpperCase()}</span><button type="button" onClick={() => download(image, index)}><Download size={16} /> 下载原图</button></figcaption></figure>)}</div> : <div className="commerce-empty"><div><ShoppingBag size={30} /></div><strong>商品原图会变成你的生成参考</strong><p>AI 会尽力保留商品本体，仅重构背景、光影和商业构图。</p></div>}
        </section>

        <section className="commerce-checklist"><div><h2>上线前，建议逐项检查</h2><p>AI 做图适合提高出图效率，但最终商品信息必须由你确认。</p></div>{['包装文字与 Logo 是否正确','商品颜色、形状与配件是否一致','卖点文案是否准确、无错别字','平台尺寸和安全区是否符合投放要求'].map((item) => <span key={item}><Check size={15} /> {item}</span>)}</section>
      </main>
      <PublicFooter />
    </div>
  )
}
