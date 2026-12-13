import { useMutation } from '@tanstack/react-query'
import { CheckCircle2, ChevronRight, ImagePlus, X } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { APIError, apiFetch } from '../api/client'
import { exampleURL, price, type Field, type Service } from '../data/marketplace'
import { contactEmail } from '../components/PublicFooter'
import './brief.css'

function Thumbnail({ file }: { file: File }) {
  const ref = useRef<HTMLImageElement>(null)
  useEffect(() => {
    const src = URL.createObjectURL(file)
    if (ref.current) ref.current.src = src
    return () => URL.revokeObjectURL(src)
  }, [file])
  return <img alt={file.name} ref={ref} />
}

function Photos({ field, files, onChange }: { field: Field; files: File[]; onChange: (files: File[]) => void }) {
  const [error, setError] = useState('')
  const max = field.limit ?? 1
  function add(next: File[]) {
    if (files.length + next.length > max) return setError('最多上传 ' + max + ' 张，请重新选择。')
    if (next.some(file => file.size > 2097152 || !['image/jpeg', 'image/png', 'image/webp'].includes(file.type))) {
      return setError('请使用每张不超过 2 MiB 的 JPG、PNG 或 WebP 图片。')
    }
    onChange([...files, ...next])
    setError('')
  }
  return <div className="brief-images">
    <strong>{field.label}{field.required && <em> *</em>}</strong>
    <small>{field.hint} 可上传 {max} 张，每张不超过 2 MiB，支持 JPG、PNG、WebP。</small>
    <div>
      {files.map((file, i) => <div key={i + file.name + file.lastModified}>
        <Thumbnail file={file} />
        <button type="button" aria-label={'移除第 ' + (i + 1) + ' 张'} onClick={() => { onChange(files.filter((_, index) => index !== i)); setError('') }}><X size={15} /></button>
      </div>)}
      {files.length < max && <label><ImagePlus />添加图片
        <input aria-label={field.label} type="file" accept="image/jpeg,image/png,image/webp" multiple={max > 1}
          onChange={e => { add(Array.from(e.target.files ?? [])); e.target.value = '' }} />
      </label>}
    </div>
    {error && <span role="alert">{error}</span>}
  </div>
}

export function BriefFields({ fields, files, onFiles }: { fields: Field[]; files: File[]; onFiles: (files: File[]) => void }) {
  return <div className="brief-fields">{fields.map((field, i) => {
    const props = { name: 'field_' + field.key, required: field.required, placeholder: field.hint }
    if (field.type === 'images') return <Photos key={i} field={field} files={files} onChange={onFiles} />
    return <label key={i} className={field.type === 'textarea' ? 'wide' : ''}>
      <span>{field.label}{field.required && <em> *</em>}</span>
      {field.type === 'textarea' ? <textarea {...props} rows={4} maxLength={2000} />
        : field.type === 'select' ? <select {...props} defaultValue=""><option value="">{field.hint || '请选择'}</option>
          {field.options?.map((option, index) => <option key={index} value={option}>{option}</option>)}</select>
        : <input {...props} type={field.type} step={field.type === 'number' ? '0.0001' : undefined} maxLength={200} />}
      {field.type === 'date' && field.hint && <small>{field.hint}</small>}
    </label>
  })}</div>
}

export function BriefPage({ service }: { service: Service }) {
  // Pin the schema while editing. A stale version will be rejected at submission.
  const [item] = useState(service)
  const [submissionId] = useState(() => crypto.randomUUID())
  const [files, setFiles] = useState<File[]>([])
  const submit = useMutation({
    mutationFn: async (form: FormData) => {
      const answers: Record<string, string> = {}
      for (const field of item.fields) {
        if (field.type === 'images') {
          if (field.required && !files.length) throw new Error('请上传' + field.label)
        } else answers[field.key] = String(form.get('field_' + field.key) ?? '').trim()
      }
      const body = new FormData()
      body.append('payload', JSON.stringify({ productId: item.id, version: item.version, submissionId, contact: form.get('contact'), answers }))
      files.forEach(file => body.append('images', file))
      return apiFetch<{ id: string }>('/api/public/briefs', { method: 'POST', body })
    },
    onSuccess: () => { setFiles([]); window.scrollTo(0, 0) },
  })
  function send(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!submit.isPending) submit.mutate(new FormData(e.currentTarget))
  }
  if (submit.data) return <section className="brief-receipt">
    <CheckCircle2 size={46} />
    <h1>制作需求已收到</h1><p>我们会通过你留下的联系方式确认「{item.name}」的报价和交付时间。本次未扣费。</p>
    <strong>需求编号</strong><code>{submit.data.id}</code>
    <a href={'mailto:' + contactEmail + '?subject=' + encodeURIComponent('跟进制作需求 ' + submit.data.id)}>邮件跟进</a>
    <Link className="market-action" to="/shop">继续浏览服务</Link>
  </section>
  return <>
    <nav className="market-crumbs"><Link to="/shop">全部服务</Link><ChevronRight size={14} /><Link to={'/product/' + item.id}>{item.name}</Link><ChevronRight size={14} />填写需求</nav>
    <div className="brief-layout">
      <aside>
        <img src={exampleURL(item.examples[0])} alt="" />
        <h2>{item.name}</h2><p>{item.delivery}</p>
        <div>参考价 <b>{price(item)}</b> / 份</div>
        <strong>准备材料</strong>
        <ul>{item.materials.map(text => <li key={text}>{text}</li>)}</ul>
      </aside>
      <form onSubmit={send}>
        <h1>填写制作需求</h1><p>带 * 的项目必填。提交后由商家联系你确认报价和交期。</p>
        <fieldset disabled={submit.isPending}>
          <BriefFields fields={item.fields} files={files} onFiles={setFiles} />
          <label>联系方式 *<input name="contact" placeholder="微信号、手机号或邮箱，仅供商家联系" required minLength={4} maxLength={120} /></label>
          <small>请仅提交有权使用的资料。需求和图片仅供平台管理员查看，保存 30 天后定期清理。<Link to="/privacy" target="_blank">隐私政策</Link></small>
          {submit.error && <div role="alert">{submit.error.message} {submit.error instanceof APIError && submit.error.status === 409 && <button type="button" onClick={() => location.reload()}>重新加载商品</button>}</div>}
          <div><button className="market-action" disabled={submit.isPending}>{submit.isPending ? '正在提交…' : '提交制作需求'}</button><small>无需登录，提交不扣费</small></div>
        </fieldset>
      </form>
    </div>
  </>
}
