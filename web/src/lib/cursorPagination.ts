import { useState } from 'react'

export function useCursorPagination(defaultPageSize = 20) {
  const [cursor, setCursor] = useState('')
  const [cursorHistory, setCursorHistory] = useState<string[]>([])
  const [pageSize, setPageSizeState] = useState(defaultPageSize)

  function reset() {
    setCursor('')
    setCursorHistory([])
  }

  function next(nextCursor?: string) {
    if (!nextCursor) return
    setCursorHistory((current) => [...current, cursor])
    setCursor(nextCursor)
  }

  function previous() {
    const previousCursor = cursorHistory.at(-1) ?? ''
    setCursorHistory((current) => current.slice(0, -1))
    setCursor(previousCursor)
  }

  function setPageSize(value: number) {
    setPageSizeState(value)
    reset()
  }

  return {
    cursor,
    page: cursorHistory.length + 1,
    pageSize,
    canGoPrevious: cursorHistory.length > 0,
    next,
    previous,
    reset,
    setPageSize,
  }
}
