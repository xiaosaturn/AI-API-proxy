import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, KeyRound, Pencil, Plus, RefreshCcw, ShieldCheck, Trash2, TriangleAlert, X } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { APIError, apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { Modal } from '../components/Modal'
import { formatDateTime } from '../lib/format'
import type { OpenAIChannel } from '../types'

const officialBaseURL = 'https://api.openai.com/v1'

type ChannelPayload = {
  name: string
  api_key: string
  base_url: string
  enabled: boolean
  priority: number
  weight: number
  model_allowlist: string[]
}

type CheckFeedback = {
  tone: 'success' | 'warning' | 'error'
  title: string
  message: string
}

function errorMessage(reason: unknown, fallback: string) {
  return reason instanceof APIError ? reason.message : fallback
}

export function AdminOpenAIPage() {
  const client = useQueryClient()
  const [editing, setEditing] = useState<OpenAIChannel | 'new' | null>(null)
  const [error, setError] = useState('')
  const [checkFeedback, setCheckFeedback] = useState<CheckFeedback | null>(null)
  const channels = useQuery({
    queryKey: ['openai-channels'],
    queryFn: () => apiFetch<{ items: OpenAIChannel[] }>('/api/admin/openai'),
  })
  const save = useMutation({
    mutationFn: ({ id, body }: { id?: string; body: ChannelPayload }) => apiFetch<OpenAIChannel>(id ? `/api/admin/openai/${id}` : '/api/admin/openai', {
      method: id ? 'PUT' : 'POST',
      body: JSON.stringify(body),
    }),
    onSuccess: () => {
      setEditing(null)
      setError('')
      void client.invalidateQueries({ queryKey: ['openai-channels'] })
      void client.invalidateQueries({ queryKey: ['dashboard'] })
    },
    onError: (reason) => setError(errorMessage(reason, '保存渠道失败')),
  })
  const check = useMutation({
    mutationFn: (id: string) => apiFetch<OpenAIChannel>(`/api/admin/openai/${id}/check`, { method: 'POST' }),
    onMutate: () => {
      setError('')
      setCheckFeedback(null)
    },
    onSuccess: (channel) => {
      setCheckFeedback(channel.healthy ? {
        tone: 'success',
        title: '渠道检测成功',
        message: `“${channel.name}”已成功连接上游 /models 接口。`,
      } : {
        tone: 'warning',
        title: '渠道连接异常',
        message: `“${channel.name}”未通过检测，请检查 Base URL、API Key 和上游服务状态。`,
      })
      void Promise.all([
        client.invalidateQueries({ queryKey: ['openai-channels'] }),
        client.invalidateQueries({ queryKey: ['dashboard'] }),
      ])
    },
    onError: (reason) => {
      const message = errorMessage(reason, '渠道检测失败')
      setError(message)
      setCheckFeedback({ tone: 'error', title: '渠道检测失败', message })
    },
  })
  const remove = useMutation({
    mutationFn: (id: string) => apiFetch<void>(`/api/admin/openai/${id}`, { method: 'DELETE' }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['openai-channels'] })
      void client.invalidateQueries({ queryKey: ['dashboard'] })
    },
    onError: (reason) => setError(errorMessage(reason, '删除渠道失败')),
  })

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const models = String(form.get('models'))
      .split(/[\n,，]/)
      .map((model) => model.trim())
      .filter(Boolean)
    setError('')
    save.mutate({
      id: editing === 'new' || editing === null ? undefined : editing.id,
      body: {
        name: String(form.get('name')).trim(),
        api_key: String(form.get('api_key')).trim(),
        base_url: String(form.get('base_url')).trim(),
        enabled: form.get('enabled') === 'on',
        priority: Number(form.get('priority')),
        weight: Number(form.get('weight')),
        model_allowlist: models,
      },
    })
  }

  const items = channels.data?.items ?? []
  const enabledCount = items.filter((channel) => channel.enabled).length
  const healthyCount = items.filter((channel) => channel.enabled && channel.healthy).length

  return (
    <div className="page">
      {checkFeedback && (
        <div className={`channel-check-toast ${checkFeedback.tone}`} role="status" aria-live="polite">
          <span className="channel-check-toast-icon">{checkFeedback.tone === 'success' ? <CheckCircle2 size={21} /> : <TriangleAlert size={21} />}</span>
          <div><strong>{checkFeedback.title}</strong><span>{checkFeedback.message}</span></div>
          <button type="button" aria-label="关闭渠道检测提示" onClick={() => setCheckFeedback(null)}><X size={18} /></button>
        </div>
      )}
      <header className="page-heading action-heading">
        <div><span className="eyebrow">上游供应商</span><h1>OpenAI 渠道</h1><p>添加多个官方或第三方兼容供应商，按模型范围和权重分流，并在异常时自动切换。</p></div>
        <button className="button primary" onClick={() => { setError(''); setEditing('new') }}><Plus size={17} /> 添加供应商</button>
      </header>

      <section className="channel-summary" aria-label="渠道概览">
        <div><span>供应商</span><strong>{items.length}</strong></div>
        <div><span>已启用</span><strong>{enabledCount}</strong></div>
        <div className={enabledCount > 0 && healthyCount === 0 ? 'needs-attention' : ''}><span>健康渠道</span><strong>{healthyCount}</strong></div>
        <div><span>路由规则</span><strong className="summary-route">加权轮询 · 失败切换</strong></div>
      </section>

      <div className="notice notice-neutral"><ShieldCheck size={18} /> 系统先匹配模型范围，再按权重分配正常流量；选中渠道连接失败、限流或出现上游临时错误时，按优先级自动切换。权重为 0 表示仅作备用，API Key 会加密保存。</div>
      {error && !editing && <ErrorNotice message={error} />}

      <section className="panel">
        <div className="panel-heading"><div><h2>供应商列表</h2><p>请求记录会保存实际使用的渠道，便于后续排查和统计。</p></div></div>
        {channels.isPending ? <Loading label="正在加载渠道" /> : channels.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(channels.error, '无法加载渠道列表')} /></div>
        ) : !items.length ? (
          <EmptyState title="还没有上游供应商" description="添加第一个渠道后，中转服务才能向上游发送请求。" />
        ) : (
          <div className="table-scroll">
            <table>
              <thead><tr><th>优先级</th><th>权重</th><th>供应商</th><th>模型范围</th><th>连接状态</th><th>API Key</th><th>更新时间</th><th /></tr></thead>
              <tbody>{items.map((channel) => (
                <tr key={channel.id}>
                  <td><span className="priority-badge">{channel.priority}</span></td>
                  <td><strong>{channel.weight ?? 100}</strong></td>
                  <td><strong>{channel.name}</strong><code className="table-subtitle channel-url" title={channel.base_url}>{channel.base_url}</code></td>
                  <td>{channel.model_allowlist.length ? <div className="model-tags">{channel.model_allowlist.map((model) => <span key={model}>{model}</span>)}</div> : <span className="status status-neutral">全部模型</span>}</td>
                  <td><div className="channel-health"><span className={`status ${channel.enabled ? 'status-active' : 'status-revoked'}`}>{channel.enabled ? '已启用' : '已停用'}</span><span className={channel.healthy ? 'text-success' : 'text-danger'}>{channel.healthy ? <><CheckCircle2 size={14} /> 正常</> : <><TriangleAlert size={14} /> 异常</>}</span></div></td>
                  <td><code>{channel.key_hint}</code></td>
                  <td>{formatDateTime(channel.updated_at)}<small className="table-subtitle">检测：{formatDateTime(channel.last_checked_at)}</small></td>
                  <td><div className="table-actions"><button className="icon-button" title={check.isPending && check.variables === channel.id ? '正在检测' : '重新检测'} aria-label={`检测供应商 ${channel.name}`} disabled={check.isPending} onClick={() => check.mutate(channel.id)}><RefreshCcw className={check.isPending && check.variables === channel.id ? 'spin' : undefined} size={16} /></button><button className="icon-button" title="编辑供应商" onClick={() => { setError(''); setEditing(channel) }}><Pencil size={16} /></button><button className="icon-button danger" title="删除供应商" disabled={remove.isPending} onClick={() => { if (window.confirm(`确认删除供应商“${channel.name}”？历史请求仍会保留。`)) remove.mutate(channel.id) }}><Trash2 size={16} /></button></div></td>
                </tr>
              ))}</tbody>
            </table>
          </div>
        )}
      </section>

      {editing && <Modal title={editing === 'new' ? '添加上游供应商' : `编辑 ${editing.name}`} description="保存后会立即请求 /models 检查连通性。" onClose={() => setEditing(null)}>
        <form className="stack-form" onSubmit={submit}>
          {error && <ErrorNotice message={error} />}
          <label>供应商名称<input name="name" required minLength={2} maxLength={80} defaultValue={editing === 'new' ? '' : editing.name} placeholder="例如：OpenAI 官方" /></label>
          <label>API Base URL<input name="base_url" type="url" required maxLength={2048} defaultValue={editing === 'new' ? officialBaseURL : editing.base_url} placeholder={officialBaseURL} /><small>公网地址必须使用 HTTPS；跨机器内网或专用网段（包括 11.x、12.x）需在后端配置 ALLOW_PRIVATE_UPSTREAM_CIDRS（例如 10.7.4.3/32,11.7.4.3/32）；同机回环请使用 ALLOW_LOOPBACK_UPSTREAM。</small></label>
          <label>渠道 API Key<input name="api_key" type="password" required={editing === 'new'} minLength={editing === 'new' ? 8 : undefined} maxLength={512} autoComplete="new-password" placeholder={editing === 'new' ? '输入上游渠道 API Key' : `当前：${editing.key_hint}（留空保持不变）`} /></label>
          <div className="form-grid"><label>流量权重<input name="weight" type="number" min={0} max={1000} defaultValue={editing === 'new' ? 100 : (editing.weight ?? 100)} required /><small>100:100 约各占 50%；0 表示只在故障时备用。</small></label><label>故障转移优先级<input name="priority" type="number" min={1} max={10000} defaultValue={editing === 'new' ? 100 : editing.priority} required /><small>主渠道失败后，数字越小越先尝试。</small></label></div>
          <label className="switch-row compact-switch"><span><strong>启用渠道</strong><small>停用后不会参与分流或故障转移</small></span><input name="enabled" type="checkbox" defaultChecked={editing === 'new' ? true : editing.enabled} /></label>
          <label>限定模型（可选）<textarea name="models" rows={3} defaultValue={editing === 'new' ? '' : editing.model_allowlist.join('\n')} placeholder={'gpt-image-2\ngpt-5.2'} /><small>每行或逗号分隔；留空代表支持全部模型。</small></label>
          <div className="modal-actions"><button type="button" className="button secondary" onClick={() => setEditing(null)}>取消</button><button className="button primary" disabled={save.isPending}><KeyRound size={16} /> {save.isPending ? '保存并检测中…' : '保存并检测'}</button></div>
        </form>
      </Modal>}
    </div>
  )
}
