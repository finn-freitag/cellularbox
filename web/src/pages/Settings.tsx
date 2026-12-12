import { useState, type FormEvent } from 'react'
import { apiFetch, APIError } from '../api/client'
import type { InstanceSettings, User } from '../api/types'

export function SettingsPage({
  user,
  settings,
  onSettingsChanged,
  onToast,
}: {
  user: User
  settings: InstanceSettings
  onSettingsChanged: (s: InstanceSettings) => void
  onToast: (msg: string, err?: boolean) => void
}) {
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [showPw, setShowPw] = useState(false)
  const [savingPw, setSavingPw] = useState(false)
  const [savingInst, setSavingInst] = useState(false)

  const handlePasswordChange = async (e: FormEvent) => {
    e.preventDefault()
    setSavingPw(true)
    try {
      await apiFetch('/api/ui/password', {
        method: 'POST',
        body: JSON.stringify({
          current_password: currentPassword,
          new_password: newPassword,
        }),
      })
      setCurrentPassword('')
      setNewPassword('')
      onToast('Password updated')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to update password', true)
    } finally {
      setSavingPw(false)
    }
  }

  const toggleRegistration = async (allow: boolean) => {
    setSavingInst(true)
    try {
      const res = await apiFetch<{ settings: InstanceSettings }>('/api/ui/admin/settings', {
        method: 'PUT',
        body: JSON.stringify({ allow_registration: allow }),
      })
      onSettingsChanged(res.settings)
      onToast(allow ? 'Public self-registration enabled' : 'Public self-registration disabled')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to update instance settings', true)
    } finally {
      setSavingInst(false)
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Settings</h1>
          <p className="muted">Account security and CellularBox instance configuration.</p>
        </div>
      </div>

      <div className="grid-2">
        <div className="card">
          <h2>Change Password</h2>
          <form className="stack" onSubmit={handlePasswordChange}>
            <input type="hidden" name="username" autoComplete="username" value={user.email} readOnly />
            <div className="field">
              <label className="field-label" htmlFor="cur-pw">
                Current password
              </label>
              <input
                id="cur-pw"
                type={showPw ? 'text' : 'password'}
                autoComplete="current-password"
                value={currentPassword}
                onChange={(e) => setCurrentPassword(e.target.value)}
                required
              />
            </div>
            <div className="field">
              <label className="field-label" htmlFor="new-pw">
                New password
              </label>
              <div className="pw-wrap">
                <input
                  id="new-pw"
                  type={showPw ? 'text' : 'password'}
                  autoComplete="new-password"
                  minLength={8}
                  placeholder="At least 8 characters"
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  required
                />
                <button
                  type="button"
                  className="pw-toggle"
                  onClick={() => setShowPw(!showPw)}
                >
                  {showPw ? 'Hide' : 'Show'}
                </button>
              </div>
            </div>
            <div>
              <button type="submit" className="btn btn-primary" disabled={savingPw}>
                {savingPw ? 'Updating…' : 'Update Password'}
              </button>
            </div>
          </form>
        </div>

        {user.role === 'admin' && (
          <div className="card">
            <h2>Instance Access Control</h2>
            <p className="muted small">
              Control whether visitors on the login screen can create their own accounts. Even when disabled, admins can always create accounts under <strong>Users</strong>.
            </p>
            <label className="row gap-sm">
              <input
                type="checkbox"
                checked={settings.allow_registration}
                disabled={savingInst}
                onChange={(e) => toggleRegistration(e.target.checked)}
              />
              <span className="strong">Allow public self-registration on login page</span>
            </label>
          </div>
        )}
      </div>
    </div>
  )
}
