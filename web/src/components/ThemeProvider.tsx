import { Moon, Sun } from 'lucide-react'
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

type Theme = 'light' | 'dark'

type ThemeContextValue = {
  theme: Theme
  toggleTheme: () => void
}

const storageKey = 'relay-theme'
const ThemeContext = createContext<ThemeContextValue | null>(null)

function initialTheme(): Theme {
  return document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState<Theme>(initialTheme)

  useEffect(() => {
    const root = document.documentElement
    root.dataset.theme = theme
    root.style.colorScheme = theme
    window.localStorage.setItem(storageKey, theme)
    const themeColor = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
    themeColor?.setAttribute('content', theme === 'dark' ? '#111418' : '#0b1a39')
  }, [theme])

  useEffect(() => {
    const syncTheme = (event: StorageEvent) => {
      if (event.key === storageKey && (event.newValue === 'light' || event.newValue === 'dark')) {
        setTheme(event.newValue)
      }
    }
    window.addEventListener('storage', syncTheme)
    return () => window.removeEventListener('storage', syncTheme)
  }, [])

  const toggleTheme = useCallback(() => {
    setTheme((current) => current === 'dark' ? 'light' : 'dark')
  }, [])
  const value = useMemo(() => ({ theme, toggleTheme }), [theme, toggleTheme])

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

export function ThemeToggle({ className = '', compact = false }: { className?: string; compact?: boolean }) {
  const context = useContext(ThemeContext)
  if (!context) throw new Error('ThemeToggle 必须在 ThemeProvider 内使用')
  const nextThemeLabel = context.theme === 'dark' ? '浅色模式' : '暗黑模式'

  return (
    <button
      className={`theme-toggle${compact ? ' compact' : ''}${className ? ` ${className}` : ''}`}
      type="button"
      onClick={context.toggleTheme}
      aria-label={`切换到${nextThemeLabel}`}
      title={`切换到${nextThemeLabel}`}
    >
      {context.theme === 'dark' ? <Sun size={17} /> : <Moon size={17} />}
      {!compact ? <span>{nextThemeLabel}</span> : null}
    </button>
  )
}
