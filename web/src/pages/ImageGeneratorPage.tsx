import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  Clock3,
  Download,
  Eye,
  EyeOff,
  HelpCircle,
  ImageIcon,
  Info,
  KeyRound,
  LoaderCircle,
  LockKeyhole,
  Maximize2,
  Search,
  ShieldCheck,
  ShoppingBag,
  Sparkles,
  WandSparkles,
} from 'lucide-react'
import { FormEvent, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { PublicFooter } from '../components/PublicFooter'
import { ThemeToggle } from '../components/ThemeProvider'
import imageExamplesData from '../data/imageExamples.json'

const endpoint = '/api/public/images/generations'
// The backend owns the five-minute deadline; the browser keeps a small margin
// so it can receive the backend's structured timeout response.
const requestTimeoutMs = (5 * 60 + 15) * 1000

type ImageAPIResponse = {
  data?: Array<{
    b64_json?: string
    url?: string
    revised_prompt?: string
  }>
}

type ImageAPIError = {
  error?: {
    code?: string
    type?: string
    message?: string
  }
}

type GeneratedImage = {
  id: string
  objectURL: string
  extension: 'png' | 'jpg' | 'webp'
  mimeType: 'image/png' | 'image/jpeg' | 'image/webp'
  temporaryObjectURL: boolean
  revisedPrompt?: string
}

type ImageFormat = Pick<GeneratedImage, 'extension' | 'mimeType'>

type ImageExample = {
  id: string
  category: string
  title: string
  prompt: string
}

const imageExamples: ImageExample[] = imageExamplesData
const exampleCategories = ['全部', ...new Set(imageExamples.map((example) => example.category))]
const exampleCategoryCounts = imageExamples.reduce((counts, example) => {
  counts.set(example.category, (counts.get(example.category) ?? 0) + 1)
  return counts
}, new Map<string, number>())
const examplesPerPage = 12

function detectImageFormat(bytes: Uint8Array): ImageFormat {
  if (bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) {
    return { extension: 'jpg', mimeType: 'image/jpeg' }
  }
  const webp = String.fromCharCode(...bytes.slice(0, 12))
  if (webp.startsWith('RIFF') && webp.endsWith('WEBP')) {
    return { extension: 'webp', mimeType: 'image/webp' }
  }
  return { extension: 'png', mimeType: 'image/png' }
}

function decodeImage(item: NonNullable<ImageAPIResponse['data']>[number], index: number): GeneratedImage {
  const remoteURL = item.url?.trim()
  if (remoteURL) {
    const parsed = new URL(remoteURL)
    if (parsed.protocol !== 'https:') throw new Error('生成服务返回了不安全的图片地址')
    const pathname = parsed.pathname.toLowerCase()
    const format: ImageFormat = pathname.endsWith('.webp')
      ? { extension: 'webp', mimeType: 'image/webp' }
      : pathname.endsWith('.jpg') || pathname.endsWith('.jpeg')
        ? { extension: 'jpg', mimeType: 'image/jpeg' }
        : { extension: 'png', mimeType: 'image/png' }
    return {
      id: `${Date.now()}-${index}`,
      objectURL: parsed.toString(),
      temporaryObjectURL: false,
      ...format,
      revisedPrompt: item.revised_prompt,
    }
  }
  const base64 = item.b64_json?.replace(/\s/g, '')
  if (!base64) {
    throw new Error('生成服务没有返回可下载的图片数据')
  }
  const binary = window.atob(base64)
  const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0))
  const format = detectImageFormat(bytes)
  const blob = new Blob([bytes], { type: format.mimeType })
  return {
    id: `${Date.now()}-${index}`,
    objectURL: URL.createObjectURL(blob),
    temporaryObjectURL: true,
    ...format,
    revisedPrompt: item.revised_prompt,
  }
}

