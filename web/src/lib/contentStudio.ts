export type StudioPlatform = 'xiaohongshu' | 'wechat' | 'custom'
export type StudioContentKind = 'commerce' | 'education'
export type StudioTheme = 'fresh' | 'natural' | 'tech' | 'warm'

export type StudioCustomSize = {
  width: number
  height: number
}

export type StudioDraft = {
  title: string
  subtitle: string
  points: string[]
}

export type StudioCard = {
  id: string
  label: string
  kicker: string
  title: string
  body: string
  layout: 'cover' | 'statement' | 'detail' | 'summary'
}

export type StudioThemeDefinition = {
  id: StudioTheme
  label: string
  background: string
  surface: string
  accent: string
  ink: string
  muted: string
}

export const studioThemes: StudioThemeDefinition[] = [
  { id: 'fresh', label: '清新简约', background: '#eaf4ff', surface: '#f8fbff', accent: '#1764eb', ink: '#071a36', muted: '#526987' },
  { id: 'natural', label: '自然清新', background: '#eaf6ed', surface: '#f8fcf8', accent: '#27865b', ink: '#153529', muted: '#587466' },
  { id: 'tech', label: '科技质感', background: '#eeeaff', surface: '#faf9ff', accent: '#6655d9', ink: '#211b49', muted: '#655f83' },
  { id: 'warm', label: '温暖柔和', background: '#faefe0', surface: '#fffaf4', accent: '#c36b2c', ink: '#482512', muted: '#81634f' },
]

export const studioSamples: Record<StudioContentKind, StudioDraft> = {
  commerce: {
    title: '随行鲜榨，也能很轻松',
    subtitle: '通勤党的轻负担果汁方案',
    points: ['锁住新鲜营养，现榨现喝', '轻巧便携，通勤出差无负担', '一键清洗，省时更省心'],
  },
  education: {
    title: '三步读懂分数的意义',
    subtitle: '小学三年级数学知识卡',
    points: ['平均分是理解分数的前提', '分母表示平均分成的份数', '分子表示实际取出的份数'],
  },
}

export const studioCustomSizeLimits = { min: 256, max: 4096, step: 16 } as const

export function normalizeStudioCustomSize(size: StudioCustomSize): StudioCustomSize {
	const normalize = (value: number) => {
		const clamped = Math.min(studioCustomSizeLimits.max, Math.max(studioCustomSizeLimits.min, Math.round(value || 1024)))
		return Math.round(clamped / studioCustomSizeLimits.step) * studioCustomSizeLimits.step
	}
	return { width: normalize(size.width), height: normalize(size.height) }
}

export function buildStudioCards(draft: StudioDraft, platform: StudioPlatform, kind: StudioContentKind): StudioCard[] {
  const points = draft.points.length ? draft.points.map((point) => point.trim() || '请填写内容要点') : ['请填写内容要点']
  if (kind === 'education') {
    const detailBodies = [
      '用清晰的概念建立知识框架，再进入例题和练习。',
      '把抽象知识放进具体情境，更容易理解和记忆。',
      '结合图示、关键词和例题，把知识真正转化为能力。',
    ]
    const cards: StudioCard[] = [
      { id: 'cover', label: '封面', kicker: '今天学什么', title: draft.title, body: draft.subtitle, layout: 'cover' },
      ...points.map((point, index): StudioCard => ({
        id: `knowledge-${index + 1}`,
        label: `知识点 ${index + 1}`,
        kicker: `知识拆解 ${String(index + 1).padStart(2, '0')}`,
        title: point,
        body: index === 0 ? draft.subtitle : detailBodies[index % detailBodies.length],
        layout: index === 0 ? 'statement' : 'detail',
      })),
      { id: 'mistake', label: '易错提醒', kicker: '别在这里丢分', title: '先看条件，再判断单位和关系', body: '做完后回到题目条件逐项检查，避免概念混淆。', layout: 'statement' },
      { id: 'summary', label: '复习总结', kicker: '今天的收获', title: draft.title, body: `${points.join('；')}。`, layout: 'summary' },
    ]
    return cards
  }

  const detailBodies = [
    '从真实使用场景出发，快速理解产品带来的改变。',
    '把核心优势放进日常场景，让用户一眼看懂价值。',
    '少一点繁琐步骤，让好体验更容易被感知和记住。',
  ]
  const cards: StudioCard[] = [
    { id: 'cover', label: '封面', kicker: '轻松生活提案', title: draft.title, body: draft.subtitle, layout: 'cover' },
    { id: 'pain', label: '痛点', kicker: '你是不是也这样', title: '早起没时间，想喝新鲜果汁怎么办？', body: draft.subtitle, layout: 'statement' },
    ...points.map((point, index): StudioCard => ({
      id: `selling-${index + 1}`,
      label: `卖点 ${index + 1}`,
      kicker: `核心卖点 ${String(index + 1).padStart(2, '0')}`,
      title: point,
      body: detailBodies[index % detailBodies.length],
      layout: 'detail',
    })),
    { id: 'summary', label: '总结', kicker: '每天一点刚刚好', title: '把轻松和好体验，都带在身边', body: points.join(' · '), layout: 'summary' },
  ]
  return platform === 'wechat' ? cards.filter((_, index) => index !== 1) : cards
}

