import { useCallback, useEffect, useRef, useState } from 'react'
import { apiFetch } from './api/client'
import type {
  APIKey,
  InstanceSettings,
  Message,
  OverviewData,
  Phone,
  UIStatus,
  User,
  Webhook,
} from './api/types'
import { Layout, type NavTab } from './components/Layout'
import type { ToastItem } from './components/ui'
import { ApiKeysPage } from './pages/ApiKeys'
import { LoginPage } from './pages/Login'
import { MessagesPage } from './pages/Messages'
import { OverviewPage } from './pages/Overview'
import { PhonesPage } from './pages/Phones'
import { SettingsPage } from './pages/Settings'
import { UsersPage } from './pages/Users'
import { WebhooksPage } from './pages/Webhooks'
import { applyTheme, getStoredTheme } from './theme'

export function App() {
  const [loading, setLoading] = useState(true)
  const [status, setStatus] = useState<UIStatus>({
    setup_required: false,
    allow_registration: false,
    version: 'dev',
    public_url: '',
  })
  const [user, setUser] = useState<User | null>(null)
  const [settings, setSettings] = useState<InstanceSettings>({ allow_registration: false })
  const [tab, setTab] = useState<NavTab>('overview')

  const [overview, setOverview] = useState<OverviewData | null>(null)
  const [phones, setPhones] = useState<Phone[]>([])
  const [messages, setMessages] = useState<Message[]>([])
  const [apiKeys, setApiKeys] = useState<APIKey[]>([])
  const [webhooks, setWebhooks] = useState<Webhook[]>([])

  // Message filters
  const [msgPhone, setMsgPhone] = useState('')
  const [msgDir, setMsgDir] = useState('')
  const [msgType, setMsgType] = useState('')
  const [msgSearch, setMsgSearch] = useState('')

  const [toasts, setToasts] = useState<ToastItem[]>([])
  const toastSeq = useRef(0)

  const addToast = useCallback((text: string, error = false) => {
    const id = ++toastSeq.current
    setToasts((prev) => [...prev, { id, text, error }])
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id))
    }, 4200)
  }, [])

  useEffect(() => {
    applyTheme(getStoredTheme())
  }, [])

  const loadBoot = useCallback(async () => {
    try {
      const st = await apiFetch<UIStatus>('/api/ui/status')
      setStatus(st)
      if (!st.setup_required) {
        try {
          const me = await apiFetch<{ user: User; settings: InstanceSettings; version: string }>('/api/ui/me')
          setUser(me.user)
          setSettings(me.settings)
        } catch {
          setUser(null)
        }
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadBoot()
  }, [loadBoot])

  const loadAll = useCallback(async () => {
    if (!user) return
    const params = new URLSearchParams()
    if (msgPhone) params.set('phone_id', msgPhone)
    if (msgDir) params.set('direction', msgDir)
    if (msgType) params.set('type', msgType)
    if (msgSearch) params.set('q', msgSearch)
    params.set('limit', '150')

    try {
      const [ov, ph, ms, ks, wh] = await Promise.all([
        apiFetch<OverviewData>('/api/ui/overview'),
        apiFetch<{ phones: Phone[] }>('/api/ui/phones'),
        apiFetch<{ messages: Message[] }>(`/api/ui/messages?${params.toString()}`),
        apiFetch<{ api_keys: APIKey[] }>('/api/ui/api-keys'),
        apiFetch<{ webhooks: Webhook[] }>('/api/ui/webhooks'),
      ])
      setOverview(ov)
      setPhones(ph.phones)
      setMessages(ms.messages)
      setApiKeys(ks.api_keys)
      setWebhooks(wh.webhooks)
    } catch {
      // ignore transient errors
    }
  }, [user, msgPhone, msgDir, msgType, msgSearch])

  useEffect(() => {
    void loadAll()
  }, [loadAll])

  // Real-time Server-Sent Events stream from /api/ui/events
  useEffect(() => {
    if (!user) return
    const es = new EventSource('/api/ui/events')
    es.onmessage = (ev) => {
      // Log lines stream at high rate and are consumed by the log viewer only.
      if (typeof ev.data === 'string' && ev.data.startsWith('{"type":"phone.log"')) return
      void loadAll()
    }
    return () => {
      es.close()
    }
  }, [user, loadAll])

  const handleLogout = async () => {
    try {
      await apiFetch('/api/ui/logout', { method: 'POST' })
    } catch {
      // ignore
    }
    setUser(null)
    void loadBoot()
  }

  if (loading) {
    return (
      <div className="login-wrap">
        <span className="muted">Loading CellularBox…</span>
      </div>
    )
  }

  if (!user) {
    return (
      <LoginPage
        status={status}
        onAuth={(u) => {
          setUser(u)
          setStatus((s) => ({ ...s, setup_required: false }))
        }}
      />
    )
  }

  return (
    <>
      <Layout
        user={user}
        version={status.version}
        tab={tab}
        onTab={setTab}
        onLogout={handleLogout}
      >
        {tab === 'overview' && <OverviewPage data={overview} onNavigate={setTab} />}
        {tab === 'phones' && <PhonesPage phones={phones} onRefresh={loadAll} onToast={addToast} />}
        {tab === 'messages' && (
          <MessagesPage
            messages={messages}
            phones={phones}
            filterPhone={msgPhone}
            filterDir={msgDir}
            filterType={msgType}
            search={msgSearch}
            onFilterChange={(next) => {
              if (next.phone !== undefined) setMsgPhone(next.phone)
              if (next.dir !== undefined) setMsgDir(next.dir)
              if (next.type !== undefined) setMsgType(next.type)
              if (next.q !== undefined) setMsgSearch(next.q)
            }}
            onRefresh={loadAll}
            onToast={addToast}
          />
        )}
        {tab === 'apikeys' && (
          <ApiKeysPage keys={apiKeys} phones={phones} onRefresh={loadAll} onToast={addToast} />
        )}
        {tab === 'webhooks' && (
          <WebhooksPage webhooks={webhooks} phones={phones} onRefresh={loadAll} onToast={addToast} />
        )}
        {tab === 'users' && user.role === 'admin' && (
          <UsersPage currentUser={user} onToast={addToast} />
        )}
        {tab === 'settings' && (
          <SettingsPage
            user={user}
            settings={settings}
            onSettingsChanged={(s) => {
              setSettings(s)
              setStatus((prev) => ({ ...prev, allow_registration: s.allow_registration }))
            }}
            onToast={addToast}
          />
        )}
      </Layout>

      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={t.error ? 'toast toast-error' : 'toast'}>
            <span>{t.text}</span>
          </div>
        ))}
      </div>
    </>
  )
}
