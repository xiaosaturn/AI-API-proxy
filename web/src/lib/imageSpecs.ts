export const imagePriceSizes = [
  { value: '1024x1024', label: '方形 · 1024 × 1024' },
  { value: '1536x1024', label: '横向 · 1536 × 1024' },
  { value: '1024x1536', label: '竖向 · 1024 × 1536' },
] as const

export const imageTargetPresetGroups = [
  {
    name: '1K',
    label: '1K 常用尺寸',
    sizes: [
      { value: '1024x1024', scene: '正方商品图、头像、封面缩略图' },
      { value: '1536x1024', scene: '3:2 横图' },
      { value: '1024x1536', scene: '2:3 竖图' },
      { value: '1024x768', scene: '4:3 横图' },
      { value: '768x1024', scene: '3:4 竖图' },
      { value: '1280x1024', scene: '5:4 横图' },
      { value: '1024x1280', scene: '4:5 竖图' },
      { value: '1536x864', scene: '16:9 横图' },
      { value: '864x1536', scene: '9:16 竖图' },
      { value: '2048x1024', scene: '2:1 宽图' },
      { value: '1024x2048', scene: '1:2 长竖图' },
      { value: '1536x512', scene: '3:1 超宽横图' },
      { value: '512x1536', scene: '1:3 超长竖图' },
      { value: '2016x864', scene: '21:9 横图' },
      { value: '864x2016', scene: '9:21 竖图' },
    ],
  },
  {
    name: '2K',
    label: '2K 常用尺寸',
    sizes: [
      { value: '2048x2048', scene: '2K 正方图' },
      { value: '2048x1360', scene: '3:2 横图' },
      { value: '1360x2048', scene: '2:3 竖图' },
      { value: '2048x1536', scene: '4:3 横图' },
      { value: '1536x2048', scene: '3:4 竖图' },
      { value: '2560x2048', scene: '5:4 横图' },
      { value: '2048x2560', scene: '4:5 竖图' },
      { value: '2048x1152', scene: '16:9 横图' },
      { value: '1152x2048', scene: '9:16 竖图' },
      { value: '2688x1344', scene: '2:1 宽图' },
      { value: '1344x2688', scene: '1:2 长竖图' },
      { value: '3072x1024', scene: '3:1 超宽横图' },
      { value: '1024x3072', scene: '1:3 超长竖图' },
      { value: '2688x1152', scene: '21:9 横图' },
      { value: '1152x2688', scene: '9:21 竖图' },
    ],
  },
  {
    name: '4K',
    label: '4K 常用尺寸',
    sizes: [
      { value: '2880x2880', scene: '4K 正方图' },
      { value: '3520x2336', scene: '3:2 横图' },
      { value: '2336x3520', scene: '2:3 竖图' },
      { value: '3312x2480', scene: '4:3 横图' },
      { value: '2480x3312', scene: '3:4 竖图' },
      { value: '3216x2576', scene: '5:4 横图' },
      { value: '2576x3216', scene: '4:5 竖图' },
      { value: '3840x2160', scene: '16:9 横图' },
      { value: '2160x3840', scene: '9:16 竖图' },
      { value: '3840x1920', scene: '2:1 宽图' },
      { value: '1920x3840', scene: '1:2 长竖图' },
      { value: '3840x1280', scene: '3:1 超宽横图' },
      { value: '1280x3840', scene: '1:3 超长竖图' },
      { value: '3840x1648', scene: '21:9 横图' },
      { value: '1648x3840', scene: '9:21 竖图' },
    ],
  },
] as const

export const imageTargetPresets = imageTargetPresetGroups.flatMap((group) => group.sizes.map((size) => ({
  value: size.value,
  label: `${group.name} · ${size.scene} · ${size.value.replace('x', ' × ')}`,
})))

export const imageDimensionLimits = { min: 256, max: 4096, step: 16 } as const
export const officialImageLimits = {
  minPixels: 655_360,
  maxPixels: 8_294_400,
  maxEdge: 3_840,
  maxRatio: 3,
  edgeStep: 16,
} as const

export function parseImageSize(value: string) {
  const match = value.trim().toLowerCase().match(/^(\d{1,4})x(\d{1,4})$/)
  if (!match) return null
  const width = Number(match[1])
  const height = Number(match[2])
  if (width < imageDimensionLimits.min || width > imageDimensionLimits.max ||
      height < imageDimensionLimits.min || height > imageDimensionLimits.max ||
      width % imageDimensionLimits.step !== 0 || height % imageDimensionLimits.step !== 0) return null
  return { width, height, value: `${width}x${height}` }
}

