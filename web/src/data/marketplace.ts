import type { Plan } from './orders'
import { apiFetch } from '../api/client'

export const industries = {
  food: '餐饮美食',
  retail: '电商零售',
  store: '实体门店',
  social: '自媒体',
  business: '企业办公',
}

export type Industry = keyof typeof industries
export type Service = {
  id: string
  name: string
  industry: Industry
  version: number
  priceFen: number
  fields: Field[]
  delivery: string
  description: string
  materials: string[]
  keywords: string
  examples: string[]
  studio?: '/commerce-studio' | '/content-studio'
}

export type Field = {
  key: string
  label: string
  type: 'text' | 'textarea' | 'number' | 'date' | 'select' | 'images'
  hint?: string
  required: boolean
  options?: string[]
  limit?: number
}
export type Product = Service & { priority: number; published: boolean; template: string; production: Plan }

export const catalogue = {
  queryKey: ['marketplace'],
  queryFn: () => apiFetch<Service[]>('/api/public/products'),
  staleTime: 0,
}
export const price = (item: Service) => '¥' + (item.priceFen / 100).toFixed(2)

export const showcases = [
  { product: 'promotion', title: '甜品店 · 周末优惠', heading: '周末甜蜜时光', caption: '草莓蛋糕  /  第二份半价', tone: 'berry' },
  { product: 'moments', title: '饮品店 · 新品发布', heading: '鲜果气泡季', caption: '三款清爽果饮  /  今日上新', tone: 'lime' },
  { product: 'recruitment', title: '门店 · 招聘启事', heading: '寻找新伙伴', caption: '招聘全职店员  /  欢迎到店咨询', tone: 'navy' },
  { product: 'product-photos', title: '数码店 · 商品展示', heading: '轻享好声音', caption: '无线头戴耳机  /  银灰色', tone: 'navy' },
]

export const getIndustry = (id?: string) => id && Object.hasOwn(industries, id) ? industries[id as Industry] : undefined
export const exampleURL = (image: string, admin = false) => image.startsWith('upload-')
  ? (admin ? '/api/admin/examples/' : '/api/public/examples/') + image
  : '/image-examples/' + image + '.webp'

export function matchesService(service: Service, query: string) {
  const terms = query.toLowerCase().trim().split(/\s+/)
  const fields = [service.name, industries[service.industry], service.delivery, ...service.keywords.split(' ')]
  return terms.every(term => fields.some(field => field.toLowerCase().includes(term) || (field.length >= 2 && term.includes(field.toLowerCase()))))
}
