import { useMutation } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, Eye, Plus, Trash2, X } from 'lucide-react'
import { useRef, useState, type FormEvent } from 'react'
import { apiFetch } from '../api/client'
import { ErrorNotice } from '../components/Feedback'
import { exampleURL, industries, type Field, type Product } from '../data/marketplace'
import examples from '../data/imageExamples.json'
import type { Plan } from '../data/orders'
import { BriefFields } from './BriefPage'

const types = { text: '单行文本', textarea: '多行文本', select: '下拉单选', date: '日期', number: '数字', images: '上传图片' }

function Gallery({ selected, change, setUploading }: { selected: string[]; change: (next: string[]) => void; setUploading: (busy: boolean) => void }) {
  const [query, setQuery] = useState('')
  const upload = useMutation({
    mutationFn: (file: File) => apiFetch<{ id: string }>('/api/admin/examples', { method: 'POST', headers: { 'Content-Type': file.type || 'application/octet-stream' }, body: file }),
    onMutate: () => setUploading(true),
    onSettled: () => setUploading(false),
    onSuccess: result => change([...selected, result.id]),
  })
  const choices = examples.filter(item => (item.id + item.title + item.category).includes(query.trim()))
  return <div className="mp-gallery">
    <strong>商品示例图</strong><small>第一张为封面，最多 6 张。点击已选图片可设为封面。</small>
    <div className="mp-row">
      {selected.map((id, index) => <div key={id}>
        <button onClick={() => change([id, ...selected.filter(x => x !== id)])} aria-label="设为封面"><img alt={id} src={exampleURL(id, true)} /></button>
        <button className="mp-remove" aria-label={'移除第 ' + (index + 1) + ' 张图'} onClick={() => change(selected.filter(x => x !== id))}><X size={14} /></button>
      </div>)}
    </div>
    <label>{upload.isPending ? '上传中…' : '上传商品图 · 上架后公开，每张不超过 2 MiB'}
      <input type="file" accept="image/png,image/jpeg,image/webp" disabled={selected.length >= 6 || upload.isPending}
        onChange={e => { const file = e.target.files?.[0]; if (file) upload.mutate(file); e.target.value = '' }} />
    </label>
    {upload.error && <ErrorNotice message={upload.error.message} />}
    <details><summary>从图库选择 · {selected.length} / 6</summary>
      <input type="search" placeholder="搜索图库，如美食、海报、办公" value={query} onChange={e => setQuery(e.target.value)} />
      <div className="mp-library">{choices.map(item => <button key={item.id} title={item.title} disabled={selected.includes(item.id) || selected.length >= 6} onClick={() => change([...selected, item.id])}>
        <img alt={item.title} loading="lazy" src={exampleURL(item.id)} />
      </button>)}{!choices.length && '没有匹配的图片'}</div>
    </details>
  </div>
}

function ProductionEditor({ plan, change }: { plan: Plan; change: (next: Plan) => void }) {
  const set = (patch: Partial<Plan>) => change({ ...plan, ...patch })
  const edit = (i: number, patch: Partial<Plan['images'][number]>) =>
    set({ images: plan.images.map((shot, index) => index === i ? { ...shot, ...patch } : shot) })
  return <section className="panel mp-block">
    <h2>AI 制作与交付</h2>
    <small>请填写已启用渠道支持的模型。文案合并为一份文件，每张图片独立制作。请核对上方交付说明和右侧模板。</small>
    <label>文案模型 · 留空则不交付文案<input value={plan.textModel} placeholder="如 gpt-5.6-sol" onChange={e => set({ textModel: e.target.value.trim() })} /></label>
    {!!plan.images.length && <div className="mp-pair">
      <label>图片模型<input value={plan.imageModel} onChange={e => set({ imageModel: e.target.value })} /></label>
      <label>图片质量<select value={plan.quality} onChange={e => set({ quality: e.target.value })}>
        <option value="low">低</option><option value="medium">中</option><option value="high">高</option>
      </select></label>
    </div>}
    {plan.images.map((shot, i) => <div className="mp-shot" key={i}>
      <label>第 {i + 1} 张制作说明<input maxLength={120} value={shot.label} onChange={e => edit(i, { label: e.target.value })} /></label>
      <label>尺寸<select value={shot.size} onChange={e => edit(i, { size: e.target.value })}>
        <option value="1024x1024">方图 1024×1024</option><option value="1536x1024">横图 1536×1024</option><option value="1024x1536">竖图 1024×1536</option>
      </select></label>
      <button className="button secondary" title="移除此图" onClick={() => set({ images: plan.images.filter((_, n) => i !== n) })}><Trash2 size={16} /></button>
    </div>)}
    <button className="button secondary" disabled={plan.images.length >= 5} onClick={() => set({ images: [...plan.images, { label: '', size: '1024x1024' }] })}><Plus size={16} />添加交付图片 · {plan.images.length} / 5</button>
    <small>每单预计调用 {Number(!!plan.textModel) + plan.images.length} 次，由平台承担费用。有参考图时调用图片编辑，无参考图时调用图片生成。</small>
  </section>
}

