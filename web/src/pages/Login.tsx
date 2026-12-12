import { useState, type FormEvent } from 'react'
import { apiFetch, APIError } from '../api/client'
import type { UIStatus, User } from '../api/types'
import { Logo } from '../components/Logo'

interface LoginProps {
  status: UIStatus
  onAuth: (u: User) => void
}

export function LoginPage({ status, onAuth }: LoginProps) {
  const [mode, setMode] = useState<'setup' | 'login' | 'register'>(
    status.setup_required ? 'setup' : 'login',
  )
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [showPw, setShowPw] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const endpoint =
        mode === 'setup'
          ? '/api/ui/setup'
          : mode === 'register'
            ? '/api/ui/register'
            : '/api/ui/login'
      const body = mode === 'login' ? { email, password } : { email, name, password }
      const res = await apiFetch<{ user: User }>(endpoint, {
        method: 'POST',
        body: JSON.stringify(body),
      })
      onAuth(res.user)
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Authentication failed')
    } finally {
      setBusy(false)
    }
  }

  const isNewAccount = mode === 'setup' || mode === 'register'

  return (
    <div className="login-wrap">
      <div className="card login-card">
        <div className="login-brand">
          <Logo size={36} />
          <div>
            <h1>CellularBox</h1>
            <p className="muted small">Self-hosted Android SMS, MMS &amp; USSD gateway</p>
          </div>
        </div>

        {mode === 'setup' && (
          <div className="alert alert-info">
            Create the initial administrator account for this CellularBox instance.
          </div>
        )}

        {error && (
          <div className="alert alert-error" role="alert">
            {error}
          </div>
        )}

        <form className="stack" onSubmit={handleSubmit}>
          <div className="field">
            <label className="field-label" htmlFor="auth-email">
              Email address
            </label>
            <input
              id="auth-email"
              name="email"
              type="email"
              spellCheck={false}
              autoComplete="username"
              enterKeyHint="next"
              placeholder="you@example.com"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              required
              autoFocus
            />
          </div>

          {isNewAccount && (
            <div className="field">
              <label className="field-label" htmlFor="auth-name">
                Display name
              </label>
              <input
                id="auth-name"
                name="name"
                type="text"
                autoComplete="name"
                enterKeyHint="next"
                placeholder="Finn"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
          )}

          <div className="field">
            <label className="field-label" htmlFor="auth-password">
              Password
            </label>
            <div className="pw-wrap">
              <input
                id="auth-password"
                name="password"
                type={showPw ? 'text' : 'password'}
                autoComplete={isNewAccount ? 'new-password' : 'current-password'}
                enterKeyHint="done"
                minLength={8}
                placeholder={isNewAccount ? 'At least 8 characters' : 'Your password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
              <button
                type="button"
                className="pw-toggle"
                aria-label={showPw ? 'Hide password' : 'Show password'}
                onClick={() => setShowPw(!showPw)}
              >
                {showPw ? 'Hide' : 'Show'}
              </button>
            </div>
          </div>

          <button type="submit" className="btn btn-primary btn-block" disabled={busy}>
            {busy
              ? 'Please wait…'
              : mode === 'setup'
                ? 'Create Admin Account'
                : mode === 'register'
                  ? 'Create Account'
                  : 'Sign In'}
          </button>
        </form>

        {!status.setup_required && status.allow_registration && (
          <div className="between small muted">
            {mode === 'login' ? (
              <>
                <span>Need an account?</span>
                <button type="button" className="btn btn-sm" onClick={() => { setError(''); setMode('register') }}>
                  Create account
                </button>
              </>
            ) : (
              <>
                <span>Already have an account?</span>
                <button type="button" className="btn btn-sm" onClick={() => { setError(''); setMode('login') }}>
                  Sign in
                </button>
              </>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
