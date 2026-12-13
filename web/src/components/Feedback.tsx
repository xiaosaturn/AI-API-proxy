import { LoaderCircle } from 'lucide-react'

export function Loading({ label = '正在加载' }: { label?: string }) {
  return (
    <div className="state-message" role="status">
      <LoaderCircle className="spin" size={22} />
      <span>{label}</span>
    </div>
  )
}

export function ErrorNotice({ message }: { message: string }) {
  return <div className="notice notice-error" role="alert">{message}</div>
}

export function EmptyState({ title, description }: { title: string; description: string }) {
  return (
    <div className="empty-state">
      <div className="empty-mark" aria-hidden="true" />
      <strong>{title}</strong>
      <p>{description}</p>
    </div>
  )
}
