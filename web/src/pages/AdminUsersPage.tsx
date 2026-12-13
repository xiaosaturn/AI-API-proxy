import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, KeyRound, MailPlus, PencilLine, UserRoundCheck, UserRoundX, WalletCards } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import { EmptyState, ErrorNotice, Loading } from '../components/Feedback'
import { HistoryPagination } from '../components/HistoryPagination'
import { Modal } from '../components/Modal'
import { BatchRequestReviewModal } from '../components/BatchRequestReviewModal'
import { useCursorPagination } from '../lib/cursorPagination'
import { formatDateTime, formatUSD } from '../lib/format'
import type { CursorPagination, Invitation, User, WalletAdjustment } from '../types'

function invitationStatus(invitation: Invitation) {
  if (invitation.used_count >= invitation.max_uses) {
    return { className: 'status-exhausted', label: '已用完' }
  }
  if (invitation.expires_at && new Date(invitation.expires_at).getTime() <= Date.now()) {
    return { className: 'status-expired', label: '已过期' }
  }
  return { className: 'status-active', label: '可使用' }
}

function errorMessage(reason: unknown, fallback: string) {
  return reason instanceof APIError ? reason.message : fallback
}

function walletAdjustmentsURL(userID: string, cursor: string, limit: number) {
  const query = new URLSearchParams({ limit: String(limit) })
  if (userID) query.set('user_id', userID)
  if (cursor) query.set('cursor', cursor)
  return `/api/admin/wallet-adjustments?${query.toString()}`
}

