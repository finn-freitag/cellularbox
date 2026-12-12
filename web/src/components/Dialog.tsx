import { useEffect, useId, useRef, type ReactNode } from 'react'
import { X } from 'lucide-react'

interface DialogProps {
  open: boolean
  title: string
  onClose: () => void
  wide?: boolean
  closedBy?: 'any' | 'closerequest'
  children: ReactNode
}

/**
 * Accessible native modal <dialog> following Modern Web Guidance:
 * - Uses showModal() on non-VDOM-mutated dialog open state
 * - No redundant role="dialog" or aria-modal
 * - Named via aria-labelledby pointing to level-1 heading inside the dialog
 * - Supports closedby="any" with pointerdown+pointerup bounds fallback
 */
export function Dialog({ open, title, onClose, wide = false, closedBy = 'any', children }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (open && !el.open) {
      el.showModal()
    } else if (!open && el.open) {
      el.close()
    }
  }, [open])

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const handleClose = () => {
      el.returnValue = ''
      onClose()
    }
    el.addEventListener('close', handleClose)

    // Fallback light-dismiss where native dialog.closedBy is not yet supported (e.g. Safari)
    let cleanupFallback: (() => void) | undefined
    if (closedBy === 'any' && !('closedBy' in HTMLDialogElement.prototype)) {
      let pressedOutside = false
      const isOutside = (e: PointerEvent) => {
        const r = el.getBoundingClientRect()
        return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
      }
      const onDown = (e: PointerEvent) => {
        pressedOutside = isOutside(e)
      }
      const onUp = (e: PointerEvent) => {
        if (pressedOutside && isOutside(e)) {
          el.close()
        }
      }
      el.addEventListener('pointerdown', onDown)
      el.addEventListener('pointerup', onUp)
      cleanupFallback = () => {
        el.removeEventListener('pointerdown', onDown)
        el.removeEventListener('pointerup', onUp)
      }
    }

    return () => {
      el.removeEventListener('close', handleClose)
      cleanupFallback?.()
    }
  }, [onClose, closedBy])

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      className={wide ? 'modal modal-wide' : 'modal'}
      {...({ closedby: closedBy } as Record<string, string>)}
    >
      <div className="modal-head">
        <h1 id={titleId}>{title}</h1>
        <button type="button" className="icon-btn" aria-label="Close dialog" onClick={() => ref.current?.close()}>
          <X size={18} />
        </button>
      </div>
      {open ? children : null}
    </dialog>
  )
}
