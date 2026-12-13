import type { DailyUsage } from '../types'
import { formatUSD } from '../lib/format'

export function UsageChart({ data }: { data: DailyUsage[] }) {
  const values = data.map((item) => item.cost_microusd)
  const max = Math.max(...values, 1)
  const width = 720
  const height = 180
  const points = data.map((item, index) => {
    const x = data.length === 1 ? width / 2 : (index / (data.length - 1)) * width
    const y = height - (item.cost_microusd / max) * (height - 24) - 8
    return { x, y, item }
  })
  const line = points.map(({ x, y }) => `${x},${y}`).join(' ')
  const area = points.length ? `0,${height} ${line} ${width},${height}` : ''

  return (
    <div className="chart-wrap">
      <svg viewBox={`0 0 ${width} ${height}`} role="img" aria-label="近七天用量折线图" preserveAspectRatio="none">
        {[0.25, 0.5, 0.75].map((ratio) => <line key={ratio} x1="0" x2={width} y1={height * ratio} y2={height * ratio} className="chart-grid" />)}
        {points.length > 0 && <polygon points={area} className="chart-area" />}
        {points.length > 1 && <polyline points={line} className="chart-line" />}
        {points.map(({ x, y, item }) => (
          <g key={item.day}>
            <circle cx={x} cy={y} r="4" className="chart-dot"><title>{`${item.day}: ${formatUSD(item.cost_microusd, 4)}`}</title></circle>
          </g>
        ))}
      </svg>
      <div className="chart-labels">
        {data.map((item) => <span key={item.day}>{new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric' }).format(new Date(`${item.day}T00:00:00`))}</span>)}
      </div>
    </div>
  )
}
