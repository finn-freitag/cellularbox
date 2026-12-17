import { useState, type FormEvent } from 'react'
import { ArrowDownLeft, ArrowUpRight, Paperclip, Search, Send } from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { Message, Phone } from '../api/types'
import { Dialog } from '../components/Dialog'
import { formatBytes, formatTime, statusBadgeClass } from '../components/ui'

interface MessagesProps {
  messages: Message[]
  phones: Phone[]
  filterPhone: string
  filterDir: string
  filterType: string
  search: string
  onFilterChange: (next: { phone?: string; dir?: string; type?: string; q?: string }) => void
  onRefresh: () => void
  onToast: (msg: string, err?: boolean) => void
}

export function MessagesPage({
  messages,
  phones,
  filterPhone,
  filterDir,
  filterType,
  search,
  onFilterChange,
  onRefresh,
  onToast,
}: MessagesProps) {
  const [composeOpen, setComposeOpen] = useState(false)
  const [to, setTo] = useState('')
  const [phoneId, setPhoneId] = useState('')
  const [subject, setSubject] = useState('')
  const [body, setBody] = useState('')
  const [files, setFiles] = useState<FileList | null>(null)
  const [sending, setSending] = useState(false)

  const selectedPhone = phones.find((p) => p.id === phoneId)
  // MMS are possible if the chosen phone (or, on auto, any phone) is allowed to send them.
  const mmsPossible = selectedPhone ? selectedPhone.mms_send_enabled !== false : phones.some((p) => p.mms_send_enabled !== false)
  const smsOnlyNote = selectedPhone
    ? `${selectedPhone.name} is set to SMS only — MMS can't be sent from it.`
    : 'All phones are set to SMS only — MMS can\'t be sent.'
  const phoneNameById = new Map(phones.map((p) => [p.id, `${p.name}${p.phone_number ? ` (${p.phone_number})` : ''}`]))

  const handleSend = async (e: FormEvent) => {
    e.preventDefault()
    setSending(true)
    try {
      const fd = new FormData()
      fd.set('to', to)
      if (phoneId) fd.set('phone_id', phoneId)
      if (mmsPossible && subject.trim()) fd.set('subject', subject.trim())
      fd.set('body', body)
      if (mmsPossible && files) {
        for (let i = 0; i < files.length; i++) {
          fd.append('attachments', files[i])
        }
      }
      await apiFetch('/api/ui/messages/send', {
        method: 'POST',
        body: fd,
      })
      setComposeOpen(false)
      setTo('')
      setSubject('')
      setBody('')
      setFiles(null)
      onRefresh()
      onToast(files && files.length > 0 ? 'MMS queued for delivery' : 'SMS queued for delivery')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to send message', true)
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>SMS &amp; MMS Messages</h1>
          <p className="muted">
            Real-time log of all incoming and outgoing SMS and MMS messages across your connected phones.
          </p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="btn btn-primary"
            disabled={phones.length === 0}
            onClick={() => setComposeOpen(true)}
          >
            <Send size={15} />
            Send SMS / MMS
          </button>
        </div>
      </div>

      <div className="toolbar">
        <div className="search">
          <Search size={15} />
          <input
            type="search"
            aria-label="Search messages"
            placeholder="Search number, subject, or text…"
            value={search}
            onChange={(e) => onFilterChange({ q: e.target.value })}
          />
        </div>
        <select
          aria-label="Filter by phone"
          value={filterPhone}
          onChange={(e) => onFilterChange({ phone: e.target.value })}
        >
          <option value="">All phones</option>
          {phones.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name} {p.phone_number ? `(${p.phone_number})` : ''}
            </option>
          ))}
        </select>
        <select
          aria-label="Filter by direction"
          value={filterDir}
          onChange={(e) => onFilterChange({ dir: e.target.value })}
        >
          <option value="">All directions</option>
          <option value="inbound">Inbound</option>
          <option value="outbound">Outbound</option>
        </select>
        <select
          aria-label="Filter by message type"
          value={filterType}
          onChange={(e) => onFilterChange({ type: e.target.value })}
        >
          <option value="">SMS &amp; MMS</option>
          <option value="sms">SMS only</option>
          <option value="mms">MMS only</option>
        </select>
      </div>

      <div className="card card-flush">
        {messages.length === 0 ? (
          <div className="empty">
            <strong>No messages match your filters</strong>
            <p className="muted small">Incoming and outgoing SMS/MMS appear here automatically in real time.</p>
          </div>
        ) : (
          <div className="table-wrapper" tabIndex={0} role="region" aria-label="SMS and MMS message history">
            <table className="table">
              <thead>
                <tr>
                  <th>Dir</th>
                  <th>Type</th>
                  <th>Phone</th>
                  <th>From → To</th>
                  <th>Message &amp; Media</th>
                  <th>Status</th>
                  <th>Timestamp</th>
                </tr>
              </thead>
              <tbody>
                {messages.map((m) => (
                  <tr key={m.id}>
                    <td data-label="Direction">
                      {m.direction === 'inbound' ? (
                        <span className="badge badge-accent">
                          <ArrowDownLeft size={13} /> In
                        </span>
                      ) : (
                        <span className="badge badge-neutral">
                          <ArrowUpRight size={13} /> Out
                        </span>
                      )}
                    </td>
                    <td data-label="Type">
                      <span className={m.type === 'mms' ? 'badge badge-violet' : 'badge badge-neutral'}>
                        {m.type.toUpperCase()}
                      </span>
                    </td>
                    <td data-label="Phone" className="small">
                      {phoneNameById.get(m.phone_id) || m.phone_id}
                    </td>
                    <td data-label="From → To" className="mono small">
                      <div>{m.from || '—'}</div>
                      <div className="muted">→ {m.to || '—'}</div>
                    </td>
                    <td data-label="Message" style={{ maxWidth: 420 }}>
                      {m.subject && <div className="strong small">{m.subject}</div>}
                      {m.body && <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{m.body}</div>}
                      {m.attachments && m.attachments.length > 0 && (
                        <div className="att-grid">
                          {m.attachments.map((att) => (
                            <a
                              key={att.id}
                              href={att.url}
                              target="_blank"
                              rel="noreferrer"
                              className="att-thumb"
                            >
                              {att.content_type.startsWith('image/') ? (
                                <img src={att.url} alt={att.filename} loading="lazy" />
                              ) : (
                                <Paperclip size={14} />
                              )}
                              <span>
                                {att.filename} ({formatBytes(att.size_bytes)})
                              </span>
                            </a>
                          ))}
                        </div>
                      )}
                      {m.error && <div className="text-error small">{m.error}</div>}
                    </td>
                    <td data-label="Status">
                      <span className={statusBadgeClass(m.status)}>{m.status}</span>
                    </td>
                    <td data-label="Timestamp" className="muted small nowrap">
                      {formatTime(m.created_at)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <Dialog open={composeOpen} title="Send SMS or MMS" onClose={() => setComposeOpen(false)}>
        <form onSubmit={handleSend}>
          <div className="modal-body">
            <div className="grid-2">
              <div className="field">
                <label className="field-label" htmlFor="send-to">
                  Recipient number
                </label>
                <input
                  id="send-to"
                  type="tel"
                  placeholder="+491701234567"
                  value={to}
                  onChange={(e) => setTo(e.target.value)}
                  required
                  autoFocus
                />
              </div>
              <div className="field">
                <label className="field-label" htmlFor="send-phone">
                  Send via phone
                </label>
                <select id="send-phone" value={phoneId} onChange={(e) => setPhoneId(e.target.value)}>
                  <option value="">Auto (first online phone)</option>
                  {phones.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.online ? '● ' : '○ '}
                      {p.name} {p.phone_number ? `(${p.phone_number})` : ''}
                      {p.mms_send_enabled === false ? ' · SMS only' : ''}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div className="field">
              <label className="field-label" htmlFor="send-body">
                Message text
              </label>
              <textarea
                id="send-body"
                rows={4}
                placeholder="Write your SMS or MMS text…"
                value={body}
                onChange={(e) => setBody(e.target.value)}
              />
            </div>

            {mmsPossible ? (
              <>
            <div className="grid-2">
              <div className="field">
                <label className="field-label" htmlFor="send-subject">
                  MMS Subject (optional)
                </label>
                <input
                  id="send-subject"
                  type="text"
                  placeholder="Switches message to MMS if set"
                  value={subject}
                  onChange={(e) => setSubject(e.target.value)}
                />
              </div>
              <div className="field">
                <label className="field-label" htmlFor="send-files">
                  MMS Attachments (optional)
                </label>
                <input
                  id="send-files"
                  type="file"
                  multiple
                  accept="image/*,audio/*,video/*,text/plain,application/pdf"
                  onChange={(e) => setFiles(e.target.files)}
                />
              </div>
            </div>
            <span className="field-hint">
              Attaching files or setting a subject sends an <strong>MMS</strong>; plain text sends a standard <strong>SMS</strong>.
            </span>
              </>
            ) : (
              <span className="field-hint">{smsOnlyNote}</span>
            )}
          </div>
          <div className="modal-foot">
            <button type="button" className="btn" onClick={() => setComposeOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={sending}>
              {sending ? 'Sending…' : mmsPossible && ((files && files.length > 0) || subject.trim()) ? 'Send MMS' : 'Send SMS'}
            </button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
