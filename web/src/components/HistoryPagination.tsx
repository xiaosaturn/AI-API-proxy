import { ChevronLeft, ChevronRight } from 'lucide-react'

type HistoryPaginationProps = {
  page: number
  pageSize: number
  hasMore: boolean
  canGoPrevious: boolean
  totalCount?: number
  totalPages?: number
  disabled?: boolean
  onPrevious: () => void
  onNext: () => void
  onPageSizeChange: (pageSize: number) => void
}

export function HistoryPagination({ page, pageSize, hasMore, canGoPrevious, totalCount, totalPages, disabled = false, onPrevious, onNext, onPageSizeChange }: HistoryPaginationProps) {
  const pageSummary = totalPages === undefined
    ? `第 ${page} 页`
    : `第 ${page} / ${Math.max(totalPages, 1)} 页 · 共 ${totalCount ?? 0} 条`
  return (
    <div className="history-pagination">
      <span>{pageSummary}</span>
      <label>每页
        <select value={pageSize} onChange={(event) => onPageSizeChange(Number(event.target.value))} disabled={disabled}>
          <option value={20}>20 条</option>
          <option value={50}>50 条</option>
          <option value={100}>100 条</option>
        </select>
      </label>
      <div>
        <button className="button compact secondary" type="button" onClick={onPrevious} disabled={disabled || !canGoPrevious}><ChevronLeft size={14} /> 上一页</button>
        <button className="button compact secondary" type="button" onClick={onNext} disabled={disabled || !hasMore}>下一页 <ChevronRight size={14} /></button>
      </div>
    </div>
  )
}
