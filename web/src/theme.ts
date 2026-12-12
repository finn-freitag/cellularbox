export type ThemeMode = 'system' | 'light' | 'dark'

const STORAGE_KEY = 'cellularbox_theme'

export function getStoredTheme(): ThemeMode {
  const v = localStorage.getItem(STORAGE_KEY)
  if (v === 'light' || v === 'dark' || v === 'system') return v
  return 'system'
}

export function applyTheme(mode: ThemeMode) {
  localStorage.setItem(STORAGE_KEY, mode)
  const root = document.documentElement
  if (mode === 'system') {
    root.removeAttribute('data-theme')
  } else {
    root.setAttribute('data-theme', mode)
  }
}