function FieldBuilder({ fields, change }: { fields: Field[]; change: (fields: Field[]) => void }) {
  function move(i: number, offset: number) {
    const next = fields.slice()
    next.splice(i + offset, 0, ...next.splice(i, 1))
    change(next)
  }
  function add() {
    let n = fields.length + 1
    while (fields.some(f => f.key === 'field_' + n)) n++
    change([...fields, { key: 'field_' + n, type: 'text', label: '', required: true }])
  }
  return <section className="panel mp-block">
    <h2>需求表单</h2>
    <small>按下方顺序展示。请使用小写字母开头的英文变量名，可含数字和下划线。改名后请同步修改模板。</small>
    {fields.map((field, i) => {
      const set = (values: Partial<Field>) => change(fields.map((f, j) => j === i ? { ...f, ...values } : f))
      return <div key={i} className="mp-field">
        <div className="mp-row"><b>字段 {i + 1}</b>
          <label className="mp-check"><input type="checkbox" checked={field.required} onChange={e => set({ required: e.target.checked })} />必填</label>
          <button className="button compact secondary" title="上移" disabled={!i} onClick={() => move(i, -1)}><ArrowUp size={15} /></button>
          <button className="button compact secondary" title="下移" disabled={i === fields.length - 1} onClick={() => move(i, 1)}><ArrowDown size={15} /></button>
          <button className="button compact danger" title="移除字段" onClick={() => change(fields.filter((_, j) => i !== j))}><Trash2 size={15} /></button>
        </div>
        <div className="mp-pair">
          <label>字段名称<input value={field.label} maxLength={60} onChange={e => set({ label: e.target.value })} /></label>
          <label>变量名<input value={field.key} maxLength={32} onChange={e => set({ key: e.target.value })} /></label>
          <label>类型<select value={field.type} onChange={e => {
            const type = e.target.value as Field['type']
            set({ type, options: type === 'select' ? ['选项一', '选项二'] : undefined, limit: type === 'images' ? 3 : undefined })
          }}>{Object.entries(types).map(([key, value]) => <option key={key} value={key} disabled={key === 'images' && fields.some(f => f !== field && f.type === 'images')}>{value}</option>)}</select></label>
          <label>填写提示<input value={field.hint ?? ''} maxLength={200} onChange={e => set({ hint: e.target.value })} /></label>
          {field.type === 'select' && <label>选项，每行一个<textarea rows={4} value={field.options?.join('\n')} onChange={e => set({ options: e.target.value.split('\n') })} /></label>}
          {field.type === 'images' && <label>最多上传<select value={field.limit} onChange={e => set({ limit: Number(e.target.value) })}>{[1,2,3,4,5].map(n => <option key={n} value={n}>{n} 张</option>)}</select></label>}
        </div>
      </div>
    })}
    <button className="button secondary" disabled={fields.length >= 20} onClick={add}><Plus size={16} />添加字段</button>
  </section>
}

function TestPrompt({ product }: { product: Product }) {
  const [files, setFiles] = useState<File[]>([])
  const preview = useMutation({
    mutationFn: (answers: Record<string, string>) => apiFetch<{ prompt: string }>('/api/admin/products/preview', {
      method: 'POST', body: JSON.stringify({ product, answers, photos: files.length }),
    }),
  })
  function run(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    preview.mutate(Object.fromEntries(product.fields.filter(f => f.type !== 'images').map(f => [f.key, String(form.get('field_' + f.key) ?? '')])))
  }
  return <form className="mp-test" onSubmit={run} onChange={() => preview.reset()}>
    <small>用样例测试当前配置。图片只统计张数，不上传、不保存需求、不调用模型。</small>
    <BriefFields fields={product.fields} files={files} onFiles={next => { setFiles(next); preview.reset() }} />
    <button className="button primary" disabled={preview.isPending}>预览合成提示词</button>
    {preview.error && <ErrorNotice message={preview.error.message} />}
    {preview.data && <pre>{preview.data.prompt}</pre>}
  </form>
}