export function imagePricingSize(value: string) {
  const target = parseImageSize(value) ?? { width: 1024, height: 1024 }
  const targetRatio = target.width / target.height
  return imagePriceSizes.reduce((best, candidate) => {
    const dimensions = parseImageSize(candidate.value)!
    const distance = Math.abs(Math.log(targetRatio / (dimensions.width / dimensions.height)))
    const bestDimensions = parseImageSize(best.value)!
    const bestDistance = Math.abs(Math.log(targetRatio / (bestDimensions.width / bestDimensions.height)))
    if (distance < bestDistance - 1e-9) return candidate
    if (Math.abs(distance - bestDistance) <= 1e-9 && dimensions.width * dimensions.height > bestDimensions.width * bestDimensions.height) return candidate
    return best
  }, imagePriceSizes[0]).value
}

function isOfficialCanvas(width: number, height: number) {
  const pixels = width * height
  const ratio = width / height
  return width % officialImageLimits.edgeStep === 0 && height % officialImageLimits.edgeStep === 0 &&
    width <= officialImageLimits.maxEdge && height <= officialImageLimits.maxEdge &&
    pixels >= officialImageLimits.minPixels && pixels <= officialImageLimits.maxPixels &&
    ratio >= 1 / officialImageLimits.maxRatio && ratio <= officialImageLimits.maxRatio
}

export function imageUpstreamSize(value: string) {
  const target = parseImageSize(value)
  if (!target) return ''
  if (isOfficialCanvas(target.width, target.height)) return target.value

  const targetRatio = Math.max(1 / officialImageLimits.maxRatio, Math.min(officialImageLimits.maxRatio, target.width / target.height))
  const targetPixels = Math.max(officialImageLimits.minPixels, Math.min(officialImageLimits.maxPixels, target.width * target.height))
  let best = ''
  let bestScore = Number.POSITIVE_INFINITY
  let bestAreaDistance = Number.POSITIVE_INFINITY
  let bestPixels = 0
  for (let width = officialImageLimits.edgeStep; width <= officialImageLimits.maxEdge; width += officialImageLimits.edgeStep) {
    for (let height = officialImageLimits.edgeStep; height <= officialImageLimits.maxEdge; height += officialImageLimits.edgeStep) {
      if (!isOfficialCanvas(width, height)) continue
      const pixels = width * height
      const ratioDistance = Math.abs(Math.log((width / height) / targetRatio))
      const areaDistance = Math.abs(Math.log(pixels / targetPixels))
      const score = ratioDistance * 100 + areaDistance
      if (score < bestScore - 1e-12 ||
          (Math.abs(score - bestScore) <= 1e-12 && areaDistance < bestAreaDistance - 1e-12) ||
          (Math.abs(score - bestScore) <= 1e-12 && Math.abs(areaDistance - bestAreaDistance) <= 1e-12 && pixels > bestPixels)) {
        best = `${width}x${height}`
        bestScore = score
        bestAreaDistance = areaDistance
        bestPixels = pixels
      }
    }
  }
  return best
}

export function imageOutputTokens(size: string, quality: string) {
  const dimensions = parseImageSize(size)
  if (!dimensions || !isOfficialCanvas(dimensions.width, dimensions.height)) return 0
  const qualitySide = { low: 16, medium: 48, high: 96 }[quality]
  if (!qualitySide) return 0
  const longSide = Math.max(dimensions.width, dimensions.height)
  const shortSide = Math.min(dimensions.width, dimensions.height)
  const scaledShort = Math.round(qualitySide * shortSide / longSide)
  const gridWidth = dimensions.width >= dimensions.height ? qualitySide : scaledShort
  const gridHeight = dimensions.width >= dimensions.height ? scaledShort : qualitySide
  return Math.ceil(gridWidth * gridHeight * (2_000_000 + dimensions.width * dimensions.height) / 4_000_000)
}

export const imageQualities = [
  { value: 'low', label: 'Low · 草稿' },
  { value: 'medium', label: 'Medium · 标准' },
  { value: 'high', label: 'High · 精细' },
] as const

export const imageFormats = [
  { value: 'png', label: 'PNG · 无损' },
  { value: 'jpeg', label: 'JPEG · 更快' },
  { value: 'webp', label: 'WebP · 更小' },
] as const

export function imageQualityLabel(value: string) {
  return imageQualities.find((quality) => quality.value === value)?.label ?? value
}
