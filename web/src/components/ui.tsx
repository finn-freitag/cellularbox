import { useState } from 'react'
import { Check, Copy } from 'lucide-react'

export interface ToastItem {
  id: number
  text: string
  error?: boolean
}

export function CopyField({ value, label }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch {
      // ignore
    }
  }
  return (
    <div className="copy-field">
      <input type="text" readOnly value={value} aria-label={label || 'Copyable value'} onFocus={(e) => e.target.select()} />
      <button type="button" className="btn btn-sm" onClick={copy}>
        {copied ? <Check size={15} /> : <Copy size={15} />}
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  )
}

export function CodeBlock({ title, code }: { title: string; code: string }) {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch {
      // ignore
    }
  }
  return (
    <div className="codeblock">
      <div className="codeblock-head">
        <span>{title}</span>
        <button type="button" className="icon-btn" aria-label="Copy snippet" onClick={copy}>
          {copied ? <Check size={15} /> : <Copy size={15} />}
        </button>
      </div>
      <pre>
        <code>{code}</code>
      </pre>
    </div>
  )
}

export function formatTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

export function statusBadgeClass(status: string): string {
  switch (status) {
    case 'sent':
    case 'delivered':
    case 'received':
      return 'badge badge-ok'
    case 'failed':
      return 'badge badge-error'
    case 'dispatched':
      return 'badge badge-info'
    default:
      return 'badge badge-warn'
  }
}
