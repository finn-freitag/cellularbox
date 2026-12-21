import { ArrowDownLeft, ArrowUpRight, KeyRound, Paperclip, Smartphone, Webhook } from 'lucide-react'
import type { OverviewData } from '../api/types'
import type { NavTab } from '../components/Layout'
import { CodeBlock, formatTime, statusBadgeClass } from '../components/ui'

export function OverviewPage({
  data,
  onNavigate,
}: {
  data: OverviewData | null
  onNavigate: (t: NavTab) => void
}) {
  const origin = window.location.origin
  const sampleCurl = `curl -X POST ${origin}/api/v1/messages/send \\
  -H "Authorization: Bearer cb_key_YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"to": "+491701234567", "body": "Hello from CellularBox!"}'`

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Overview</h1>
          <p className="muted">
            Live status of your connected Android 6.0+ phones, SIM prepaid balances, and SMS/MMS traffic.
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn" onClick={() => onNavigate('phones')}>
            <Smartphone size={16} />
            Add Phone
          </button>
          <button type="button" className="btn btn-primary" onClick={() => onNavigate('messages')}>
            Send SMS / MMS
          </button>
        </div>
      </div>

      <div className="kpis">
        <div className="card kpi">
          <span className="muted small">Phones Online</span>
          <strong>
            {data ? `${data.phones_online} / ${data.phones_total}` : '—'}
          </strong>
          <span className="muted small">Connected via WebSocket</span>
        </div>
        <div className="card kpi">
          <span className="muted small">Inbound (24h)</span>
          <strong>{data ? data.inbound_24h : '—'}</strong>
          <span className="muted small">Received SMS &amp; MMS</span>
        </div>
        <div className="card kpi">
          <span className="muted small">Outbound (24h)</span>
          <strong>{data ? data.outbound_24h : '—'}</strong>
          <span className="muted small">{data ? `${data.mms_24h} MMS in 24h` : 'Sent messages'}</span>
        </div>
        <div className="card kpi">
          <span className="muted small">Integrations</span>
          <strong>{data ? `${data.api_keys_total} keys` : '—'}</strong>
          <span className="muted small">{data ? `${data.webhooks_total} webhooks` : ''}</span>
        </div>
      </div>

      <div className="grid-2">
        <div className="card">
          <div className="card-head">
            <h2>Connected Phones &amp; Prepaid Balance</h2>
            <button type="button" className="btn btn-sm" onClick={() => onNavigate('phones')}>
              Manage
            </button>
          </div>
          {!data || data.phones.length === 0 ? (
            <div className="empty">
              <div className="empty-icon">
                <Smartphone size={20} />
              </div>
              <strong>No phones paired yet</strong>
              <p className="muted small">
                Generate a Phone Access Token and enter it alongside <code>{origin}</code> in the CellularBox Android app.
              </p>
            </div>
          ) : (
            <div className="stack-sm">
              {data.phones.map((p) => (
                <div key={p.id} className="balance-box">
                  <div className="between wrap">
                    <div className="row gap-sm">
                      <span className={p.online ? 'badge badge-ok' : 'badge badge-neutral'}>
                        <span className="dot" />
                        {p.online ? 'Online' : 'Offline'}
                      </span>
                      <strong>{p.name}</strong>
                      <span className="mono muted small">{p.phone_number || 'Number pending'}</span>
                    </div>
                    <div className="row gap-sm">
                      {p.balance_low && <span className="badge badge-warn">Low balance</span>}
                      <strong className="num">
                        {p.balance_amount
                          ? `${p.balance_amount} ${p.balance_currency}`.trim()
                          : p.ussd_code
                            ? 'Balance pending'
                            : 'No USSD set'}
                      </strong>
                    </div>
                  </div>
                  <div className="between small muted wrap">
                    <span>
                      {[p.carrier, p.device_model, p.android_version && `Android ${p.android_version}`]
                        .filter(Boolean)
                        .join(' · ') || 'Waiting for first phone connection'}
                    </span>
                    {p.battery_pct >= 0 && <span>Battery {p.battery_pct}%</span>}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="card">
          <div className="card-head">
            <h2>Quick API Reference</h2>
            <div className="row gap-xs">
              <button type="button" className="btn btn-sm" onClick={() => onNavigate('apikeys')}>
                <KeyRound size={14} />
                API Keys
              </button>
              <button type="button" className="btn btn-sm" onClick={() => onNavigate('webhooks')}>
                <Webhook size={14} />
                Webhooks
              </button>
            </div>
          </div>
          <p className="muted small">
            Send SMS or MMS via <code>POST /api/v1/messages/send</code>, poll latest incoming messages via{' '}
            <code>GET /api/v1/messages/incoming</code>, or inspect <a href="/api/openapi.yaml" target="_blank" rel="noreferrer">openapi.yaml</a>.
          </p>
          <CodeBlock title="Send an SMS" code={sampleCurl} />
        </div>
      </div>

      <div className="card card-flush">
        <div className="card-head" style={{ padding: '1rem 1.2rem 0.6rem' }}>
          <h2 id="recent-msgs-heading">Recent Messages</h2>
          <button type="button" className="btn btn-sm" onClick={() => onNavigate('messages')}>
            View all
          </button>
        </div>
        {!data || data.recent_messages.length === 0 ? (
          <div className="empty">
            <p className="muted">No SMS or MMS messages sent or received yet.</p>
          </div>
        ) : (
          <div className="table-wrapper" tabIndex={0} role="region" aria-labelledby="recent-msgs-heading">
            <table className="table">
              <thead>
                <tr>
                  <th>Direction</th>
                  <th>Type</th>
                  <th>From / To</th>
                  <th>Content</th>
                  <th>Status</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {data.recent_messages.slice(0, 8).map((m) => (
                  <tr key={m.id}>
                    <td data-label="Direction">
                      {m.direction === 'inbound' ? (
                        <span className="badge badge-accent">
                          <ArrowDownLeft size={13} /> Inbound
                        </span>
                      ) : (
                        <span className="badge badge-neutral">
                          <ArrowUpRight size={13} /> Outbound
                        </span>
                      )}
                    </td>
                    <td data-label="Type">
                      <span className={m.type === 'mms' ? 'badge badge-violet' : 'badge badge-neutral'}>
                        {m.type.toUpperCase()}
                      </span>
                    </td>
                    <td data-label="From / To" className="mono small">
                      {m.direction === 'inbound' ? m.from : m.to}
                    </td>
                    <td data-label="Content">
                      {m.subject && <div className="strong small">{m.subject}</div>}
                      <div className="small">{m.body || <span className="muted">(media only)</span>}</div>
                      {m.attachments && m.attachments.length > 0 && (
                        <div className="muted small row gap-xs">
                          <Paperclip size={12} /> {m.attachments.length} attachment(s)
                        </div>
                      )}
                    </td>
                    <td data-label="Status">
                      <span className={statusBadgeClass(m.status)}>{m.status}</span>
                    </td>
                    <td data-label="Time" className="muted small nowrap">
                      {formatTime(m.created_at)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}
