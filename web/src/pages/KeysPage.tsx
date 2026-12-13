import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Eye, EyeOff, Plus, ShieldCheck, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { APIError, apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { Modal } from '../components/Modal'
import { formatDateTime } from '../lib/format'
import type { APIKey } from '../types'

function errorMessage(reason: unknown, fallback: string) {
  return reason instanceof APIError ? reason.message : fallback
}

export function KeysPage() {
  const client = useQueryClient()
  const [createOpen, setCreateOpen] = useState(false)
  const [createdSecret, setCreatedSecret] = useState('')
  const [createError, setCreateError] = useState('')
  const [pageError, setPageError] = useState('')
  const [revealedKeys, setRevealedKeys] = useState<Record<string, string>>({})
  const [copiedKeyID, setCopiedKeyID] = useState('')

  const keys = useQuery({
    queryKey: ['keys'],
    queryFn: () => apiFetch<{ items: APIKey[] }>('/api/keys'),
  })
  const create = useMutation({
    mutationFn: (body: { name: string; rpm_limit: number }) =>
      apiFetch<{ key: APIKey; secret: string }>('/api/keys', { method: 'POST', body: JSON.stringify(body) }),
    onSuccess: (result) => {
      setCreateOpen(false)
      setCreatedSecret(result.secret)
      void client.invalidateQueries({ queryKey: ['keys'] })
    },
    onError: (reason) => setCreateError(errorMessage(reason, '创建失败')),
  })
  const reveal = useMutation({
    mutationFn: (id: string) => apiFetch<{ secret: string }>(`/api/keys/${id}/reveal`, { method: 'POST' }),
    onSuccess: (result, id) => {
      setRevealedKeys((current) => ({ ...current, [id]: result.secret }))
    },
    onError: (reason) => setPageError(errorMessage(reason, '无法查看密钥')),
  })
  const revoke = useMutation({
    mutationFn: (id: string) => apiFetch<void>(`/api/keys/${id}`, { method: 'DELETE' }),
    onSuccess: (_, id) => {
      setRevealedKeys((current) => {
        const next = { ...current }
        delete next[id]
        return next
      })
      void client.invalidateQueries({ queryKey: ['keys'] })
    },
    onError: (reason) => setPageError(errorMessage(reason, '吊销失败')),
  })

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setCreateError('')
    const form = new FormData(event.currentTarget)
    create.mutate({ name: String(form.get('name')), rpm_limit: Number(form.get('rpm_limit')) })
  }

  function toggleReveal(key: APIKey) {
    setPageError('')
    if (revealedKeys[key.id]) {
      setRevealedKeys((current) => {
        const next = { ...current }
        delete next[key.id]
        return next
      })
      return
    }
    reveal.mutate(key.id)
  }

  async function copySecret(secret: string, keyID: string) {
    try {
      await navigator.clipboard.writeText(secret)
      setCopiedKeyID(keyID)
    } catch {
      setPageError('复制失败，请手动选择密钥复制')
    }
  }

  return (
    <div className="page">
      <header className="page-heading action-heading">
        <div>
          <span className="eyebrow">凭证管理</span>
          <h1>API 密钥</h1>
          <p>注册时已自动生成默认密钥；如需隔离不同应用，可创建额外密钥。</p>
        </div>
        <button className="button primary" onClick={() => { setCreateError(''); setCreateOpen(true) }}>
          <Plus size={17} /> 创建额外密钥
        </button>
      </header>
      <div className="notice notice-neutral">
        <ShieldCheck size={18} /> 密钥已加密保存，可随时按需查看和复制。仍建议仅在服务端使用，不要写入前端代码。
      </div>
      {pageError && <ErrorNotice message={pageError} />}
      <section className="panel">
        {keys.isPending ? <Loading /> : keys.isError ? <ErrorNotice message="无法加载 API 密钥" /> : !keys.data?.items.length ? (
          <EmptyState title="正在准备默认密钥" description="刷新页面后仍未出现时，请联系管理员。" />
        ) : (
          <div className="table-scroll">
            <table>
              <thead><tr><th>名称</th><th>密钥</th><th>RPM</th><th>最后使用</th><th>创建时间</th><th>状态</th><th /></tr></thead>
              <tbody>
                {keys.data.items.map((key) => {
                  const secret = revealedKeys[key.id]
                  const revealing = reveal.isPending && reveal.variables === key.id
                  return (
                    <tr key={key.id}>
                      <td><strong>{key.name}</strong></td>
                      <td>
                        <div className="api-key-value">
                          <code>{secret ?? `${key.prefix}••••••••${key.suffix}`}</code>
                          {key.secret_available ? (
                            <button className="icon-button small" disabled={revealing} title={secret ? '隐藏完整密钥' : '查看完整密钥'} onClick={() => toggleReveal(key)}>
                              {secret ? <EyeOff size={15} /> : <Eye size={15} />}
                            </button>
                          ) : <span className="key-unavailable">无法查看</span>}
                          {secret && (
                            <button className="icon-button small" title="复制完整密钥" onClick={() => void copySecret(secret, key.id)}>
                              {copiedKeyID === key.id ? <Check size={15} /> : <Copy size={15} />}
                            </button>
                          )}
                        </div>
                      </td>
                      <td>{key.rpm_limit}</td>
                      <td>{formatDateTime(key.last_used_at)}</td>
                      <td>{formatDateTime(key.created_at)}</td>
                      <td><span className={`status status-${key.status}`}>{key.status === 'active' ? '有效' : '已吊销'}</span></td>
                      <td>{key.status === 'active' && (
                        <button className="icon-button danger" title="吊销密钥" onClick={() => { if (window.confirm(`确认吊销“${key.name}”？此操作不可撤销。`)) revoke.mutate(key.id) }}>
                          <Trash2 size={16} />
                        </button>
                      )}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {createOpen && (
        <Modal title="创建额外 API 密钥" description="默认密钥已在注册时生成；额外密钥适合隔离应用或环境。" onClose={() => setCreateOpen(false)}>
          <form className="stack-form" onSubmit={submit}>
            {createError && <ErrorNotice message={createError} />}
            <label>密钥名称<input name="name" minLength={2} maxLength={80} required placeholder="例如：生产环境后端" /></label>
            <label>每分钟请求上限<input name="rpm_limit" type="number" min={1} max={10000} defaultValue={60} required /></label>
            <div className="modal-actions">
              <button className="button secondary" type="button" onClick={() => setCreateOpen(false)}>取消</button>
              <button className="button primary" disabled={create.isPending}>{create.isPending ? '创建中…' : '创建密钥'}</button>
            </div>
          </form>
        </Modal>
      )}
      {createdSecret && (
        <Modal title="密钥创建成功" description="之后仍可在密钥列表中再次查看完整密钥。" onClose={() => setCreatedSecret('')}>
          <div className="secret-box">
            <code>{createdSecret}</code>
            <button className="button secondary" onClick={() => void copySecret(createdSecret, 'created')}>
              {copiedKeyID === 'created' ? <Check size={16} /> : <Copy size={16} />} 复制
            </button>
          </div>
          <div className="modal-actions"><button className="button primary" onClick={() => setCreatedSecret('')}>完成</button></div>
        </Modal>
      )}
    </div>
  )
}
