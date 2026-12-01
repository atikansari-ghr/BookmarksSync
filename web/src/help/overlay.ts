/**
 * Placement for tooltips, help popovers and walkthrough steps (spec section 10).
 *
 * Layering (see the z-index scale in refine.css): tooltips and popovers use
 * --z-popover (60), the walkthrough uses --z-tour (70), and modal dialogs sit above
 * both at --z-modal (100). Overlays render into document.body with position: fixed, so
 * no overflow ancestor clips them, and they are re-placed on resize, scroll (any
 * scrolling ancestor), zoom and layout changes.
 */
export type Side = 'top' | 'bottom' | 'left' | 'right'

export interface Placement {
  top: number
  left: number
  side: Side
  /** Arrow offset along the box edge, in px from the box's start. */
  arrow: number
  maxWidth: number
  maxHeight: number
}

export const MARGIN = 8
const GAP = 10

export interface Size { width: number; height: number }
export interface Viewport { width: number; height: number }
export interface Rect { top: number; left: number; width: number; height: number }

const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v))

/**
 * Places a box of `size` next to `anchor` inside `vp`. It tries `prefer`, flips to
 * the opposite side when that side lacks room, then the best remaining side, and
 * shifts along the edge to stay at least MARGIN inside the viewport. The box never
 * covers the anchor when any side has room.
 */
export function place(anchor: Rect, size: Size, vp: Viewport, prefer: Side = 'bottom'): Placement {
  const room: Record<Side, number> = {
    top: anchor.top - GAP - MARGIN,
    bottom: vp.height - (anchor.top + anchor.height) - GAP - MARGIN,
    left: anchor.left - GAP - MARGIN,
    right: vp.width - (anchor.left + anchor.width) - GAP - MARGIN,
  }
  const need = (s: Side) => (s === 'top' || s === 'bottom' ? size.height : size.width)
  const opposite: Record<Side, Side> = { top: 'bottom', bottom: 'top', left: 'right', right: 'left' }
  const order: Side[] = [prefer, opposite[prefer], ...(['bottom', 'top', 'right', 'left'] as Side[]).filter((s) => s !== prefer && s !== opposite[prefer])]
  let side = order.find((s) => room[s] >= need(s))
  if (!side) side = order.reduce((best, s) => (room[s] > room[best] ? s : best), order[0])

  const maxWidth = Math.max(120, vp.width - 2 * MARGIN)
  const vertical = side === 'top' || side === 'bottom'
  const maxHeight = Math.max(80, vertical ? room[side] : vp.height - 2 * MARGIN)
  const w = Math.min(size.width, maxWidth)
  const h = Math.min(size.height, maxHeight)
  const cx = anchor.left + anchor.width / 2
  const cy = anchor.top + anchor.height / 2
  let top: number
  let left: number
  if (vertical) {
    left = clamp(cx - w / 2, MARGIN, vp.width - MARGIN - w)
    top = side === 'bottom' ? anchor.top + anchor.height + GAP : anchor.top - GAP - h
  } else {
    top = clamp(cy - h / 2, MARGIN, vp.height - MARGIN - h)
    left = side === 'right' ? anchor.left + anchor.width + GAP : anchor.left - GAP - w
  }
  top = clamp(top, MARGIN, Math.max(MARGIN, vp.height - MARGIN - h))
  left = clamp(left, MARGIN, Math.max(MARGIN, vp.width - MARGIN - w))
  const arrow = vertical ? clamp(cx - left, 12, w - 12) : clamp(cy - top, 12, h - 12)
  return { top, left, side, arrow, maxWidth, maxHeight }
}

/** True when the element is rendered and at least partly inside the viewport. */
export function isVisible(el: Element | null): el is HTMLElement {
  if (!el || !(el instanceof HTMLElement) || !el.isConnected) return false
  const r = el.getBoundingClientRect()
  if (r.width === 0 && r.height === 0) return false
  const style = window.getComputedStyle(el)
  return style.visibility !== 'hidden' && style.display !== 'none'
}

/**
 * Calls `update` whenever the anchor may have moved: resize, any scroll (capturing,
 * so scrolling containers count), visual-viewport zoom and element size changes.
 */
export function watchPosition(anchor: Element, box: Element | null, update: () => void): () => void {
  let frame = 0
  const schedule = () => {
    if (frame) return
    frame = requestAnimationFrame(() => { frame = 0; update() })
  }
  window.addEventListener('resize', schedule)
  window.addEventListener('scroll', schedule, true)
  window.visualViewport?.addEventListener('resize', schedule)
  let ro: ResizeObserver | null = null
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(schedule)
    ro.observe(anchor)
    if (box) ro.observe(box)
    ro.observe(document.body)
  }
  update()
  return () => {
    if (frame) cancelAnimationFrame(frame)
    window.removeEventListener('resize', schedule)
    window.removeEventListener('scroll', schedule, true)
    window.visualViewport?.removeEventListener('resize', schedule)
    ro?.disconnect()
  }
}

/** True while a modal dialog other than `except` is open. */
export function modalOpen(except?: Element | null): boolean {
  return Array.from(document.querySelectorAll('[role="dialog"][aria-modal="true"]')).some((d) => d !== except && !except?.contains(d))
}
