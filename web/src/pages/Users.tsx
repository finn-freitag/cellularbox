import { useEffect, useState, type FormEvent } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { apiFetch, APIError } from '../api/client'
import type { User } from '../api/types'
import { Dialog } from '../components/Dialog'
import { formatTime } from '../components/ui'

export function UsersPage({
  currentUser,
  onToast,
}: {
  currentUser: User
  onToast: (msg: string, err?: boolean) => void
}) {
  const [users, setUsers] = useState<User[]>([])
  const [open, setOpen] = useState(false)
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState<'user' | 'admin'>('user')
  const [saving, setSaving] = useState(false)

  const load = async () => {
    try {
      const res = await apiFetch<{ users: User[] }>('/api/ui/admin/users')
      setUsers(res.users)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to load users', true)
    }
  }

  useEffect(() => {
    void load()
  }, [])

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      await apiFetch('/api/ui/admin/users', {
        method: 'POST',
        body: JSON.stringify({ email, name, password, role }),
      })
      setOpen(false)
      setEmail('')
      setName('')
      setPassword('')
      setRole('user')
      await load()
      onToast('Created user account')
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to create user', true)
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (u: User) => {
    if (!window.confirm(`Delete user "${u.email}" and all their phones, messages, and API keys?`)) return
    try {
      await apiFetch(`/api/ui/admin/users/${u.id}`, { method: 'DELETE' })
      await load()
      onToast(`Deleted ${u.email}`)
    } catch (err) {
      onToast(err instanceof APIError ? err.message : 'Failed to delete user', true)
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div className="page-head-text">
          <h1>Users</h1>
          <p className="muted">
            Manage dashboard user accounts. Each user manages their own isolated phones, messages, API keys, and webhooks.
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn btn-primary" onClick={() => setOpen(true)}>
            <Plus size={16} />
            Create User
          </button>
        </div>
      </div>

      <div className="card card-flush">
        <div className="table-wrapper" tabIndex={0} role="region" aria-label="User accounts">
          <table className="table">
            <thead>
              <tr>
                <th>Email</th>
                <th>Name</th>
                <th>Role</th>
                <th>Created</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {users.map((u) => (
                <tr key={u.id}>
                  <td data-label="Email" className="strong">
                    {u.email}
                  </td>
                  <td data-label="Name">{u.name || '—'}</td>
                  <td data-label="Role">
                    <span className={u.role === 'admin' ? 'badge badge-accent' : 'badge badge-neutral'}>
                      {u.role}
                    </span>
                  </td>
                  <td data-label="Created" className="small muted">
                    {formatTime(u.created_at)}
                  </td>
                  <td className="actions">
                    {u.id !== currentUser.id && (
                      <button
                        type="button"
                        className="icon-btn icon-danger"
                        aria-label={`Delete ${u.email}`}
                        onClick={() => handleDelete(u)}
                      >
                        <Trash2 size={15} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <Dialog open={open} title="Create User Account" onClose={() => setOpen(false)}>
        <form onSubmit={handleCreate}>
          <div className="modal-body">
            <div className="field">
              <label className="field-label" htmlFor="new-user-email">
                Email address
              </label>
              <input
                id="new-user-email"
                type="email"
                spellCheck={false}
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                required
                autoFocus
              />
            </div>
            <div className="field">
              <label className="field-label" htmlFor="new-user-name">
                Display name
              </label>
              <input id="new-user-name" type="text" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div className="field">
              <label className="field-label" htmlFor="new-user-pw">
                Initial password
              </label>
              <input
                id="new-user-pw"
                type="password"
                autoComplete="new-password"
                minLength={8}
                placeholder="At least 8 characters"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
            </div>
            <div className="field">
              <label className="field-label" htmlFor="new-user-role">
                Role
              </label>
              <select
                id="new-user-role"
                value={role}
                onChange={(e) => setRole(e.target.value as 'user' | 'admin')}
              >
                <option value="user">User</option>
                <option value="admin">Admin</option>
              </select>
            </div>
          </div>
          <div className="modal-foot">
            <button type="button" className="btn" onClick={() => setOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={saving}>
              {saving ? 'Creating…' : 'Create User'}
            </button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
