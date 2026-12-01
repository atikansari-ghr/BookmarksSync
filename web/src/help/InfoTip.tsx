import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { place, watchPosition, type Placement } from './overlay'
import { useHelp } from './HelpProvider'

const OPEN_EVENT = 'bookmarksync:tip-open'

/**
 * A short explanation behind an ⓘ button: shown on hover or keyboard focus, toggled by
 * a tap, closed with Escape or by moving away. It is non-modal and never traps focus.
 * Only one tip is open at a time. `article` adds a Learn more link to the full guide.
 */
export function InfoTip({ label, children, article }: { label: string; children: ReactNode; article?: string }) {
  const [open, setOpen] = useState(false)
  const [pinned, setPinned] = useState(false)
  const [pos, setPos] = useState<Placement | null>(null)
  const button = useRef<HTMLButtonElement>(null)
  const tip = useRef<HTMLDivElement>(null)
  const hideTimer = useRef(0)
  const id = useId()
  const { openArticle } = useHelp()

  const show = () => { window.clearTimeout(hideTimer.current); setOpen(true) }
  const hideSoon = () => { if (pinned) return; window.clearTimeout(hideTimer.current); hideTimer.current = window.setTimeout(() => setOpen(false), 120) }
  const close = () => { setOpen(false); setPinned(false) }

  useEffect(() => {
    if (!open) return
    window.dispatchEvent(new CustomEvent(OPEN_EVENT, { detail: id }))
    const other = (e: Event) => { if ((e as CustomEvent).detail !== id) close() }
    const outside = (e: PointerEvent) => {
      const t = e.target as Node
      if (!button.current?.contains(t) && !tip.current?.contains(t)) close()
    }
    window.addEventListener(OPEN_EVENT, other)
    document.addEventListener('pointerdown', outside)
    return () => { window.removeEventListener(OPEN_EVENT, other); document.removeEventListener('pointerdown', outside) }
  }, [open, id])

  useEffect(() => () => window.clearTimeout(hideTimer.current), [])

  useLayoutEffect(() => {
    if (!open || !button.current || !tip.current) return
    const anchor = button.current
    const box = tip.current
    return watchPosition(anchor, box, () => {
      if (!anchor.isConnected) { close(); return }
      setPos(place(anchor.getBoundingClientRect(), { width: box.offsetWidth || 280, height: box.offsetHeight || 80 }, { width: window.innerWidth, height: window.innerHeight }, 'top'))
    })
  }, [open])

  return (
    <>
      <button
        ref={button}
        type="button"
        className="info-tip"
        aria-label={`About ${label}`}
        aria-expanded={open}
        aria-describedby={open ? id : undefined}
        onMouseEnter={show}
        onMouseLeave={hideSoon}
        onFocus={show}
        onBlur={(e) => { if (!tip.current?.contains(e.relatedTarget as Node)) hideSoon() }}
        onClick={() => { if (open && pinned) close(); else { setPinned(true); show() } }}
        onKeyDown={(e) => { if (e.key === 'Escape' && open) { e.stopPropagation(); e.preventDefault(); close() } }}
      >
        <span aria-hidden="true">ⓘ</span>
      </button>
      {open && createPortal(
        <div
          ref={tip}
          id={id}
          role="tooltip"
          className={`info-tip-box side-${pos?.side ?? 'top'}`}
          style={{ top: pos?.top ?? -9999, left: pos?.left ?? -9999, maxWidth: Math.min(300, pos?.maxWidth ?? 300), maxHeight: pos?.maxHeight, ['--arrow' as string]: pos ? `${pos.arrow}px` : undefined }}
          onMouseEnter={show}
          onMouseLeave={hideSoon}
          onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); button.current?.focus() } }}
        >
          <div className="info-tip-text">{children}</div>
          {article && <button type="button" className="link-button" onClick={() => { close(); openArticle(article) }}>Learn more</button>}
        </div>,
        document.body,
      )}
    </>
  )
}
