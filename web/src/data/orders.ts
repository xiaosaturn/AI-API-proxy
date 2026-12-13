export type Plan = {
  textModel: string
  imageModel: string
  quality: string
  images: { label: string; size: string }[]
}
export const stages = { queued: '排队中', making: 'AI 制作中', delivered: '已交付', failed: '制作异常' }
export type Stage = keyof typeof stages
export type Delivery = { position: number; label: string; mime: string; size: number }
export type Order = {
  id: string; name: string; delivery: string; status: Stage; priceFen: number
  completed: number; total: number; createdAt: string; deliveredAt?: string; deferred?: boolean
  files?: Delivery[]; lastError?: string; attempts?: number; channel?: string; production?: Plan
}
export const uuid = /^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/
export const guestKey = 'saturn-guest-orders'
type Receipt = { id: string; name: string; code: string; createdAt: string }
export function guestOrders(): Receipt[] {
  try {
    const items: Receipt[] = JSON.parse(sessionStorage.getItem(guestKey) || '[]')
    return items.filter(item => uuid.test(item.id) && uuid.test(item.code) && Date.now() - Date.parse(item.createdAt) < 30 * 86400000)
  } catch { return [] }
}
export function rememberOrder(receipt: Receipt) {
  try {
    sessionStorage.setItem(guestKey, JSON.stringify([receipt, ...guestOrders().filter(o => o.id !== receipt.id)].slice(0, 100)))
  } catch { /* The private link also works when storage is unavailable. */ }
}