export function AdminUsersPage() {
  const client = useQueryClient()
  const [creditUser, setCreditUser] = useState<User | null>(null)
  const [reviewUser, setReviewUser] = useState<User | null>(null)
  const [noteUser, setNoteUser] = useState<User | null>(null)
  const [passwordUser, setPasswordUser] = useState<User | null>(null)
  const [statusUser, setStatusUser] = useState<User | null>(null)
  const [inviteOpen, setInviteOpen] = useState(false)
  const [copiedInvitationId, setCopiedInvitationId] = useState('')
  const [error, setError] = useState('')
  const [success, setSuccess] = useState('')
  const [adjustmentUserID, setAdjustmentUserID] = useState('')
  const adjustmentPagination = useCursorPagination(20)

  const users = useQuery({
    queryKey: ['admin-users'],
    queryFn: () => apiFetch<{ items: User[] }>('/api/admin/users'),
  })
  const invitations = useQuery({
    queryKey: ['admin-invitations'],
    queryFn: () => apiFetch<{ items: Invitation[] }>('/api/admin/invitations'),
  })
  const adjustments = useQuery({
    queryKey: ['admin-wallet-adjustments', adjustmentUserID, adjustmentPagination.cursor, adjustmentPagination.pageSize],
    queryFn: () => apiFetch<{ items: WalletAdjustment[]; pagination: CursorPagination }>(walletAdjustmentsURL(adjustmentUserID, adjustmentPagination.cursor, adjustmentPagination.pageSize)),
  })
  const adjust = useMutation({
    mutationFn: ({ id, amount, note }: { id: string; name: string; amount: number; note: string }) =>
      apiFetch(`/api/admin/users/${id}/credits`, {
        method: 'POST',
        body: JSON.stringify({ amount_microusd: Math.round(amount * 1_000_000), note }),
      }),
    onSuccess: (_, input) => {
      setCreditUser(null)
      setSuccess(`已调整 ${input.name} 的额度，调整原因：${input.note}`)
      void client.invalidateQueries({ queryKey: ['admin-users'] })
      void client.invalidateQueries({ queryKey: ['admin-wallet-adjustments'] })
      void client.invalidateQueries({ queryKey: ['audit'] })
      void client.invalidateQueries({ queryKey: ['dashboard'] })
    },
    onError: (reason) => setError(errorMessage(reason, '调整失败')),
  })
  const updateNote = useMutation({
    mutationFn: ({ id, note }: { id: string; name: string; note: string }) =>
      apiFetch<{ note: string }>(`/api/admin/users/${id}/note`, {
        method: 'PUT',
        body: JSON.stringify({ note }),
      }),
    onSuccess: (_, input) => {
      setNoteUser(null)
      setSuccess(`已更新 ${input.name} 的备注。`)
      void client.invalidateQueries({ queryKey: ['admin-users'] })
      void client.invalidateQueries({ queryKey: ['audit'] })
    },
    onError: (reason) => setError(errorMessage(reason, '更新备注失败')),
  })
  const updateStatus = useMutation({
    mutationFn: ({ id, status }: { id: string; name: string; status: User['status'] }) =>
      apiFetch<{ status: User['status'] }>(`/api/admin/users/${id}/status`, {
        method: 'PUT',
        body: JSON.stringify({ status }),
      }),
    onSuccess: (_, input) => {
      setStatusUser(null)
      setSuccess(input.status === 'disabled'
        ? `已禁用 ${input.name}，该用户仍可登录查看控制台，但 API Key 已暂停。`
        : `已启用 ${input.name}，该用户的 API Key 已恢复调用。`)
      void client.invalidateQueries({ queryKey: ['admin-users'] })
      void client.invalidateQueries({ queryKey: ['audit'] })
    },
    onError: (reason) => setError(errorMessage(reason, '更新用户状态失败')),
  })
  const resetPassword = useMutation({
    mutationFn: ({ id, password }: { id: string; name: string; password: string }) =>
      apiFetch<{ sessions_revoked: number }>(`/api/admin/users/${id}/password`, {
        method: 'PUT',
        body: JSON.stringify({ password }),
      }),
    onSuccess: (result, input) => {
      setPasswordUser(null)
      setSuccess(`已重置 ${input.name} 的密码，并退出 ${result.sessions_revoked} 个登录会话。`)
    },
    onError: (reason) => setError(errorMessage(reason, '重置密码失败')),
  })
  const invite = useMutation({
    mutationFn: (input: { note: string; max_uses: number; expires_in_days: number }) =>
      apiFetch('/api/admin/invitations', { method: 'POST', body: JSON.stringify(input) }),
    onSuccess: () => {
      setInviteOpen(false)
      void client.invalidateQueries({ queryKey: ['admin-invitations'] })
    },
    onError: (reason) => setError(errorMessage(reason, '创建失败')),
  })

  function submitAdjust(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!creditUser) return
    const form = new FormData(event.currentTarget)
    setError('')
    adjust.mutate({
      id: creditUser.id,
      name: creditUser.name,
      amount: Number(form.get('amount')),
      note: String(form.get('note')),
    })
  }

  function submitUserNote(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!noteUser) return
    const form = new FormData(event.currentTarget)
    setError('')
    setSuccess('')
    updateNote.mutate({ id: noteUser.id, name: noteUser.name, note: String(form.get('note')).trim() })
  }

  function submitInvite(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setError('')
    invite.mutate({
      note: String(form.get('note')),
      max_uses: Number(form.get('max_uses')),
      expires_in_days: Number(form.get('expires_in_days')),
    })
  }

  function submitPasswordReset(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!passwordUser) return
    const form = new FormData(event.currentTarget)
    const password = String(form.get('password'))
    const passwordConfirmation = String(form.get('password_confirmation'))
    setError('')
    setSuccess('')
    if (password !== passwordConfirmation) {
      setError('两次输入的新密码不一致')
      return
    }
    resetPassword.mutate({ id: passwordUser.id, name: passwordUser.name, password })
  }

  async function copyInvitation(invitation: Invitation) {
    await navigator.clipboard.writeText(invitation.code)
    setCopiedInvitationId(invitation.id)
  }

  function confirmUserStatus() {
    if (!statusUser) return
    const nextStatus = statusUser.status === 'active' ? 'disabled' : 'active'
    setError('')
    setSuccess('')
    updateStatus.mutate({ id: statusUser.id, name: statusUser.name, status: nextStatus })
  }

  return (
    <div className="page">
      <header className="page-heading action-heading">
        <div>
          <span className="eyebrow">访问与额度</span>
          <h1>用户与邀请</h1>
          <p>邀请用户加入，并通过人工账本调整可用额度。</p>
        </div>
        <button className="button primary" onClick={() => { setError(''); setInviteOpen(true) }}>
          <MailPlus size={17} /> 创建邀请码
        </button>
      </header>

      {success && <div className="notice notice-neutral" role="status">{success}</div>}

      <section className="panel">
        <div className="panel-heading">
          <div>
            <h2>邀请码</h2>
            <p>完整邀请码会加密保存，并持续显示在管理员后台。</p>
          </div>
        </div>
        {invitations.isPending ? <Loading label="正在加载邀请码" /> : invitations.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(invitations.error, '无法加载邀请码')} /></div>
        ) : invitations.data.items.length === 0 ? (
          <EmptyState title="还没有邀请码" description="创建后，邀请码会一直显示在这里。" />
        ) : (
          <div className="table-scroll">
            <table>
              <thead><tr><th>邀请码</th><th>用途备注</th><th>使用次数</th><th>状态</th><th>有效期</th><th>创建人</th></tr></thead>
              <tbody>{invitations.data.items.map((invitation) => {
                const status = invitationStatus(invitation)
                const copied = copiedInvitationId === invitation.id
                return (
                  <tr key={invitation.id}>
                    <td><div className="invitation-code"><code>{invitation.code}</code><button className="button compact secondary" aria-label={`复制邀请码 ${invitation.code}`} onClick={() => void copyInvitation(invitation)}>{copied ? <Check size={14} /> : <Copy size={14} />}{copied ? '已复制' : '复制'}</button></div></td>
                    <td>{invitation.note || '—'}<small className="table-subtitle">创建于 {formatDateTime(invitation.created_at)}</small></td>
                    <td><strong>{invitation.used_count} / {invitation.max_uses}</strong></td>
                    <td><span className={`status ${status.className}`}>{status.label}</span></td>
                    <td>{formatDateTime(invitation.expires_at)}</td>
                    <td>{invitation.created_by}</td>
                  </tr>
                )
              })}</tbody>
            </table>
          </div>
        )}
      </section>

      <section className="panel">
        <div className="panel-heading"><div><h2>用户</h2><p>查看用户状态、核对待处理请求、调整可用额度或重置登录密码。</p></div></div>
        {users.isPending ? <Loading /> : users.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(users.error, '无法加载用户列表')} /></div>
        ) : (
          <div className="table-scroll">
            <table className="admin-users-table">
              <thead><tr><th>用户</th><th>备注</th><th>角色</th><th>余额</th><th>请求核对</th><th>状态</th><th>注册时间</th><th /></tr></thead>
              <tbody>{users.data.items.map((user) => (
                <tr key={user.id}>
                  <td><strong>{user.name}</strong><small className="table-subtitle">{user.email}</small></td>
                  <td className="user-note-cell">{user.note || '—'}</td>
                  <td>{user.role === 'admin' ? '超级管理员' : user.organization_id ? '公司账号' : '个人用户'}</td>
                  <td>{user.organization_id?<Link to={`/console/admin/organizations/${user.organization_id}/summary`}>公司钱包</Link>:<strong>{formatUSD(user.balance_microusd)}</strong>}</td>
                  <td><button className="button compact secondary" onClick={() => { setError(''); setSuccess(''); setReviewUser(user) }}><Check size={15} /> 核对请求</button></td>
                  <td><span className={`status status-${user.status}`}>{user.status === 'active' ? '正常' : '已停用'}</span></td>
                  <td>{formatDateTime(user.created_at)}</td>
                  <td><div className="table-actions"><button className="button compact secondary" onClick={() => { setError(''); setSuccess(''); setNoteUser(user) }}><PencilLine size={15} /> 编辑备注</button>{!user.organization_id?<button className="button compact secondary" onClick={() => { setError(''); setSuccess(''); setCreditUser(user) }}><WalletCards size={15} /> 调整额度</button>:null}<button className="button compact secondary" onClick={() => { setError(''); setSuccess(''); setPasswordUser(user) }}><KeyRound size={15} /> 重置密码</button>{user.role === 'user' ? <button className={`button compact ${user.status === 'active' ? 'danger' : 'secondary'}`} disabled={updateStatus.isPending} onClick={() => { setError(''); setSuccess(''); setStatusUser(user) }}>{user.status === 'active' ? <><UserRoundX size={15} /> 禁用</> : <><UserRoundCheck size={15} /> 启用</>}</button> : null}</div></td>
                </tr>
              ))}</tbody>
            </table>
          </div>
        )}
      </section>

      <section className="panel">
        <div className="panel-heading wallet-adjustment-heading">
          <div><h2>额度调整记录</h2><p>完整显示每次人工增加或扣减额度的原因、操作人和调整后余额。</p></div>
          <label>筛选用户<select value={adjustmentUserID} onChange={(event) => { setAdjustmentUserID(event.target.value); adjustmentPagination.reset() }}><option value="">全部用户</option>{users.data?.items.map((user) => <option key={user.id} value={user.id}>{user.name} · {user.email}</option>)}</select></label>
        </div>
        {adjustments.isPending ? <Loading label="正在加载额度调整记录" /> : adjustments.isError ? (
          <div className="panel-notice"><ErrorNotice message={errorMessage(adjustments.error, '无法加载额度调整记录')} /></div>
        ) : adjustments.data.items.length === 0 ? (
          <EmptyState title="还没有额度调整记录" description="管理员调整用户额度后，金额和调整原因会显示在这里。" />
        ) : (
          <div className="table-scroll"><table className="wallet-adjustment-table"><thead><tr><th>时间</th><th>用户</th><th>调整金额</th><th>调整后余额</th><th>调整原因</th><th>操作人</th></tr></thead><tbody>{adjustments.data.items.map((item) => <tr key={item.id}><td>{formatDateTime(item.created_at)}</td><td><strong>{item.user_name}</strong><small className="table-subtitle">{item.user_email}</small></td><td><strong className={item.kind === 'credit' ? 'wallet-credit' : 'wallet-debit'}>{item.amount_microusd > 0 ? '+' : ''}{formatUSD(item.amount_microusd, 6)}</strong></td><td>{formatUSD(item.balance_after_microusd, 6)}</td><td className="wallet-adjustment-note">{item.note || '—'}</td><td><strong>{item.created_by_name}</strong><small className="table-subtitle">{item.created_by_email}</small></td></tr>)}</tbody></table></div>
        )}
        {adjustments.data && <HistoryPagination page={adjustmentPagination.page} pageSize={adjustmentPagination.pageSize} hasMore={adjustments.data.pagination.has_more} canGoPrevious={adjustmentPagination.canGoPrevious} totalCount={adjustments.data.pagination.total_count} totalPages={adjustments.data.pagination.total_pages} disabled={adjustments.isFetching} onPrevious={adjustmentPagination.previous} onNext={() => adjustmentPagination.next(adjustments.data.pagination.next_cursor)} onPageSizeChange={adjustmentPagination.setPageSize} />}
      </section>

      {creditUser && <Modal title={`调整 ${creditUser.name} 的额度`} description="普通调整不计入实付本金，不参与邀请返佣。正数增加、负数扣减；余额不能小于零。" onClose={() => setCreditUser(null)}><form className="stack-form" onSubmit={submitAdjust}>{error && <ErrorNotice message={error} />}{creditUser.role==='user'&&!creditUser.organization_id&&<Link to={`/console/admin/referrals?tab=recharges&email=${encodeURIComponent(creditUser.email)}`}>已收到真实付款？前往登记实付充值 →</Link>}<label>调整金额（USD）<input name="amount" type="number" step="0.000001" required placeholder="例如：10 或 -2.5" /></label><label>调整原因<textarea name="note" minLength={3} maxLength={200} required placeholder="将写入不可变账本和审计记录" /></label><div className="modal-actions"><button type="button" className="button secondary" onClick={() => setCreditUser(null)}>取消</button><button className="button primary" disabled={adjust.isPending}>{adjust.isPending ? '提交中…' : '确认调整'}</button></div></form></Modal>}
      {noteUser && <Modal title={`编辑 ${noteUser.name} 的备注`} description="用于记录用户来源、用途或服务约定，最多 200 个字符。" onClose={() => setNoteUser(null)}><form className="stack-form" onSubmit={submitUserNote}>{error && <ErrorNotice message={error} />}<label>用户备注<textarea name="note" maxLength={200} defaultValue={noteUser.note ?? ''} placeholder="例如：小红书客户，教育类图片服务" /></label><div className="modal-actions"><button type="button" className="button secondary" onClick={() => setNoteUser(null)}>取消</button><button className="button primary" disabled={updateNote.isPending}>{updateNote.isPending ? '保存中…' : '保存备注'}</button></div></form></Modal>}
      {passwordUser && <Modal title={`重置 ${passwordUser.name} 的密码`} description={passwordUser.organization_id?'提交后所有登录设备退出，公司用户必须修改临时密码后才可继续调用 API。':'提交后，该用户的所有登录设备会立即退出；API Key 不受影响。'} onClose={() => setPasswordUser(null)}><form className="stack-form" onSubmit={submitPasswordReset}>{error && <ErrorNotice message={error} />}<label>新密码<input name="password" type="password" autoComplete="new-password" minLength={12} maxLength={256} required placeholder="请输入至少 12 个字符" /></label><label>确认新密码<input name="password_confirmation" type="password" autoComplete="new-password" minLength={12} maxLength={256} required placeholder="请再次输入新密码" /></label><div className="modal-actions"><button type="button" className="button secondary" onClick={() => setPasswordUser(null)}>取消</button><button className="button primary" disabled={resetPassword.isPending}>{resetPassword.isPending ? '重置中…' : '确认重置'}</button></div></form></Modal>}
      {statusUser && <Modal title={`${statusUser.status === 'active' ? '禁用' : '启用'} ${statusUser.name}`} description={statusUser.status === 'active' ? '禁用后仍可登录和查看控制台，但所有 API Key 都会暂停调用。' : '启用后，该用户现有的 API Key 会立即恢复调用。'} onClose={() => setStatusUser(null)}><div className="stack-form">{error && <ErrorNotice message={error} />}<div className="modal-actions"><button type="button" className="button secondary" onClick={() => setStatusUser(null)}>取消</button><button type="button" className={`button ${statusUser.status === 'active' ? 'danger' : 'primary'}`} disabled={updateStatus.isPending} onClick={confirmUserStatus}>{updateStatus.isPending ? '提交中…' : statusUser.status === 'active' ? '确认禁用' : '确认启用'}</button></div></div></Modal>}
      {inviteOpen && <Modal title="创建邀请码" description="创建后可随时在邀请码列表中查看和复制。" onClose={() => setInviteOpen(false)}><form className="stack-form" onSubmit={submitInvite}>{error && <ErrorNotice message={error} />}<label>用途备注<input name="note" required minLength={3} maxLength={200} placeholder="例如：首批内测用户" /></label><div className="form-grid"><label>最多使用次数<input name="max_uses" type="number" min={1} max={1000} defaultValue={1} required /></label><label>有效天数<input name="expires_in_days" type="number" min={1} max={365} defaultValue={7} required /></label></div><div className="modal-actions"><button type="button" className="button secondary" onClick={() => setInviteOpen(false)}>取消</button><button className="button primary" disabled={invite.isPending}>{invite.isPending ? '创建中…' : '创建邀请码'}</button></div></form></Modal>}
      {reviewUser ? <BatchRequestReviewModal selection={{ user_id: reviewUser.id }} userLabel={`${reviewUser.name} · ${reviewUser.email}`} onClose={() => setReviewUser(null)} onResolved={setSuccess} /> : null}
    </div>
  )
}