export function studioOutputSize(platform: StudioPlatform, cardIndex: number, customSize: StudioCustomSize = { width: 1024, height: 1024 }) {
  if (platform === 'xiaohongshu') return { width: 1080, height: 1440, label: '1080 × 1440 · 3:4' }
  if (platform === 'custom') {
    const normalized = normalizeStudioCustomSize(customSize)
    return { ...normalized, label: `${normalized.width} × ${normalized.height} · 自定义` }
  }
  if (cardIndex === 0) return { width: 900, height: 383, label: '900 × 383 · 2.35:1' }
  return { width: 1080, height: 720, label: '1080 × 720 · 3:2' }
}

function roundedRect(context: CanvasRenderingContext2D, x: number, y: number, width: number, height: number, radius: number) {
  const safeRadius = Math.min(radius, width / 2, height / 2)
  context.beginPath()
  context.roundRect(x, y, width, height, safeRadius)
}

function wrapText(context: CanvasRenderingContext2D, text: string, maxWidth: number, maxLines: number) {
  const characters = Array.from(text.trim())
  const lines: string[] = []
  let current = ''
  for (const character of characters) {
    const candidate = current + character
    if (current && context.measureText(candidate).width > maxWidth) {
      lines.push(current)
      current = character
      if (lines.length === maxLines - 1) break
    } else {
      current = candidate
    }
  }
  const consumed = lines.join('').length
  const remaining = characters.slice(consumed).join('')
  if (remaining) {
    let finalLine = remaining
    while (context.measureText(finalLine).width > maxWidth && finalLine.length > 1) finalLine = finalLine.slice(0, -1)
    if (finalLine.length < remaining.length && finalLine.length > 1) finalLine = `${finalLine.slice(0, -1)}…`
    lines.push(finalLine)
  }
  return lines.slice(0, maxLines)
}

function loadImage(source: string) {
  return new Promise<HTMLImageElement>((resolve, reject) => {
    const image = new Image()
    image.decoding = 'async'
	if (/^https?:\/\//i.test(source)) image.crossOrigin = 'anonymous'
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error('视觉素材加载失败'))
    image.src = source
  })
}