export function ProductEditor({ initial, products, onSave, close, saving, error }: {
  initial: Product; products: Product[]; onSave: (p: Product) => void; close: () => void; saving: boolean; error?: string
}) {
  const [p, setProduct] = useState(initial)
  const [amount, setAmount] = useState((initial.priceFen / 100).toFixed(2))
  const [uploading, setUploading] = useState(false)
  const [testing, setTesting] = useState(false)
  const template = useRef<HTMLTextAreaElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  function set(values: Partial<Product>) { setProduct(prev => ({ ...prev, ...values })) }
  function insert(key: string) {
    const el = template.current
    if (!el) return
    const token = '{{' + key + '}}'
    const index = el.selectionStart
    set({ template: p.template.slice(0, index) + token + p.template.slice(el.selectionEnd) })
    requestAnimationFrame(() => { el.focus(); el.setSelectionRange(index + token.length, index + token.length) })
  }
  const validAmount = /^\d{1,6}(\.\d{1,2})?$/.test(amount) && Number(amount) > 0
  const product = { ...p, id: p.id.trim(), name: p.name.trim(), priceFen: validAmount ? Math.round(Number(amount) * 100) : 0,
    materials: p.materials.map(m => m.trim()).filter(Boolean),
    fields: p.fields.map(f => ({ ...f, options: f.options?.map(v => v.trim()).filter(Boolean) })) }
  const unused = p.fields.filter(f => !p.template.includes('{{' + f.key + '}}'))
  return <>
    <header className="page-heading"><span className="eyebrow">AI 超市</span><h1>{p.version ? '编辑商品' : '新增商品'}</h1></header>
    <fieldset disabled={saving || uploading} className="mp-edit">
      <div>
        <section className="panel mp-block">
          <h2>商品信息</h2>
          <div className="mp-pair">
            <label>商品名称<input value={p.name} maxLength={60} onChange={e => set({ name: e.target.value })} /></label>
            <label>商品标识 · 保存后固定<input placeholder="如 spring-poster" disabled={!!p.version} maxLength={60} value={p.id} onChange={e => set({ id: e.target.value })} /></label>
            <label>行业<select value={p.industry} onChange={e => set({ industry: e.target.value as Product['industry'] })}>{Object.entries(industries).map(([key, label]) => <option key={key} value={key}>{label}</option>)}</select></label>
            <label>参考价（元 / 份）<input inputMode="decimal" value={amount} onChange={e => setAmount(e.target.value)} />{!validAmount && <small>请输入正数，最多两位小数。</small>}</label>
            <label>排序 · 数字小优先<input type="number" min={0} max={9999} value={p.priority} onChange={e => set({ priority: Number(e.target.value) })} /></label>
            <label>自助入口<select value={p.studio ?? ''} onChange={e => set({ studio: (e.target.value || undefined) as Product['studio'] })}><option value="">不显示</option><option value="/commerce-studio">电商商品图</option><option value="/content-studio">图文创作</option></select></label>
          </div>
          <label>商品描述<textarea value={p.description} rows={3} maxLength={1000} onChange={e => set({ description: e.target.value })} /></label>
          <label>交付内容<input value={p.delivery} maxLength={200} onChange={e => set({ delivery: e.target.value })} /></label>
          <label>准备材料 · 每行一项<textarea value={p.materials.join('\n')} rows={3} onChange={e => set({ materials: e.target.value.split('\n') })} /></label>
          <label>搜索关键词 · 空格分隔<input value={p.keywords} maxLength={300} onChange={e => set({ keywords: e.target.value })} /></label>
          <Gallery setUploading={setUploading} selected={p.examples} change={examples => set({ examples })} />
        </section>
        <ProductionEditor plan={p.production} change={production => set({ production })} />
        <FieldBuilder fields={p.fields} change={fields => set({ fields })} />
      </div>
      <section className="panel mp-block mp-template">
        <h2>提示词模板</h2>
        <select aria-label="复用表单和模板" value="" onChange={e => {
          const source = products.find(item => item.id === e.target.value)
          if (source && confirm('要替换当前商品的表单字段和提示词模板吗？')) set({ fields: source.fields, template: source.template })
        }}><option value="">从其他商品复用表单和模板…</option>{products.filter(item => item.id !== initial.id).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}</select>
        <small>点击变量插入光标处。空选填项显示“未提供”，图片变量显示张数。联系方式不会自动写入模板。</small>
        <div className="mp-row">{[{ key: 'product_name', label: '商品名' }, { key: 'delivery', label: '交付内容' }, ...p.fields].map((f, i) =>
          <button key={i} title={'{{' + f.key + '}}'} onClick={() => insert(f.key)}>{f.label || f.key}</button>)}</div>
        <textarea ref={template} aria-label="提示词模板" value={p.template} maxLength={8000} rows={12} onChange={e => set({ template: e.target.value })} />
        {unused.length > 0 && <small>尚未写入模板的字段（仍会单独保存） · {unused.map(f => f.label || f.key).join('、')}</small>}
        <button className="button secondary" onClick={() => { setTesting(true); dialog.current?.showModal() }}><Eye size={17} />试填表单并预览</button>
      </section>
      <div className="mp-save panel">
        {error && <ErrorNotice message={error} />}
        <label className="mp-check"><input type="checkbox" checked={p.published} onChange={e => set({ published: e.target.checked })} />保存后上架</label>
        <button className="button secondary" onClick={() => { if (p === initial && amount === (initial.priceFen / 100).toFixed(2) || confirm('放弃未保存的修改？')) close() }}>取消</button>
        <button className="button primary" disabled={!validAmount} onClick={() => onSave(product)}>{saving ? '正在保存…' : p.published ? '保存并上架' : '保存为下架'}</button>
      </div>
    </fieldset>
    <dialog ref={dialog} className="mp-dialog" onClose={() => setTesting(false)}>
      <div className="mp-row"><h2>试填 · {p.name}</h2><button className="button secondary compact" onClick={() => dialog.current?.close()} aria-label="关闭预览"><X size={18} /></button></div>
      {testing && <TestPrompt product={product} />}
    </dialog>
  </>
}
