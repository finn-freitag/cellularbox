import { useCallback, useEffect, useRef, useState } from 'react'
import { Trash2 } from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { Phone, PhoneLog } from '../api/types'
import { Dialog } from './Dialog'

interface PhoneLogDialogProps {
  phone: Phone | null
  onClose: () => void
  onToast: (msg: string, err?: boolean) => void
}

const MAX_LINES = 3000

function sortLogs(list: PhoneLog[]): PhoneLog[] {
  return [...list].sort((a, b) => (a.ts === b.ts ? a.id - b.id : a.ts < b.ts ? -1 : 1))
}

function formatLogTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const today = new Date()
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  if (d.toDateString() === today.toDateString()) return time
  return `${d.toLocaleDateString(undefined, { month: 'short', day: '2-digit' })} ${time}`
}

/** Live activity log of one phone: lines streamed from the Android app plus server-side events. */
export function PhoneLogDialog({ phone, onClose, onToast }: PhoneLogDialogProps) {
  const [logs, setLogs] = useState<PhoneLog[]>([])
  const [loading, setLoading] = useState(false)
  const [showServer, setShowServer] = useState(true)
  const [follow, setFollow] = useState(true)
  const boxRef = useRef<HTMLDivElement>(null)
  const phoneId = phone?.id
  // Parent re-renders on every dashboard event; keep the callback out of effect deps.
  const toastRef = useRef(onToast)
  toastRef.current = onToast

  const load = useCallback(async () => {
    if (!phoneId) return
    setLoading(true)
    try {
      const res = await apiFetch<{ logs: PhoneLog[] }>(`/api/ui/phones/${phoneId}/logs?limit=${MAX_LINES}`)
      setLogs(sortLogs(res.logs))
    } catch (err) {
      toastRef.current(err instanceof APIError ? err.message : 'Failed to load phone log', true)
    } finally {
      setLoading(false)
    }
  }, [phoneId])

  useEffect(() => {
    if (!phoneId) {
      setLogs([])
      return
    }
    void load()
    const es = new EventSource('/api/ui/events')
    es.onmessage = (ev) => {
      try {
        const parsed = JSON.parse(ev.data) as { type: string; data: { phone_id: string; logs: PhoneLog[] } }
        if (parsed.type !== 'phone.log' || parsed.data.phone_id !== phoneId) return
        setLogs((prev) => {
          const seen = new Set(prev.map((l) => l.id))
          const merged = sortLogs([...prev, ...parsed.data.logs.filter((l) => !seen.has(l.id))])
          return merged.length > MAX_LINES ? merged.slice(merged.length - MAX_LINES) : merged
        })
      } catch {
        // ignore malformed events
      }
    }
    // Lines produced while the stream was down are fetched again on reconnect.
    es.onopen = () => void load()
    return () => es.close()
  }, [phoneId, load])

  const visible = showServer ? logs : logs.filter((l) => l.source === 'phone')

  useEffect(() => {
    const el = boxRef.current
    if (el && follow) el.scrollTop = el.scrollHeight
  }, [visible.length, follow])

  const handleClear = async () => {
    if (!phoneId || !window.confirm('Delete the stored log of this phone?')) return
    try {
      await apiFetch(`/api/ui/phones/${phoneId}/logs`, { method: 'DELETE' })
      setLogs([])
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to clear log', true)
    }
  }

  return (
    <Dialog open={phone !== null} title={`Activity Log · ${phone?.name ?? ''}`} onClose={onClose} wide>
      <div className="modal-body stack-sm">
        <div className="between wrap small">
          <div className="row gap-sm wrap">
            <label className="row gap-xs">
              <input type="checkbox" checked={showServer} onChange={(e) => setShowServer(e.target.checked)} />
              Server events
            </label>
            <label className="row gap-xs">
              <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
              Follow
            </label>
            <span className="muted">{loading ? 'Loading…' : `${visible.length} lines · live`}</span>
          </div>
          <button type="button" className="btn btn-sm" onClick={handleClear}>
            <Trash2 size={13} />
            Clear
          </button>
        </div>
        <div className="phone-log" ref={boxRef}>
          {visible.length === 0 ? (
            <div className="muted">No log lines yet. Phones running app 1.2+ stream their log here.</div>
          ) : (
            visible.map((l) => (
              <div key={l.id} className={`phone-log-line phone-log-${l.source}`}>
                <span className="phone-log-ts">{formatLogTime(l.ts)}</span>
                <span className="phone-log-src">{l.source === 'phone' ? 'PHONE' : 'SERVER'}</span>
                <span className="phone-log-text">{l.text}</span>
              </div>
            ))
          )}
        </div>
      </div>
    </Dialog>
  )
}