function errorMessage(code: string, fallback: string) {
  switch (code) {
    case 'invalid_api_key':
      return 'Key 无效或已失效，请核对完整 Key 后重试。'
    case 'key_already_used':
      return '这个一次性 Key 已成功使用，不能再次生成。'
    case 'key_in_use':
      return '这个 Key 已有请求正在处理中，请勿重复提交。'
    case 'key_needs_review':
    case 'upstream_result_uncertain':
    case 'upstream_response_error':
    case 'image_publish_failed':
    case 'settlement_failed':
      return '上次请求结果需要卖家核对，请把页面显示的请求编号发给卖家。'
    case 'rate_limit_exceeded':
      return '请求过于频繁，请稍后再试。'
    case 'insufficient_balance':
      return '当前 Key 额度不足，请联系卖家处理。'
    case 'channel_unavailable':
      return '生图服务暂时不可用，请稍后重试。'
    default:
      return fallback || '生成失败，请稍后重试。'
  }
}

export function ImageGeneratorPage() {
  const [apiKey, setAPIKey] = useState('')
  const [prompt, setPrompt] = useState('')
  const [showKey, setShowKey] = useState(false)
  const [images, setImages] = useState<GeneratedImage[]>([])
  const [isGenerating, setIsGenerating] = useState(false)
  const [elapsedSeconds, setElapsedSeconds] = useState(0)
  const [error, setError] = useState('')
  const [requestID, setRequestID] = useState('')
  const [appliedExampleID, setAppliedExampleID] = useState('')
  const [exampleQuery, setExampleQuery] = useState('')
  const [activeExampleCategory, setActiveExampleCategory] = useState('全部')
  const [examplePage, setExamplePage] = useState(1)
  const imagesRef = useRef<GeneratedImage[]>([])
  const controllerRef = useRef<AbortController | null>(null)
  const promptRef = useRef<HTMLTextAreaElement>(null)

  const filteredExamples = useMemo(() => {
    const keyword = exampleQuery.trim().toLocaleLowerCase('zh-CN')
    return imageExamples.filter((example) => {
      const matchesCategory = activeExampleCategory === '全部' || example.category === activeExampleCategory
      const matchesKeyword = !keyword || `${example.title} ${example.category} ${example.prompt}`.toLocaleLowerCase('zh-CN').includes(keyword)
      return matchesCategory && matchesKeyword
    })
  }, [activeExampleCategory, exampleQuery])
  const totalExamplePages = Math.max(1, Math.ceil(filteredExamples.length / examplesPerPage))
  const visibleExamples = filteredExamples.slice((examplePage - 1) * examplesPerPage, examplePage * examplesPerPage)

  useEffect(() => {
    imagesRef.current = images
  }, [images])

  useEffect(() => () => {
    controllerRef.current?.abort()
    imagesRef.current.forEach((image) => {
      if (image.temporaryObjectURL) URL.revokeObjectURL(image.objectURL)
    })
  }, [])

  useEffect(() => {
    if (!isGenerating) return
    const startedAt = Date.now()
    const timer = window.setInterval(() => {
      setElapsedSeconds(Math.floor((Date.now() - startedAt) / 1000))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [isGenerating])

  const replaceImages = (nextImages: GeneratedImage[]) => {
    imagesRef.current.forEach((image) => {
      if (image.temporaryObjectURL) URL.revokeObjectURL(image.objectURL)
    })
    imagesRef.current = nextImages
    setImages(nextImages)
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const key = apiKey.trim()
    const description = prompt.trim()
    if (!key || !description || isGenerating) return

    replaceImages([])
    setError('')
    setRequestID('')
    setElapsedSeconds(0)
    setIsGenerating(true)
    const controller = new AbortController()
    controllerRef.current = controller
    const timeout = window.setTimeout(() => controller.abort(), requestTimeoutMs)

    try {
      const response = await fetch(endpoint, {
        method: 'POST',
        headers: {
          Authorization: `Bearer ${key}`,
          'Content-Type': 'application/json',
          'Idempotency-Key': crypto.randomUUID(),
        },
        body: JSON.stringify({ prompt: description }),
        signal: controller.signal,
      })
      const relayRequestID = response.headers.get('X-Relay-Request-Id') ?? ''
      setRequestID(relayRequestID)
      if (!response.ok) {
        let payload: ImageAPIError = {}
        try {
          payload = await response.json() as ImageAPIError
        } catch {
          payload = {}
        }
        const code = payload.error?.code ?? payload.error?.type ?? 'request_failed'
        throw new Error(errorMessage(code, payload.error?.message ?? ''))
      }
      const payload = await response.json() as ImageAPIResponse
      if (!payload.data?.length) {
        throw new Error('生成服务没有返回图片，请联系卖家核对。')
      }
      replaceImages(payload.data.map(decodeImage))
      setAPIKey('')
      setShowKey(false)
    } catch (caught) {
      if (caught instanceof DOMException && caught.name === 'AbortError') {
        setError('等待生成结果超时。请先联系卖家核对请求状态，不要立即重复使用 Key。')
      } else if (caught instanceof TypeError) {
        setError('无法连接生图服务，请检查网络后重试。')
      } else {
        setError(caught instanceof Error ? caught.message : '生成失败，请稍后重试。')
      }
    } finally {
      window.clearTimeout(timeout)
      controllerRef.current = null
      setIsGenerating(false)
    }
  }

  const downloadImage = async (image: GeneratedImage, index: number) => {
    let downloadURL = image.objectURL
    let temporaryURL = ''
    if (!image.temporaryObjectURL) {
      try {
        const response = await fetch(image.objectURL)
        if (!response.ok) throw new Error('download failed')
        temporaryURL = URL.createObjectURL(await response.blob())
        downloadURL = temporaryURL
      } catch {
        window.open(image.objectURL, '_blank', 'noopener,noreferrer')
        return
      }
    }
    const link = document.createElement('a')
    link.href = downloadURL
    link.download = `relay-image-${index + 1}.${image.extension}`
    document.body.appendChild(link)
    link.click()
    link.remove()
    if (temporaryURL) window.setTimeout(() => URL.revokeObjectURL(temporaryURL), 1000)
  }

  const applyExamplePrompt = (example: ImageExample) => {
    setPrompt(example.prompt)
    setAppliedExampleID(example.id)
    setError('')
    setRequestID('')
    window.requestAnimationFrame(() => {
      promptRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
      promptRef.current?.focus({ preventScroll: true })
    })
  }

  return (
    <div className="generator-page">
      <header className="generator-header">
        <div className="generator-container generator-nav">
          <Link className="landing-brand" to="/" aria-label="Relay 首页">
            <span className="brand-mark"><ShieldCheck size={20} /></span><strong>Relay</strong>
          </Link>
          <nav aria-label="生图页面导航">
            <Link to="/"><ArrowLeft size={15} /> 返回首页</Link>
            <Link to="/commerce-studio"><ShoppingBag size={15} /> 电商做图</Link>
            <a href="#generator-examples"><Sparkles size={15} /> 灵感示例</a>
            <a href="#generator-help"><HelpCircle size={15} /> 使用说明</a>
            <ThemeToggle compact />
          </nav>
        </div>
      </header>

      <main className="generator-main generator-container">
        <div className="generator-heading">
          <h1>把想法变成图片</h1>
          <p>输入卖家提供的 API Key 和图片描述，生成完成后可直接预览并下载。</p>
        </div>

        <section className="generator-workspace">
          <form className="generator-form" onSubmit={submit}>
            <div className="generator-field">
              <label htmlFor="image-api-key">API Key</label>
              <div className="generator-key-input">
                <KeyRound size={17} aria-hidden="true" />
                <input
                  id="image-api-key"
                  type={showKey ? 'text' : 'password'}
                  value={apiKey}
                  onChange={(event) => setAPIKey(event.target.value)}
                  placeholder="rly_live_••••••••"
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  required
                  disabled={isGenerating}
                />
                <button type="button" onClick={() => setShowKey((visible) => !visible)} aria-label={showKey ? '隐藏 Key' : '显示 Key'} disabled={isGenerating}>
                  {showKey ? <EyeOff size={17} /> : <Eye size={17} />}
                </button>
              </div>
              <small><LockKeyhole size={14} /> Key 只保留在当前页面，不会被保存</small>
            </div>

            <div className="generator-field prompt-field">
              <label htmlFor="image-prompt">图片描述</label>
              <textarea
                ref={promptRef}
                id="image-prompt"
                value={prompt}
                onChange={(event) => {
                  setPrompt(event.target.value)
                  setAppliedExampleID('')
                }}
                placeholder="例如：一只橘猫坐在窗边，午后的阳光穿过白色纱帘，电影感摄影，细腻光影"
                maxLength={32_000}
                required
                disabled={isGenerating}
              />
              <div className="prompt-meta"><span>描述越具体，画面越接近你的想法</span><span>{prompt.length.toLocaleString()} / 32,000</span></div>
            </div>

            <div className="generator-spec-note"><Info size={16} /><span>订单规格由 Key 自动识别</span></div>
            <p className="generator-use-limit">请遵守法律法规和上游使用规则，并对生成内容及后续使用负责。</p>

            {error ? (
              <div className="generator-error" role="alert">
                <AlertCircle size={17} />
                <div><strong>没有生成成功</strong><span>{error}</span>{requestID ? <code>请求编号：{requestID}</code> : null}</div>
              </div>
            ) : null}

            <button className="generator-submit" type="submit" disabled={isGenerating || !apiKey.trim() || !prompt.trim()}>
              {isGenerating ? <><LoaderCircle className="spin" size={19} /> 正在生成 · {elapsedSeconds}s</> : <><Sparkles size={19} /> 开始生成</>}
            </button>
          </form>

          <div className="generator-results" aria-live="polite" aria-busy={isGenerating}>
            <div className="generator-results-heading">
              <div><h2>生成结果</h2><p>完成后可预览并下载原图</p></div>
              {images.length > 0 ? <span>{images.length} 张图片</span> : null}
            </div>

            {isGenerating ? (
              <div className="generator-loading">
                <div className="generation-orbit"><Sparkles size={27} /></div>
                <strong>正在为你生成图片</strong>
                <p>高质量图片通常需要一点时间，请保持页面开启。</p>
                <span><Clock3 size={14} /> 已等待 {elapsedSeconds} 秒</span>
              </div>
            ) : images.length > 0 ? (
              <div className={`generated-grid${images.length === 1 ? ' single' : ''}`}>
                {images.map((image, index) => (
                  <figure className="generated-image" key={image.id}>
                    <img src={image.objectURL} alt={`生成图片 ${index + 1}`} />
                    <figcaption>
                      <span>图片 {index + 1}<small>{image.extension.toUpperCase()}</small></span>
                      <button type="button" onClick={() => downloadImage(image, index)}><Download size={16} /> 下载{image.extension.toUpperCase()}</button>
                    </figcaption>
                    {image.revisedPrompt ? <details><summary>查看优化后的描述</summary><p>{image.revisedPrompt}</p></details> : null}
                  </figure>
                ))}
              </div>
            ) : (
              <div className="generator-empty">
                <div><ImageIcon size={32} /></div>
                <strong>图片将在这里出现</strong>
                <p>填写左侧信息并开始生成，完成后可直接保存原图。</p>
              </div>
            )}
          </div>
        </section>

        <div className="generator-reassurance"><ShieldCheck size={16} /><span>明确失败不会消耗一次性 Key；结果不确定时需联系卖家核对</span></div>

        <section className="generator-examples" id="generator-examples" aria-labelledby="generator-examples-title">
          <div className="generator-examples-heading">
            <div>
              <span><Sparkles size={15} /> {imageExamples.length} 个中文 Prompt 灵感</span>
              <h2 id="generator-examples-title">从成品图开始，找到你的创作方向</h2>
              <p>覆盖电商商品图、中小学语文、数学、英语等 {exampleCategories.length - 1} 类场景，包含可直接复用的中文文案、公式与教学内容。</p>
            </div>
          </div>
          <div className="generator-example-toolbar">
            <label className="generator-example-search">
              <Search size={17} aria-hidden="true" />
              <span className="sr-only">搜索示例</span>
              <input
                type="search"
                value={exampleQuery}
                onChange={(event) => {
                  setExampleQuery(event.target.value)
                  setExamplePage(1)
                }}
                placeholder="搜索风格、主题或 Prompt"
              />
            </label>
            <div className="generator-example-categories" aria-label="示例分类">
              {exampleCategories.map((category) => {
                const count = category === '全部' ? imageExamples.length : (exampleCategoryCounts.get(category) ?? 0)
                return (
                  <button
                    type="button"
                    className={activeExampleCategory === category ? 'active' : ''}
                    aria-pressed={activeExampleCategory === category}
                    key={category}
                    onClick={() => {
                      setActiveExampleCategory(category)
                      setExamplePage(1)
                    }}
                  >
                    {category}<span>{count}</span>
                  </button>
                )
              })}
            </div>
          </div>
          <div className="generator-example-summary">
            <span>找到 <strong>{filteredExamples.length}</strong> 个示例</span>
            {filteredExamples.length > 0 ? <span>第 {examplePage} / {totalExamplePages} 页</span> : null}
          </div>
          <div className="generator-example-grid">
            {visibleExamples.map((example) => {
              const image = `/image-examples/${example.id}.webp`
              return (
              <article className="generator-example-card" key={example.id}>
                <a className="generator-example-image" href={image} target="_blank" rel="noreferrer" aria-label={`查看${example.title}大图`}>
                  <img src={image} alt={`${example.title}示例图`} width="1024" height="1024" loading="lazy" />
                  <span><Maximize2 size={15} /> 查看大图</span>
                </a>
                <div className="generator-example-body">
                  <span className="generator-example-category">{example.category}</span>
                  <h3>{example.title}</h3>
                  <div className="generator-example-prompt">
                    <div><strong>中文 Prompt</strong><small>对应上方成品图</small></div>
                    <p>{example.prompt}</p>
                  </div>
                  <button type="button" onClick={() => applyExamplePrompt(example)}>
                    <WandSparkles size={16} /> {appliedExampleID === example.id ? '已填入上方输入框' : '使用此 Prompt'}
                  </button>
                </div>
              </article>
              )
            })}
          </div>
          {filteredExamples.length === 0 ? (
            <div className="generator-example-empty">
              <Search size={25} />
              <strong>没有找到相关示例</strong>
              <p>换一个关键词，或选择“全部”分类再试试。</p>
            </div>
          ) : null}
          {totalExamplePages > 1 ? (
            <nav className="generator-example-pagination" aria-label="示例分页">
              <button type="button" disabled={examplePage === 1} onClick={() => setExamplePage((page) => Math.max(1, page - 1))}>
                <ArrowLeft size={16} /> 上一页
              </button>
              <div>
                {Array.from({ length: totalExamplePages }, (_, index) => index + 1).map((page) => (
                  <button type="button" className={examplePage === page ? 'active' : ''} aria-current={examplePage === page ? 'page' : undefined} key={page} onClick={() => setExamplePage(page)}>{page}</button>
                ))}
              </div>
              <button type="button" disabled={examplePage === totalExamplePages} onClick={() => setExamplePage((page) => Math.min(totalExamplePages, page + 1))}>
                下一页 <ArrowRight size={16} />
              </button>
            </nav>
          ) : null}
        </section>

        <section className="generator-help" id="generator-help" aria-labelledby="generator-help-title">
          <h2 id="generator-help-title">使用说明</h2>
          <div>
            <article><span>1</span><h3>粘贴完整 Key</h3><p>使用卖家发给你的 <code>rly_live_</code> Key，不要添加空格或引号。</p></article>
            <article><span>2</span><h3>描述想要的画面</h3><p>写清主体、场景、风格和光线，图片规格会根据订单自动识别。</p></article>
            <article><span>3</span><h3>保存生成结果</h3><p>成功后点击每张图片下方的下载按钮；一次性 Key 随即失效。</p></article>
          </div>
        </section>
      </main>
      <PublicFooter />
    </div>
  )
}
