export type CommerceCategory = 'beauty' | 'food' | 'digital' | 'home' | 'fashion' | 'jewelry'
export type CommerceScene = 'main' | 'lifestyle' | 'selling' | 'detail' | 'festival' | 'social'
export type CommerceStyle = 'clean' | 'luxury' | 'natural' | 'warm' | 'tech' | 'festival'
export type CommercePlatform = 'square' | 'xiaohongshu' | 'douyin' | 'detail' | 'wide'
export type CommerceResolution = '1k' | '2k' | '4k'

export const commerceCategories: Array<{ id: CommerceCategory; label: string }> = [
  { id: 'beauty', label: '美妆护肤' },
  { id: 'food', label: '食品饮料' },
  { id: 'digital', label: '数码家电' },
  { id: 'home', label: '家居生活' },
  { id: 'fashion', label: '服饰鞋包' },
  { id: 'jewelry', label: '珠宝配饰' },
]

export const commerceScenes: Array<{ id: CommerceScene; label: string; description: string }> = [
  { id: 'main', label: '白底主图', description: '干净白底、主体居中，适合商品首图' },
  { id: 'lifestyle', label: '场景种草', description: '把商品自然放进真实生活场景' },
  { id: 'selling', label: '卖点海报', description: '突出核心卖点并预留中文文案区域' },
  { id: 'detail', label: '细节特写', description: '强化材质、工艺和局部结构' },
  { id: 'festival', label: '节日促销', description: '节庆氛围和电商促销视觉' },
  { id: 'social', label: '社媒分享', description: '小红书、朋友圈等自然分享感' },
]

export const commerceStyles: Array<{ id: CommerceStyle; label: string; prompt: string; swatch: string }> = [
  { id: 'clean', label: '极简棚拍', prompt: '现代极简商业棚拍，柔和无影光，干净克制，留白充足', swatch: 'linear-gradient(135deg,#f7f8fa,#dce4ee)' },
  { id: 'luxury', label: '高级聚光', prompt: '高端奢华商业摄影，深色渐变背景，精致聚光与轮廓光', swatch: 'linear-gradient(135deg,#0b1020,#9c7a3f)' },
  { id: 'natural', label: '自然植萃', prompt: '清新自然的植物系场景，柔和日光，有机材质与轻盈空气感', swatch: 'linear-gradient(135deg,#dff4df,#719b72)' },
  { id: 'warm', label: '温暖居家', prompt: '温暖真实的居家生活场景，奶油色调，午后自然光，舒适亲切', swatch: 'linear-gradient(135deg,#fff0d2,#c6875f)' },
  { id: 'tech', label: '科技渐变', prompt: '未来感科技商业视觉，蓝紫渐变，精密光效，克制的数字空间', swatch: 'linear-gradient(135deg,#1262e8,#8b5cf6)' },
  { id: 'festival', label: '节庆红金', prompt: '现代东方节庆视觉，红金配色，层次丰富但不俗艳，适合促销活动', swatch: 'linear-gradient(135deg,#c82935,#f1bc54)' },
]

const platformSizes: Record<CommercePlatform, Record<CommerceResolution, string>> = {
  square: { '1k': '1024x1024', '2k': '2048x2048', '4k': '2880x2880' },
  xiaohongshu: { '1k': '768x1024', '2k': '1536x2048', '4k': '2480x3312' },
  douyin: { '1k': '864x1536', '2k': '1152x2048', '4k': '2160x3840' },
  detail: { '1k': '1024x1280', '2k': '2048x2560', '4k': '2576x3216' },
  wide: { '1k': '1536x864', '2k': '2048x1152', '4k': '3840x2160' },
}

export const commercePlatforms: Array<{ id: CommercePlatform; label: string; ratio: string }> = [
  { id: 'square', label: '电商方图', ratio: '1:1' },
  { id: 'xiaohongshu', label: '小红书', ratio: '3:4' },
  { id: 'douyin', label: '抖音竖版', ratio: '9:16' },
  { id: 'detail', label: '详情长图', ratio: '4:5' },
  { id: 'wide', label: '横版广告', ratio: '16:9' },
]

export function commerceOutputSize(platform: CommercePlatform, resolution: CommerceResolution) {
  return platformSizes[platform][resolution]
}

type CommercePromptInput = {
  category: CommerceCategory
  scene: CommerceScene
  style: CommerceStyle
  platform: CommercePlatform
  resolution: CommerceResolution
  productName: string
  headline: string
  points: string[]
  instructions: string
}

export function buildCommercePrompt(input: CommercePromptInput) {
  const category = commerceCategories.find((item) => item.id === input.category)?.label ?? '商品'
  const scene = commerceScenes.find((item) => item.id === input.scene)?.label ?? '商业商品图'
  const style = commerceStyles.find((item) => item.id === input.style) ?? commerceStyles[0]
  const platform = commercePlatforms.find((item) => item.id === input.platform) ?? commercePlatforms[0]
  const size = commerceOutputSize(input.platform, input.resolution)
  const points = input.points.map((point) => point.trim()).filter(Boolean)
  const textInstruction = input.headline.trim()
    ? `仅在画面预留的文案区准确呈现这句简体中文：“${input.headline.trim()}”。不得改字、漏字或添加其他文字。`
    : '画面中不要出现任何文字、字母、数字、水印或额外品牌标识。'

  return [
    '任务：以我上传的商品照片为唯一商品参考，制作一张可直接用于中国电商和社交媒体的商业图片。',
    `品类：${category}。商品名称：${input.productName.trim() || '以参考图中的商品为准'}。`,
    `用途：${scene}，平台为${platform.label}（${platform.ratio}），目标尺寸 ${size}。`,
    `视觉风格：${style.prompt}。`,
    points.length ? `需要表达的卖点：${points.join('；')}。用场景、道具、光线和构图表达，不要凭空改写商品包装。` : '',
    textInstruction,
    input.instructions.trim() ? `补充要求：${input.instructions.trim()}。` : '',
    '商品一致性是最高优先级：严格保留参考图中商品的外形、比例、结构、材质、颜色、包装、Logo和已有文字；不要重绘、替换、增删或扭曲商品本体，不要虚构配件。',
    '构图要求：商品必须清晰完整，边缘自然，光影方向一致，接触阴影真实，背景与商品透视匹配，画面精致但不过度装饰。',
    '输出要求：只输出最终商业图片，不要拼接对比图，不要添加说明框、尺寸线、界面元素或水印。',
  ].filter(Boolean).join('\n')
}