function drawCoverImage(context: CanvasRenderingContext2D, image: HTMLImageElement, width: number, height: number) {
  const targetX = width * 0.43
  const targetWidth = width * 0.57
  const scale = Math.max(targetWidth / image.naturalWidth, height / image.naturalHeight)
  const sourceWidth = targetWidth / scale
  const sourceHeight = height / scale
  const sourceX = Math.max(0, (image.naturalWidth - sourceWidth) / 2)
  const sourceY = Math.max(0, (image.naturalHeight - sourceHeight) / 2)
  context.drawImage(image, sourceX, sourceY, sourceWidth, sourceHeight, targetX, 0, targetWidth, height)
  const fade = context.createLinearGradient(targetX - width * 0.08, 0, targetX + width * 0.2, 0)
  fade.addColorStop(0, 'rgba(255,255,255,1)')
  fade.addColorStop(1, 'rgba(255,255,255,0)')
  context.fillStyle = fade
  context.fillRect(targetX - width * 0.08, 0, width * 0.3, height)
}

export async function renderStudioCard(
  card: StudioCard,
  index: number,
  total: number,
  platform: StudioPlatform,
  theme: StudioThemeDefinition,
  visualSource?: string,
  customSize?: StudioCustomSize,
) {
  const { width, height } = studioOutputSize(platform, index, customSize)
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) throw new Error('当前浏览器不支持图片导出')

  const background = context.createLinearGradient(0, 0, width, height)
  background.addColorStop(0, theme.surface)
  background.addColorStop(1, theme.background)
  context.fillStyle = background
  context.fillRect(0, 0, width, height)

  if (visualSource) {
    try {
      const image = await loadImage(visualSource)
      drawCoverImage(context, image, width, height)
    } catch {
      // The template remains exportable even if a remote visual is unavailable.
    }
  }

  const isWide = width / height >= 1.25
  const margin = Math.round(width * (isWide ? 0.065 : 0.075))
  const contentWidth = visualSource ? width * 0.5 : width - margin * 2
  const pageText = `${String(index + 1).padStart(2, '0')} / ${String(total).padStart(2, '0')}`

  context.fillStyle = theme.accent
  context.font = `700 ${Math.round(width * 0.025)}px "PingFang SC", "Microsoft YaHei", sans-serif`
  context.fillText(card.kicker, margin, margin * 1.15)

  context.textAlign = 'right'
  context.fillStyle = theme.ink
  context.font = `700 ${Math.round(width * 0.025)}px Inter, sans-serif`
  context.fillText(pageText, width - margin, margin * 1.15)
  context.textAlign = 'left'

  const titleSize = Math.round(width * (isWide ? 0.064 : 0.07))
  const lineHeight = Math.round(titleSize * 1.18)
  context.fillStyle = theme.ink
  context.font = `800 ${titleSize}px "PingFang SC", "Microsoft YaHei", sans-serif`
  const titleLines = wrapText(context, card.title, contentWidth, isWide ? 2 : 3)
  const titleY = isWide ? height * 0.34 : height * 0.23
  titleLines.forEach((line, lineIndex) => context.fillText(line, margin, titleY + lineIndex * lineHeight))

  const bodyY = titleY + titleLines.length * lineHeight + Math.round(height * 0.04)
  context.fillStyle = theme.muted
  context.font = `500 ${Math.round(width * (isWide ? 0.031 : 0.034))}px "PingFang SC", "Microsoft YaHei", sans-serif`
  const bodyLines = wrapText(context, card.body, contentWidth, isWide ? 2 : 4)
  bodyLines.forEach((line, lineIndex) => context.fillText(line, margin, bodyY + lineIndex * Math.round(width * 0.052)))

  const accentY = isWide ? height - margin * 0.62 : height - margin * 1.25
  context.fillStyle = theme.accent
  roundedRect(context, margin, accentY, Math.round(width * 0.085), Math.max(6, Math.round(height * 0.006)), 999)
  context.fill()

  context.fillStyle = theme.ink
  context.globalAlpha = 0.68
  context.font = `600 ${Math.round(width * 0.021)}px "PingFang SC", "Microsoft YaHei", sans-serif`
  context.fillText(card.label, margin, height - margin * 0.54)
  context.globalAlpha = 1

  return new Promise<Blob>((resolve, reject) => {
    canvas.toBlob((blob) => blob ? resolve(blob) : reject(new Error('图片导出失败')), 'image/png')
  })
}

export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
