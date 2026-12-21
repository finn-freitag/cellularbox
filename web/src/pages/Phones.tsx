import { useState, type FormEvent } from 'react'
import {
  Battery,
  BellRing,
  Coins,
  HeartPulse,
  KeyRound,
  Plus,
  RefreshCw,
  ScrollText,
  Send,
  Settings2,
  Signal,
  Smartphone,
  Trash2,
} from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { Phone } from '../api/types'
import { Dialog } from '../components/Dialog'
import { PhoneLogDialog } from '../components/PhoneLogDialog'
import { CopyField, formatTime } from '../components/ui'

interface PhonesProps {
  phones: Phone[]
  onRefresh: () => void
  onToast: (msg: string, err?: boolean) => void
}

export function PhonesPage({ phones, onRefresh, onToast }: PhonesProps) {
  const [createOpen, setCreateOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [newUssd, setNewUssd] = useState('*100#')
  const [creating, setCreating] = useState(false)

  const [issuedToken, setIssuedToken] = useState<{ name: string; token: string } | null>(null)
  const [editPhone, setEditPhone] = useState<Phone | null>(null)
  const [logPhone, setLogPhone] = useState<Phone | null>(null)
  const [ussdLoadingId, setUssdLoadingId] = useState<string | null>(null)
  const [keepaliveSendingId, setKeepaliveSendingId] = useState<string | null>(null)

  // Edit form state
  const [eName, setEName] = useState('')
  const [eNumberOverride, setENumberOverride] = useState('')
  const [eUssdCode, setEUssdCode] = useState('')
  const [eUssdRegex, setEUssdRegex] = useState('')
  const [eUssdInterval, setEUssdInterval] = useState(0)
  const [eKaEnabled, setEKaEnabled] = useState(false)
  const [eKaDays, setEKaDays] = useState(180)
  const [eKaTo, setEKaTo] = useState('')
  const [eKaBody, setEKaBody] = useState('CellularBox SIM life-sign')
  const [eKaReset, setEKaReset] = useState(true)
  const [eMmsEnabled, setEMmsEnabled] = useState(true)
  const [eAlertEnabled, setEAlertEnabled] = useState(false)
  const [eAlertThreshold, setEAlertThreshold] = useState('')
  const [eAlertTo, setEAlertTo] = useState('')
  const [savingEdit, setSavingEdit] = useState(false)

  const openEdit = (p: Phone) => {
    setEditPhone(p)
    setEName(p.name)
    setENumberOverride(p.number_override)
    setEUssdCode(p.ussd_code)
    setEUssdRegex(p.ussd_regex)
    setEUssdInterval(p.ussd_interval_min)
    setEKaEnabled(p.keepalive_enabled)
    setEKaDays(p.keepalive_interval_days || 180)
    setEKaTo(p.keepalive_to)
    setEKaBody(p.keepalive_body || 'CellularBox SIM life-sign')
    setEKaReset(p.keepalive_reset_on_activity)
    setEMmsEnabled(p.mms_send_enabled !== false)
    setEAlertEnabled(p.balance_alert_threshold !== '')
    setEAlertThreshold(p.balance_alert_threshold || '5')
    setEAlertTo(p.balance_alert_to)
  }

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault()
    setCreating(true)
    try {
      const res = await apiFetch<{ phone: Phone; token: string }>('/api/ui/phones', {
        method: 'POST',
        body: JSON.stringify({ name: newName || 'Android Phone', ussd_code: newUssd }),
      })
      setCreateOpen(false)
      setNewName('')
      setIssuedToken({ name: res.phone.name, token: res.token })
      onRefresh()
      onToast(`Created phone token for ${res.phone.name}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to create phone token', true)
    } finally {
      setCreating(false)
    }
  }

  const handleSaveEdit = async (e: FormEvent) => {
    e.preventDefault()
    if (!editPhone) return
    setSavingEdit(true)
    try {
      await apiFetch(`/api/ui/phones/${editPhone.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: eName,
          number_override: eNumberOverride,
          ussd_code: eUssdCode,
          ussd_regex: eUssdRegex,
          ussd_interval_min: Number(eUssdInterval) || 0,
          keepalive_enabled: eKaEnabled,
          keepalive_interval_days: Number(eKaDays) || 180,
          keepalive_to: eKaTo,
          keepalive_body: eKaBody,
          keepalive_reset_on_activity: eKaReset,
          mms_send_enabled: eMmsEnabled,
          balance_alert_threshold: eAlertEnabled ? eAlertThreshold : '',
          balance_alert_to: eAlertTo,
        }),
      })
      setEditPhone(null)
      onRefresh()
      onToast('Saved phone settings')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to update phone', true)
    } finally {
      setSavingEdit(false)
    }
  }

  const handleRotateToken = async (p: Phone) => {
    if (!window.confirm(`Rotate access token for "${p.name}"? The phone will need the new token to reconnect.`)) {
      return
    }
    try {
      const res = await apiFetch<{ token: string }>(`/api/ui/phones/${p.id}/rotate-token`, { method: 'POST' })
      setIssuedToken({ name: p.name, token: res.token })
      onRefresh()
      onToast('Rotated phone access token')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to rotate token', true)
    }
  }

  const handleDelete = async (p: Phone) => {
    if (!window.confirm(`Remove phone "${p.name}" and all its stored messages?`)) return
    try {
      await apiFetch(`/api/ui/phones/${p.id}`, { method: 'DELETE' })
      onRefresh()
      onToast(`Removed ${p.name}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to delete phone', true)
    }
  }

  const handleTriggerUssd = async (p: Phone) => {
    if (!p.ussd_code) {
      openEdit(p)
      onToast('Configure your carrier USSD balance code (e.g. *100#) first', true)
      return
    }
    setUssdLoadingId(p.id)
    try {
      const res = await apiFetch<{ result: { raw: string; amount: string; currency: string; error?: string } }>(
        `/api/ui/phones/${p.id}/ussd`,
        { method: 'POST', body: JSON.stringify({}) },
      )
      onRefresh()
      if (res.result.error) {
        onToast(`USSD error: ${res.result.error}`, true)
      } else {
        onToast(
          res.result.amount
            ? `Balance updated: ${res.result.amount} ${res.result.currency}`.trim()
            : `USSD response received`,
        )
      }
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'USSD check failed', true)
    } finally {
      setUssdLoadingId(null)
    }
  }

  const handleTriggerKeepalive = async (p: Phone) => {
    if (!p.keepalive_to) {
      openEdit(p)
      onToast('Set a life-sign SMS recipient phone number first', true)
      return
    }
    setKeepaliveSendingId(p.id)
    try {
      await apiFetch(`/api/ui/phones/${p.id}/keepalive`, { method: 'POST' })
      onRefresh()
      onToast(`Life-sign SMS dispatched to ${p.keepalive_to}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to send life-sign SMS', true)
    } finally {
      setKeepaliveSendingId(null)
    }
  }

  const formatKeepaliveInterval = (days: number) => {
    if (days === 180) return 'Every 6 months (180d)'
    if (days === 90) return 'Every 3 months (90d)'
    if (days === 30) return 'Every month (30d)'
    if (days === 270) return 'Every 9 months (270d)'
    if (days === 365) return 'Every year (365d)'
    return `Every ${days} days`
  }

  const dashboardUrl = window.location.origin

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Phones &amp; SIM Balance</h1>
          <p className="muted">
            Generate unlimited Phone Access Tokens, pair Android 6.0+ phones, and monitor SIM prepaid balance via USSD.
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn btn-primary" onClick={() => setCreateOpen(true)}>
            <Plus size={16} />
            New Phone Token
          </button>
        </div>
      </div>

      {phones.length === 0 ? (
        <div className="card empty">
          <div className="empty-icon">
            <Smartphone size={22} />
          </div>
          <h2>No Phone Access Tokens yet</h2>
          <p className="muted" style={{ maxWidth: 460 }}>
            Create a Phone Access Token, install the CellularBox app on any Android 6.0+ device, and enter the dashboard URL + token.
          </p>
          <button type="button" className="btn btn-primary" onClick={() => setCreateOpen(true)}>
            <Plus size={16} />
            Generate First Phone Token
          </button>
        </div>
      ) : (
        <div className="grid-cards">
          {phones.map((p) => (
            <div key={p.id} className="card">
              <div className="between wrap">
                <div className="row gap-sm">
                  <span className={p.online ? 'badge badge-ok' : 'badge badge-neutral'}>
                    <span className="dot" />
                    {p.online ? 'Online' : 'Offline'}
                  </span>
                  <h2>{p.name}</h2>
                  {p.mms_send_enabled === false && (
                    <span className="badge badge-neutral" title="This phone only sends SMS; MMS are rejected">
                      SMS only
                    </span>
                  )}
                </div>
                <div className="row gap-xs">
                  <button
                    type="button"
                    className="icon-btn"
                    title="Activity log"
                    aria-label="Activity log"
                    onClick={() => setLogPhone(p)}
                  >
                    <ScrollText size={16} />
                  </button>
                  <button
                    type="button"
                    className="icon-btn"
                    title="Phone & USSD settings"
                    aria-label="Phone and USSD settings"
                    onClick={() => openEdit(p)}
                  >
                    <Settings2 size={16} />
                  </button>
                  <button
                    type="button"
                    className="icon-btn"
                    title="Rotate access token"
                    aria-label="Rotate access token"
                    onClick={() => handleRotateToken(p)}
                  >
                    <KeyRound size={16} />
                  </button>
                  <button
                    type="button"
                    className="icon-btn icon-danger"
                    title="Delete phone"
                    aria-label="Delete phone"
                    onClick={() => handleDelete(p)}
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
              </div>

              <div className="stack-sm small">
                <div className="between">
                  <span className="muted">Phone Number</span>
                  <span className="mono strong">{p.phone_number || 'Waiting for phone…'}</span>
                </div>
                <div className="between">
                  <span className="muted">Carrier / SIM</span>
                  <span>
                    {p.carrier || '—'} {p.sim_slot > 0 ? `(SIM ${p.sim_slot + 1})` : ''}
                  </span>
                </div>
                <div className="between">
                  <span className="muted">Device</span>
                  <span>
                    {[p.device_model, p.android_version && `Android ${p.android_version}`].filter(Boolean).join(' · ') || 'Not connected yet'}
                  </span>
                </div>
                <div className="between">
                  <span className="muted">Telemetry</span>
                  <span className="row gap-sm">
                    {p.battery_pct >= 0 && (
                      <span className="row gap-xs">
                        <Battery size={14} /> {p.battery_pct}%
                      </span>
                    )}
                    {p.signal_dbm !== 0 && (
                      <span className="row gap-xs">
                        <Signal size={14} /> {p.signal_dbm} dBm
                      </span>
                    )}
                    {p.battery_pct < 0 && p.signal_dbm === 0 && '—'}
                  </span>
                </div>
                <div className="between">
                  <span className="muted">Token / Last seen</span>
                  <span className="mono muted">
                    {p.token_prefix}… · {formatTime(p.last_seen_at)}
                  </span>
                </div>
              </div>

              <div className="balance-box">
                <div className="between">
                  <span className="row gap-xs muted small strong">
                    <Coins size={14} /> SIM Prepaid Balance {p.ussd_code ? `(${p.ussd_code})` : ''}
                    {p.balance_low && <span className="badge badge-warn">Low balance</span>}
                  </span>
                  <button
                    type="button"
                    className="btn btn-sm"
                    disabled={!p.online || ussdLoadingId === p.id}
                    onClick={() => handleTriggerUssd(p)}
                  >
                    <RefreshCw size={13} />
                    {ussdLoadingId === p.id ? 'Checking…' : 'Check USSD'}
                  </button>
                </div>
                <div className="balance-value">
                  {p.balance_amount
                    ? `${p.balance_amount} ${p.balance_currency}`.trim()
                    : p.ussd_code
                      ? 'Not queried yet'
                      : 'USSD code not configured'}
                </div>
                {p.balance_raw && (
                  <div className="muted small" style={{ whiteSpace: 'pre-wrap' }}>
                    {p.balance_raw}
                  </div>
                )}
                {p.last_ussd_error && <div className="text-error small">{p.last_ussd_error}</div>}
                {p.balance_updated_at && (
                  <div className="muted small">Updated {formatTime(p.balance_updated_at)}</div>
                )}
                {p.balance_alert_threshold && (
                  <div className="muted small">
                    Alert below {`${p.balance_alert_threshold} ${p.balance_currency}`.trim()}
                    {p.balance_alert_sent_at && ` · triggered ${formatTime(p.balance_alert_sent_at)}`}
                    {p.ussd_interval_min === 0 && ' · only checked manually (USSD auto-refresh is off)'}
                  </div>
                )}
              </div>

              <div className="balance-box">
                <div className="between wrap">
                  <span className="row gap-xs muted small strong">
                    <HeartPulse size={14} /> SIM Life-Sign SMS
                  </span>
                  <div className="row gap-xs">
                    {p.keepalive_enabled ? (
                      <span className="badge badge-accent">
                        {formatKeepaliveInterval(p.keepalive_interval_days)}
                      </span>
                    ) : (
                      <span className="badge badge-neutral">Off</span>
                    )}
                    {p.keepalive_enabled && p.keepalive_to && (
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={!p.online || keepaliveSendingId === p.id}
                        onClick={() => handleTriggerKeepalive(p)}
                      >
                        <Send size={12} />
                        {keepaliveSendingId === p.id ? 'Sending…' : 'Send Now'}
                      </button>
                    )}
                  </div>
                </div>
                {p.keepalive_enabled ? (
                  <div className="stack-sm small">
                    <div className="between">
                      <span className="muted">Recipient</span>
                      <span className="mono">{p.keepalive_to}</span>
                    </div>
                    <div className="between">
                      <span className="muted">Next scheduled</span>
                      <span className="strong">
                        {p.keepalive_pending_msg_id ? 'Sending now…' : formatTime(p.keepalive_next_at)}
                      </span>
                    </div>
                    {p.keepalive_last_sent_at && (
                      <div className="between">
                        <span className="muted">Last life-sign sent</span>
                        <span className="muted">{formatTime(p.keepalive_last_sent_at)}</span>
                      </div>
                    )}
                    {p.last_keepalive_error && (
                      <div className="text-error small">Last attempt failed: {p.last_keepalive_error} (retrying automatically)</div>
                    )}
                  </div>
                ) : (
                  <div className="between small muted">
                    <span>Prevents carrier SIM deactivation due to inactivity.</span>
                    <button type="button" className="btn btn-sm" onClick={() => openEdit(p)}>
                      Configure
                    </button>
                  </div>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      <PhoneLogDialog phone={logPhone} onClose={() => setLogPhone(null)} onToast={onToast} />

      {/* Create Phone Token Dialog */}
      <Dialog open={createOpen} title="Generate Phone Access Token" onClose={() => setCreateOpen(false)}>
        <form onSubmit={handleCreate}>
          <div className="modal-body">
            <div className="field">
              <label className="field-label" htmlFor="phone-name">
                Phone label
              </label>
              <input
                id="phone-name"
                type="text"
                placeholder="e.g. Old Nexus 5X (Prepaid SIM)"
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                required
                autoFocus
              />
            </div>
            <div className="field">
              <label className="field-label" htmlFor="phone-ussd">
                Prepaid balance USSD code (optional)
              </label>
              <input
                id="phone-ussd"
                type="text"
                placeholder="*100# or *101#"
                value={newUssd}
                onChange={(e) => setNewUssd(e.target.value)}
              />
              <span className="field-hint">
                Common codes: Telekom / Vodafone / Congstar <code>*100#</code>, O2 / Aldi Talk <code>*101#</code>. You can change this anytime.
              </span>
            </div>
          </div>
          <div className="modal-foot">
            <button type="button" className="btn" onClick={() => setCreateOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={creating}>
              {creating ? 'Generating…' : 'Generate Token'}
            </button>
          </div>
        </form>
      </Dialog>

      {/* One-time Issued Token Dialog */}
      <Dialog
        open={issuedToken !== null}
        title="Pair Your Android Phone"
        closedBy="closerequest"
        onClose={() => setIssuedToken(null)}
      >
        {issuedToken && (
          <>
            <div className="modal-body">
              <div className="alert alert-ok">
                Enter these two values into the <strong>CellularBox</strong> Android app on <strong>{issuedToken.name}</strong>. The token is shown only once.
              </div>
              <div className="field">
                <span className="field-label">1. Dashboard URL</span>
                <CopyField value={dashboardUrl} label="Dashboard URL" />
              </div>
              <div className="field">
                <span className="field-label">2. Phone Access Token</span>
                <CopyField value={issuedToken.token} label="Phone Access Token" />
              </div>
            </div>
            <div className="modal-foot">
              <button type="button" className="btn btn-primary" onClick={() => setIssuedToken(null)}>
                Done
              </button>
            </div>
          </>
        )}
      </Dialog>

      {/* Edit Phone, USSD & Life-Sign Settings Dialog */}
      <Dialog open={editPhone !== null} wide title="Phone, USSD & Life-Sign Settings" onClose={() => setEditPhone(null)}>
        {editPhone && (
          <form onSubmit={handleSaveEdit}>
            <div className="modal-body">
              <div className="grid-2">
                <div className="field">
                  <label className="field-label" htmlFor="edit-phone-name">
                    Phone label
                  </label>
                  <input
                    id="edit-phone-name"
                    type="text"
                    value={eName}
                    onChange={(e) => setEName(e.target.value)}
                    required
                  />
                </div>
                <div className="field">
                  <label className="field-label" htmlFor="edit-phone-override">
                    Phone number override (optional)
                  </label>
                  <input
                    id="edit-phone-override"
                    type="tel"
                    placeholder={editPhone.reported_number || '+4915123456789'}
                    value={eNumberOverride}
                    onChange={(e) => setENumberOverride(e.target.value)}
                  />
                  <span className="field-hint">
                    SIM reported: <code>{editPhone.reported_number || 'none'}</code>.
                  </span>
                </div>
              </div>

              <label className="row gap-sm small">
                <input type="checkbox" checked={eMmsEnabled} onChange={(e) => setEMmsEnabled(e.target.checked)} />
                <span>
                  This phone can send MMS. Turn off for phones that can only send SMS: MMS to this phone are then
                  rejected in the dashboard and the API, and MMS still waiting for it are marked failed. Receiving MMS is
                  not affected.
                </span>
              </label>

              <div className="grid-2">
                <div className="field">
                  <label className="field-label" htmlFor="edit-ussd-code">
                    Prepaid USSD code
                  </label>
                  <input
                    id="edit-ussd-code"
                    type="text"
                    placeholder="*100#"
                    value={eUssdCode}
                    onChange={(e) => setEUssdCode(e.target.value)}
                  />
                </div>
                <div className="field">
                  <label className="field-label" htmlFor="edit-ussd-interval">
                    USSD auto-refresh (minutes)
                  </label>
                  <input
                    id="edit-ussd-interval"
                    type="number"
                    min={0}
                    max={10080}
                    value={eUssdInterval}
                    onChange={(e) => setEUssdInterval(Number(e.target.value))}
                  />
                  <span className="field-hint">0 = manual only (e.g. 360 = every 6h).</span>
                </div>
              </div>
              <div className="field">
                <label className="field-label" htmlFor="edit-ussd-regex">
                  Custom USSD balance parser regex (optional)
                </label>
                <input
                  id="edit-ussd-regex"
                  type="text"
                  className="mono"
                  placeholder="Leave empty for automatic EUR/USD/CHF/GBP detection"
                  value={eUssdRegex}
                  onChange={(e) => setEUssdRegex(e.target.value)}
                />
                <span className="field-hint">
                  Optional Go regex with capture groups <code>$1</code> (amount) and <code>$2</code> (currency), e.g.{' '}
                  <code>Guthaben:\s*([0-9.,]+)\s*(EUR)</code>.
                </span>
              </div>

              <div className="balance-box">
                <div className="between">
                  <span className="row gap-xs strong">
                    <BellRing size={15} /> Low-Balance Alert
                  </span>
                  <label className="row gap-xs small">
                    <input
                      type="checkbox"
                      checked={eAlertEnabled}
                      onChange={(e) => {
                        setEAlertEnabled(e.target.checked)
                        // The alert depends on regular balance checks, so switch on a daily one.
                        if (e.target.checked && !eUssdInterval) setEUssdInterval(1440)
                      }}
                    />
                    <span className="strong">Enable</span>
                  </label>
                </div>
                <p className="muted small">
                  Notifies you once when the prepaid balance falls below an amount, and again only after it has recovered.
                  Webhooks subscribed to <code>balance.low</code> are triggered too.
                </p>

                {eAlertEnabled && (
                  <div className="stack-sm">
                    <div className="grid-2">
                      <div className="field">
                        <label className="field-label" htmlFor="edit-alert-threshold">
                          Alert below {editPhone.balance_currency && `(${editPhone.balance_currency})`}
                        </label>
                        <input
                          id="edit-alert-threshold"
                          type="text"
                          inputMode="decimal"
                          pattern="\d{1,6}([.,]\d{1,2})?"
                          title="Amount such as 5 or 2.50"
                          value={eAlertThreshold}
                          onChange={(e) => setEAlertThreshold(e.target.value)}
                          required
                        />
                      </div>
                      <div className="field">
                        <label className="field-label" htmlFor="edit-alert-to">
                          Send alert SMS to (optional)
                        </label>
                        <input
                          id="edit-alert-to"
                          type="tel"
                          placeholder="+491701234567"
                          value={eAlertTo}
                          onChange={(e) => setEAlertTo(e.target.value)}
                        />
                        <span className="field-hint">
                          Sent from this SIM, so keep the amount high enough to pay for one SMS.
                        </span>
                      </div>
                    </div>
                    {!eUssdInterval && (
                      <div className="alert alert-error">
                        USSD auto-refresh is off, so the balance is only compared when you check it manually.
                      </div>
                    )}
                    {!eUssdCode.trim() && (
                      <div className="alert alert-error">Set a prepaid USSD code above, otherwise the balance is unknown.</div>
                    )}
                  </div>
                )}
              </div>

              <div className="balance-box">
                <div className="between">
                  <span className="row gap-xs strong">
                    <HeartPulse size={15} /> Scheduled SIM Life-Sign SMS (Anti-Deactivation)
                  </span>
                  <label className="row gap-xs small">
                    <input
                      type="checkbox"
                      checked={eKaEnabled}
                      onChange={(e) => setEKaEnabled(e.target.checked)}
                    />
                    <span className="strong">Enable</span>
                  </label>
                </div>
                <p className="muted small">
                  Automatically sends a periodic outbound SMS from this SIM so your carrier does not deactivate it for inactivity.
                </p>

                {eKaEnabled && (
                  <div className="stack-sm">
                    <div className="grid-2">
                      <div className="field">
                        <label className="field-label" htmlFor="edit-ka-to">
                          Recipient phone number
                        </label>
                        <input
                          id="edit-ka-to"
                          type="tel"
                          placeholder="+491701234567"
                          value={eKaTo}
                          onChange={(e) => setEKaTo(e.target.value)}
                          required={eKaEnabled}
                        />
                      </div>
                      <div className="field">
                        <label className="field-label" htmlFor="edit-ka-days">
                          Interval (days)
                        </label>
                        <div className="row gap-xs">
                          <input
                            id="edit-ka-days"
                            type="number"
                            min={1}
                            max={3650}
                            value={eKaDays}
                            onChange={(e) => setEKaDays(Number(e.target.value))}
                            required={eKaEnabled}
                          />
                          <button
                            type="button"
                            className="btn btn-sm"
                            title="Every 6 months (180 days)"
                            onClick={() => setEKaDays(180)}
                          >
                            6 mo
                          </button>
                          <button
                            type="button"
                            className="btn btn-sm"
                            title="Every 3 months (90 days)"
                            onClick={() => setEKaDays(90)}
                          >
                            3 mo
                          </button>
                        </div>
                        <span className="field-hint">Default: 180 days (6 months).</span>
                      </div>
                    </div>

                    <div className="field">
                      <label className="field-label" htmlFor="edit-ka-body">
                        Life-sign SMS message text
                      </label>
                      <input
                        id="edit-ka-body"
                        type="text"
                        placeholder="CellularBox SIM life-sign"
                        value={eKaBody}
                        onChange={(e) => setEKaBody(e.target.value)}
                      />
                      <span className="field-hint">
                        Optional placeholders: <code>{'{name}'}</code>, <code>{'{phone}'}</code>, <code>{'{date}'}</code>.
                      </span>
                    </div>

                    <label className="row gap-sm small">
                      <input
                        type="checkbox"
                        checked={eKaReset}
                        onChange={(e) => setEKaReset(e.target.checked)}
                      />
                      <span>Reset timer automatically whenever a regular outgoing SMS/MMS is sent from this phone (only send if idle)</span>
                    </label>
                  </div>
                )}
              </div>
            </div>
            <div className="modal-foot">
              <button type="button" className="btn" onClick={() => setEditPhone(null)}>
                Cancel
              </button>
              <button type="submit" className="btn btn-primary" disabled={savingEdit}>
                {savingEdit ? 'Saving…' : 'Save Settings'}
              </button>
            </div>
          </form>
        )}
      </Dialog>
    </div>
  )
}
