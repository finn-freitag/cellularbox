import { useState, type ReactNode } from 'react'
import {
  Activity,
  KeyRound,
  LogOut,
  Menu,
  MessageSquare,
  Moon,
  Settings as SettingsIcon,
  Smartphone,
  Sun,
  Users as UsersIcon,
  Webhook as WebhookIcon,
} from 'lucide-react'
import type { User } from '../api/types'
import { applyTheme, getStoredTheme, type ThemeMode } from '../theme'
import { Logo } from './Logo'

export type NavTab = 'overview' | 'phones' | 'messages' | 'apikeys' | 'webhooks' | 'users' | 'settings'

interface LayoutProps {
  user: User
  version: string
  tab: NavTab
  onTab: (t: NavTab) => void
  onLogout: () => void
  children: ReactNode
}

export function Layout({ user, version, tab, onTab, onLogout, children }: LayoutProps) {
  const [navOpen, setNavOpen] = useState(false)
  const [theme, setTheme] = useState<ThemeMode>(() => getStoredTheme())

  const cycleTheme = () => {
    const next: ThemeMode = theme === 'system' ? 'dark' : theme === 'dark' ? 'light' : 'system'
    setTheme(next)
    applyTheme(next)
  }

  const pick = (t: NavTab) => {
    onTab(t)
    setNavOpen(false)
  }

  const items: { id: NavTab; label: string; icon: ReactNode; adminOnly?: boolean }[] = [
    { id: 'overview', label: 'Overview', icon: <Activity size={17} /> },
    { id: 'phones', label: 'Phones & SIMs', icon: <Smartphone size={17} /> },
    { id: 'messages', label: 'SMS & MMS', icon: <MessageSquare size={17} /> },
    { id: 'apikeys', label: 'API Keys', icon: <KeyRound size={17} /> },
    { id: 'webhooks', label: 'Webhooks', icon: <WebhookIcon size={17} /> },
    { id: 'users', label: 'Users', icon: <UsersIcon size={17} />, adminOnly: true },
    { id: 'settings', label: 'Settings', icon: <SettingsIcon size={17} /> },
  ]

  return (
    <div className={navOpen ? 'shell nav-open' : 'shell'}>
      <header className="topbar">
        <button type="button" className="icon-btn" aria-label="Toggle menu" onClick={() => setNavOpen(!navOpen)}>
          <Menu size={20} />
        </button>
        <div className="brand">
          <Logo size={24} />
          <span>CellularBox</span>
        </div>
      </header>

      <div className="scrim" onClick={() => setNavOpen(false)} aria-hidden="true" />

      <aside className="sidebar">
        <div className="brand brand-side">
          <Logo size={26} />
          <span>CellularBox</span>
        </div>

        <nav className="nav" aria-label="Primary navigation">
          <div className="nav-section">Gateway</div>
          {items
            .filter((i) => !i.adminOnly || user.role === 'admin')
            .map((item) => (
              <button
                key={item.id}
                type="button"
                className={tab === item.id ? 'nav-link active' : 'nav-link'}
                aria-current={tab === item.id ? 'page' : undefined}
                onClick={() => pick(item.id)}
              >
                {item.icon}
                <span>{item.label}</span>
              </button>
            ))}
        </nav>

        <div className="sidebar-foot">
          <div className="whoami">
            <div className="avatar">{(user.name || user.email || '?').slice(0, 1).toUpperCase()}</div>
            <div className="whoami-text">
              <span className="strong truncate">{user.name || user.email}</span>
              <span className="muted small truncate">{user.role === 'admin' ? 'Admin' : 'User'} · {user.email}</span>
            </div>
          </div>
          <div className="between">
            <button type="button" className="btn btn-sm" onClick={cycleTheme} title={`Theme: ${theme}`}>
              {theme === 'dark' ? <Moon size={14} /> : <Sun size={14} />}
              <span>{theme === 'system' ? 'Auto' : theme === 'dark' ? 'Dark' : 'Light'}</span>
            </button>
            <span className="muted small mono">{version}</span>
            <button type="button" className="icon-btn icon-danger" aria-label="Sign out" title="Sign out" onClick={onLogout}>
              <LogOut size={16} />
            </button>
          </div>
        </div>
      </aside>

      <main className="main">{children}</main>
    </div>
  )
}
