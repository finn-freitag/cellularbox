import { useState, type FormEvent } from 'react'
import { KeyRound, Pencil, Plus, Trash2 } from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { APIKey, Phone, ScopeMode } from '../api/types'
import { Dialog } from '../components/Dialog'
import { CodeBlock, CopyField, formatTime } from '../components/ui'

interface ApiKeysProps {
  keys: APIKey[]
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

function describeScope(mode: ScopeMode, nums: string[]): string {
  if (mode === 'none') return 'Disabled'
  if (mode === 'all') return 'Any number'
  return nums.length > 0 ? nums.join(', ') : 'Allowlist (empty)'
}

export function ApiKeysPage({ keys, phones, onRefresh, onToast }: ApiKeysProps) {
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<APIKey | null>(null)

  const [name, setName] = useState('')
  const [selectedPhones, setSelectedPhones] = useState<string[]>([])
  const [sendMode, setSendMode] = useState<ScopeMode>('all')
  const [sendNumbersRaw, setSendNumbersRaw] = useState('')
  const [receiveMode, setReceiveMode] = useState<ScopeMode>('all')
  const [receiveNumbersRaw, setReceiveNumbersRaw] = useState('')
  const [allowUssd, setAllowUssd] = useState(false)
  const [saving, setSaving] = useState(false)

  const [createdSecret, setCreatedSecret] = useState<{ name: string; secret: string } | null>(null)

  const openCreate = () => {
    setEditing(null)
    setName('')
    setSelectedPhones([])
    setSendMode('all')
    setSendNumbersRaw('')
    setReceiveMode('all')
    setReceiveNumbersRaw('')
    setAllowUssd(false)
    setModalOpen(true)
  }

  const openEdit = (k: APIKey) => {
    setEditing(k)
    setName(k.name)
    setSelectedPhones(k.phone_ids)
    setSendMode(k.send_mode)
    setSendNumbersRaw(k.send_numbers.join('\n'))
    setReceiveMode(k.receive_mode)
    setReceiveNumbersRaw(k.receive_numbers.join('\n'))
    setAllowUssd(k.allow_ussd)
    setModalOpen(true)
  }

  const togglePhone = (id: string) => {
    setSelectedPhones((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setSaving(true)
    const payload = {
      name: name || 'Application Key',
      phone_ids: selectedPhones,
      send_mode: sendMode,
      send_numbers: sendMode === 'allowlist' ? parseList(sendNumbersRaw) : [],
      receive_mode: receiveMode,
      receive_numbers: receiveMode === 'allowlist' ? parseList(receiveNumbersRaw) : [],
      allow_ussd: allowUssd,
    }
    try {
      if (editing) {
        await apiFetch(`/api/ui/api-keys/${editing.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        })
        setModalOpen(false)
        onRefresh()
        onToast('Updated API key permissions')
      } else {
        const res = await apiFetch<{ api_key: APIKey; secret: string }>('/api/ui/api-keys', {
          method: 'POST',
          body: JSON.stringify(payload),
        })
        setModalOpen(false)
        setCreatedSecret({ name: res.api_key.name, secret: res.secret })
        onRefresh()
        onToast('Created new API key')
      }
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to save API key', true)
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (k: APIKey) => {
    if (!window.confirm(`Revoke API key "${k.name}" (${k.key_prefix}…)?`)) return
    try {
      await apiFetch(`/api/ui/api-keys/${k.id}`, { method: 'DELETE' })
      onRefresh()
      onToast(`Revoked ${k.name}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to revoke API key', true)
    }
  }

  const origin = window.location.origin

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Application API Keys</h1>
          <p className="muted">
            Create scoped API keys for your applications and define which phone numbers they are allowed to send to or receive from.
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn btn-primary" onClick={openCreate}>
            <Plus size={16} />
            New API Key
          </button>
        </div>
      </div>

      <div className="card card-flush">
        {keys.length === 0 ? (
          <div className="empty">
            <div className="empty-icon">
              <KeyRound size={20} />
            </div>
            <strong>No API keys yet</strong>
            <p className="muted small">Create an API key to send and fetch SMS/MMS from your scripts and services.</p>
          </div>
        ) : (
          <div className="table-wrapper" tabIndex={0} role="region" aria-label="Application API keys">
            <table className="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Key Prefix</th>
                  <th>Send Permission</th>
                  <th>Receive Permission</th>
                  <th>Phones</th>
                  <th>Last Used</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id}>
                    <td data-label="Name" className="strong">
                      {k.name}
                    </td>
                    <td data-label="Prefix" className="mono small muted">
                      {k.key_prefix}…
                    </td>
                    <td data-label="Send">
                      <span
                        className={
                          k.send_mode === 'none'
                            ? 'badge badge-neutral'
                            : k.send_mode === 'all'
                              ? 'badge badge-ok'
                              : 'badge badge-info'
                        }
                      >
                        {describeScope(k.send_mode, k.send_numbers)}
                      </span>
                    </td>
                    <td data-label="Receive">
                      <span
                        className={
                          k.receive_mode === 'none'
                            ? 'badge badge-neutral'
                            : k.receive_mode === 'all'
                              ? 'badge badge-ok'
                              : 'badge badge-info'
                        }
                      >
                        {describeScope(k.receive_mode, k.receive_numbers)}
                      </span>
                    </td>
                    <td data-label="Phones" className="small muted">
                      {k.phone_ids.length === 0 ? 'All phones' : `${k.phone_ids.length} selected`}
                    </td>
                    <td data-label="Last Used" className="small muted nowrap">
                      {formatTime(k.last_used_at)}
                    </td>
                    <td className="actions">
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label={`Edit ${k.name}`}
                        title="Edit permissions"
                        onClick={() => openEdit(k)}
                      >
                        <Pencil size={15} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn icon-danger"
                        aria-label={`Revoke ${k.name}`}
                        title="Revoke key"
                        onClick={() => handleDelete(k)}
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

      <div className="grid-2">
        <div className="card">
          <h2>Fetch Latest Incoming SMS &amp; MMS</h2>
          <CodeBlock
            title="GET /api/v1/messages/incoming"
            code={`curl "${origin}/api/v1/messages/incoming?limit=20&since_seq=0" \\
  -H "Authorization: Bearer cb_key_YOUR_API_KEY"`}
          />
        </div>
        <div className="card">
          <h2>Send MMS with Media Attachment</h2>
          <CodeBlock
            title="POST /api/v1/messages/send (multipart)"
            code={`curl -X POST "${origin}/api/v1/messages/send" \\
  -H "Authorization: Bearer cb_key_YOUR_API_KEY" \\
  -F "to=+491701234567" \\
  -F "subject=Alert Snapshot" \\
  -F "body=Camera frame attached" \\
  -F "attachments=@snapshot.jpg"`}
          />
        </div>
      </div>

      {/* Create / Edit API Key Modal */}
      <Dialog
        open={modalOpen}
        wide
        title={editing ? `Edit API Key: ${editing.name}` : 'Create Application API Key'}
        onClose={() => setModalOpen(false)}
      >
        <form onSubmit={handleSubmit}>
          <div className="modal-body">
            <div className="field">
              <label className="field-label" htmlFor="key-name">
                Application name
              </label>
              <input
                id="key-name"
                type="text"
                placeholder="e.g. Home Assistant, Auth OTP Reader, Monitoring"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
                autoFocus
              />
            </div>

            <div className="grid-2">
              <div className="field">
                <label className="field-label" htmlFor="key-send-mode">
                  Outgoing SMS/MMS permission
                </label>
                <select
                  id="key-send-mode"
                  value={sendMode}
                  onChange={(e) => setSendMode(e.target.value as ScopeMode)}
                >
                  <option value="all">Can send to every phone number</option>
                  <option value="allowlist">Can send only to specific numbers / prefixes</option>
                  <option value="none">Cannot send SMS/MMS</option>
                </select>
                {sendMode === 'allowlist' && (
                  <textarea
                    rows={3}
                    className="mono"
                    aria-label="Allowed recipient phone numbers"
                    placeholder={'+491701234567\n+49151*'}
                    value={sendNumbersRaw}
                    onChange={(e) => setSendNumbersRaw(e.target.value)}
                  />
                )}
                <span className="field-hint">
                  One number per line (or comma-separated). Supports exact numbers (<code>+491701234567</code>) and prefix wildcards (<code>+49*</code>).
                </span>
              </div>

              <div className="field">
                <label className="field-label" htmlFor="key-recv-mode">
                  Incoming SMS/MMS permission
                </label>
                <select
                  id="key-recv-mode"
                  value={receiveMode}
                  onChange={(e) => setReceiveMode(e.target.value as ScopeMode)}
                >
                  <option value="all">Can receive from every number / sender</option>
                  <option value="allowlist">Can receive only from specific numbers / senders</option>
                  <option value="none">Cannot read incoming SMS/MMS</option>
                </select>
                {receiveMode === 'allowlist' && (
                  <textarea
                    rows={3}
                    className="mono"
                    aria-label="Allowed sender phone numbers or sender IDs"
                    placeholder={'+491701234567\nGitHub\nDHL*'}
                    value={receiveNumbersRaw}
                    onChange={(e) => setReceiveNumbersRaw(e.target.value)}
                  />
                )}
                <span className="field-hint">
                  Supports E.164 numbers, prefixes (<code>+49*</code>), and alphanumeric sender IDs (<code>GitHub</code>, <code>PayPal</code>).
                </span>
              </div>
            </div>

            {phones.length > 0 && (
              <div className="field">
                <span className="field-label">Allowed phones (leave all unchecked for any connected phone)</span>
                <div className="row wrap gap-sm">
                  {phones.map((p) => (
                    <label key={p.id} className="row gap-xs small">
                      <input
                        type="checkbox"
                        checked={selectedPhones.includes(p.id)}
                        onChange={() => togglePhone(p.id)}
                      />
                      <span>
                        {p.name} {p.phone_number ? `(${p.phone_number})` : ''}
                      </span>
                    </label>
                  ))}
                </div>
              </div>
            )}

            <label className="row gap-sm small">
              <input type="checkbox" checked={allowUssd} onChange={(e) => setAllowUssd(e.target.checked)} />
              <span>Allow this API key to trigger live USSD prepaid balance checks (<code>POST /api/v1/phones/&#123;id&#125;/ussd</code>)</span>
            </label>
          </div>
          <div className="modal-foot">
            <button type="button" className="btn" onClick={() => setModalOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={saving}>
              {saving ? 'Saving…' : editing ? 'Save Changes' : 'Create API Key'}
            </button>
          </div>
        </form>
      </Dialog>

      {/* One-Time API Key Secret Dialog */}
      <Dialog
        open={createdSecret !== null}
        title="Copy Your API Key"
        closedBy="closerequest"
        onClose={() => setCreatedSecret(null)}
      >
        {createdSecret && (
          <>
            <div className="modal-body">
              <div className="alert alert-ok">
                API key for <strong>{createdSecret.name}</strong> created. Store it securely—it will not be shown again.
              </div>
              <div className="field">
                <span className="field-label">API Key Secret</span>
                <CopyField value={createdSecret.secret} label="API Key Secret" />
              </div>
            </div>
            <div className="modal-foot">
              <button type="button" className="btn btn-primary" onClick={() => setCreatedSecret(null)}>
                Done
              </button>
            </div>
          </>
        )}
      </Dialog>
    </div>
  )
}
