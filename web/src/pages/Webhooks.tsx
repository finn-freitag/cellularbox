import { useState, type FormEvent } from 'react'
import { History, Pencil, Play, Plus, Trash2, Webhook as WebhookIcon } from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { Phone, Webhook, WebhookDelivery } from '../api/types'
import { Dialog } from '../components/Dialog'
import { CopyField, formatTime } from '../components/ui'

interface WebhooksProps {
  webhooks: Webhook[]
  phones: Phone[]
  onRefresh: () => void
  onToast: (msg: string, err?: boolean) => void
}

function parseList(raw: string): string[] {
  return raw
    .split(/[\n,;]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export function WebhooksPage({ webhooks, phones, onRefresh, onToast }: WebhooksProps) {
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<Webhook | null>(null)

  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [secret, setSecret] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [evSms, setEvSms] = useState(true)
  const [evMms, setEvMms] = useState(true)
  const [evBalance, setEvBalance] = useState(false)
  const [fromMode, setFromMode] = useState<'all' | 'allowlist'>('all')
  const [fromNumbersRaw, setFromNumbersRaw] = useState('')
  const [selectedPhones, setSelectedPhones] = useState<string[]>([])
  const [inlineMedia, setInlineMedia] = useState(false)
  const [saving, setSaving] = useState(false)

  const [historyHook, setHistoryHook] = useState<Webhook | null>(null)
  const [deliveries, setDeliveries] = useState<WebhookDelivery[]>([])
  const [testingId, setTestingId] = useState<string | null>(null)

  const openCreate = () => {
    setEditing(null)
    setName('')
    setUrl('')
    setSecret('')
    setEnabled(true)
    setEvSms(true)
    setEvMms(true)
    setEvBalance(false)
    setFromMode('all')
    setFromNumbersRaw('')
    setSelectedPhones([])
    setInlineMedia(false)
    setModalOpen(true)
  }

  const openEdit = (w: Webhook) => {
    setEditing(w)
    setName(w.name)
    setUrl(w.url)
    setSecret(w.secret)
    setEnabled(w.enabled)
    setEvSms(w.events.includes('sms.received'))
    setEvMms(w.events.includes('mms.received'))
    setEvBalance(w.events.includes('balance.low'))
    setFromMode(w.from_mode)
    setFromNumbersRaw(w.from_numbers.join('\n'))
    setSelectedPhones(w.phone_ids)
    setInlineMedia(w.include_inline_media)
    setModalOpen(true)
  }

  const handleSave = async (e: FormEvent) => {
    e.preventDefault()
    const events: string[] = []
    if (evSms) events.push('sms.received')
    if (evMms) events.push('mms.received')
    if (evBalance) events.push('balance.low')
    if (events.length === 0) {
      onToast('Select at least one event', true)
      return
    }
    setSaving(true)
    const body = {
      name: name || 'Incoming Webhook',
      url,
      secret,
      enabled,
      events,
      phone_ids: selectedPhones,
      from_mode: fromMode,
      from_numbers: fromMode === 'allowlist' ? parseList(fromNumbersRaw) : [],
      include_inline_media: inlineMedia,
    }
    try {
      if (editing) {
        await apiFetch(`/api/ui/webhooks/${editing.id}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        })
        onToast('Updated webhook')
      } else {
        await apiFetch('/api/ui/webhooks', {
          method: 'POST',
          body: JSON.stringify(body),
        })
        onToast('Created webhook')
      }
      setModalOpen(false)
      onRefresh()
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to save webhook', true)
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async (w: Webhook) => {
    setTestingId(w.id)
    try {
      const res = await apiFetch<{ delivery: WebhookDelivery }>(`/api/ui/webhooks/${w.id}/test`, {
        method: 'POST',
      })
      if (res.delivery.status === 'delivered') {
        onToast(`Test webhook delivered (HTTP ${res.delivery.response_code} in ${res.delivery.duration_ms} ms)`)
      } else {
        onToast(`Webhook failed (${res.delivery.response_code || 'network error'}): ${res.delivery.response_body}`, true)
      }
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Test webhook failed', true)
    } finally {
      setTestingId(null)
    }
  }

  const openHistory = async (w: Webhook) => {
    setHistoryHook(w)
    setDeliveries([])
    try {
      const res = await apiFetch<{ deliveries: WebhookDelivery[] }>(`/api/ui/webhooks/${w.id}/deliveries`)
      setDeliveries(res.deliveries)
    } catch {
      // ignore
    }
  }

  const handleDelete = async (w: Webhook) => {
    if (!window.confirm(`Delete webhook "${w.name}"?`)) return
    try {
      await apiFetch(`/api/ui/webhooks/${w.id}`, { method: 'DELETE' })
      onRefresh()
      onToast(`Deleted ${w.name}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to delete webhook', true)
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Incoming Webhooks</h1>
          <p className="muted">
            Push incoming SMS and MMS messages and low-balance alerts in real time to your own HTTP endpoints, signed with HMAC-SHA256 (<code>X-CellularBox-Signature</code>).
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn btn-primary" onClick={openCreate}>
            <Plus size={16} />
            New Webhook
          </button>
        </div>
      </div>

      <div className="card card-flush">
        {webhooks.length === 0 ? (
          <div className="empty">
            <div className="empty-icon">
              <WebhookIcon size={20} />
            </div>
            <strong>No webhooks configured</strong>
            <p className="muted small">
              Add a webhook URL to receive instant HTTP POST callbacks with automatic retries whenever an SMS or MMS arrives.
            </p>
          </div>
        ) : (
          <div className="table-wrapper" tabIndex={0} role="region" aria-label="Configured webhooks">
            <table className="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Target URL</th>
                  <th>Events</th>
                  <th>Sender Filter</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {webhooks.map((w) => (
                  <tr key={w.id}>
                    <td data-label="Name" className="strong">
                      {w.name}
                    </td>
                    <td data-label="URL" className="mono small break">
                      {w.url}
                    </td>
                    <td data-label="Events" className="small">
                      {w.events.join(', ')}
                    </td>
                    <td data-label="Sender Filter" className="small">
                      {w.from_mode === 'all' ? 'Any sender' : w.from_numbers.join(', ')}
                    </td>
                    <td data-label="Status">
                      <span className={w.enabled ? 'badge badge-ok' : 'badge badge-neutral'}>
                        {w.enabled ? 'Enabled' : 'Paused'}
                      </span>
                    </td>
                    <td className="actions">
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={testingId === w.id}
                        onClick={() => handleTest(w)}
                      >
                        <Play size={13} />
                        {testingId === w.id ? 'Sending…' : 'Test'}
                      </button>{' '}
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label="Delivery history"
                        title="Delivery history"
                        onClick={() => openHistory(w)}
                      >
                        <History size={15} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label={`Edit ${w.name}`}
                        title="Edit webhook"
                        onClick={() => openEdit(w)}
                      >
                        <Pencil size={15} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn icon-danger"
                        aria-label={`Delete ${w.name}`}
                        title="Delete webhook"
                        onClick={() => handleDelete(w)}
                      >
                        <Trash2 size={15} />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Create / Edit Webhook Modal */}
      <Dialog
        open={modalOpen}
        wide
        title={editing ? `Edit Webhook: ${editing.name}` : 'Create Incoming Webhook'}
        onClose={() => setModalOpen(false)}
      >
        <form onSubmit={handleSave}>
          <div className="modal-body">
            <div className="grid-2">
              <div className="field">
                <label className="field-label" htmlFor="wh-name">
                  Webhook name
                </label>
                <input
                  id="wh-name"
                  type="text"
                  placeholder="e.g. n8n Automation, Slack Bridge"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                  autoFocus
                />
              </div>
              <div className="field">
                <label className="field-label" htmlFor="wh-url">
                  Endpoint URL
                </label>
                <input
                  id="wh-url"
                  type="url"
                  placeholder="https://example.com/hooks/cellularbox"
                  value={url}
                  onChange={(e) => setUrl(e.target.value)}
                  required
                />
              </div>
            </div>

            <div className="field">
              <label className="field-label" htmlFor="wh-secret">
                HMAC-SHA256 signing secret {editing ? '' : '(leave blank to auto-generate)'}
              </label>
              {editing ? (
                <CopyField value={secret} label="Webhook secret" />
              ) : (
                <input
                  id="wh-secret"
                  type="text"
                  className="mono"
                  placeholder="Auto-generated cb_whsec_... if left empty"
                  value={secret}
                  onChange={(e) => setSecret(e.target.value)}
                />
              )}
              <span className="field-hint">
                Verify authenticity via <code>X-CellularBox-Signature: sha256=HMAC(secret, timestamp + "." + rawBody)</code>.
              </span>
            </div>

            <div className="grid-2">
              <div className="field">
                <span className="field-label">Events</span>
                <label className="row gap-xs small">
                  <input type="checkbox" checked={evSms} onChange={(e) => setEvSms(e.target.checked)} />
                  <span>Incoming SMS (<code>sms.received</code>)</span>
                </label>
                <label className="row gap-xs small">
                  <input type="checkbox" checked={evMms} onChange={(e) => setEvMms(e.target.checked)} />
                  <span>Incoming MMS (<code>mms.received</code>)</span>
                </label>
                <label className="row gap-xs small">
                  <input type="checkbox" checked={evBalance} onChange={(e) => setEvBalance(e.target.checked)} />
                  <span>Low prepaid balance (<code>balance.low</code>)</span>
                </label>
                <label className="row gap-xs small">
                  <input type="checkbox" checked={inlineMedia} onChange={(e) => setInlineMedia(e.target.checked)} />
                  <span>Include inline base64 MMS attachments (&le; 2 MB)</span>
                </label>
                <label className="row gap-xs small">
                  <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                  <span>Webhook enabled</span>
                </label>
              </div>

              <div className="field">
                <label className="field-label" htmlFor="wh-from-mode">
                  Sender filter
                </label>
                <select
                  id="wh-from-mode"
                  value={fromMode}
                  onChange={(e) => setFromMode(e.target.value as 'all' | 'allowlist')}
                >
                  <option value="all">Trigger for every sender</option>
                  <option value="allowlist">Only trigger for specific senders</option>
                </select>
                {fromMode === 'allowlist' && (
                  <textarea
                    rows={3}
                    className="mono"
                    aria-label="Allowed webhook sender numbers"
                    placeholder={'+49170*\nPayPal'}
                    value={fromNumbersRaw}
                    onChange={(e) => setFromNumbersRaw(e.target.value)}
                  />
                )}
              </div>
            </div>

            {phones.length > 0 && (
              <div className="field">
                <span className="field-label">Filter by phone (leave unchecked for all phones)</span>
                <div className="row wrap gap-sm">
                  {phones.map((p) => (
                    <label key={p.id} className="row gap-xs small">
                      <input
                        type="checkbox"
                        checked={selectedPhones.includes(p.id)}
                        onChange={() =>
                          setSelectedPhones((prev) =>
                            prev.includes(p.id) ? prev.filter((x) => x !== p.id) : [...prev, p.id],
                          )
                        }
                      />
                      <span>{p.name}</span>
                    </label>
                  ))}
                </div>
              </div>
            )}
          </div>
          <div className="modal-foot">
            <button type="button" className="btn" onClick={() => setModalOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={saving}>
              {saving ? 'Saving…' : editing ? 'Save Webhook' : 'Create Webhook'}
            </button>
          </div>
        </form>
      </Dialog>

      {/* Delivery Log Modal */}
      <Dialog
        open={historyHook !== null}
        wide
        title={historyHook ? `Deliveries: ${historyHook.name}` : 'Deliveries'}
        onClose={() => setHistoryHook(null)}
      >
        <div className="modal-body">
          {deliveries.length === 0 ? (
            <p className="muted">No deliveries recorded for this webhook yet.</p>
          ) : (
            <div className="table-wrapper" tabIndex={0} role="region" aria-label="Webhook delivery attempts">
              <table className="table">
                <thead>
                  <tr>
                    <th>Event</th>
                    <th>Status</th>
                    <th>HTTP</th>
                    <th>Attempts</th>
                    <th>Duration</th>
                    <th>Time</th>
                  </tr>
                </thead>
                <tbody>
                  {deliveries.map((d) => (
                    <tr key={d.id}>
                      <td data-label="Event" className="mono small">
                        {d.event}
                      </td>
                      <td data-label="Status">
                        <span className={d.status === 'delivered' ? 'badge badge-ok' : 'badge badge-error'}>
                          {d.status}
                        </span>
                      </td>
                      <td data-label="HTTP" className="mono small">
                        {d.response_code || 'ERR'}
                      </td>
                      <td data-label="Attempts">{d.attempts}</td>
                      <td data-label="Duration" className="small muted">
                        {d.duration_ms} ms
                      </td>
                      <td data-label="Time" className="small muted nowrap">
                        {formatTime(d.created_at)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        <div className="modal-foot">
          <button type="button" className="btn" onClick={() => setHistoryHook(null)}>
            Close
          </button>
        </div>
      </Dialog>
    </div>
  )
}
