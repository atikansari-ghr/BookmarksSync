import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { isVisible, modalOpen, place, watchPosition, type Placement } from './overlay'
import { tourById, type TourStep } from './tours'

/** How long a step waits for its target to render before skipping or explaining. */
export const TARGET_WAIT_MS = 3000

function findTarget(step: TourStep): HTMLElement | null {
  const el = document.querySelector(`[data-tour="${step.target}"]`)
  return isVisible(el) ? el : null
}

/**
 * Runs one walkthrough as a non-modal step card next to a highlighted control.
 * It only points: it never clicks, types or submits. It ends on Escape, Skip, Done, a
 * route change away from its screen, or when a modal dialog (a confirmation or a
 * password prompt) opens, and never competes with those dialogs.
 */
export function TourRunner({ tourId, path, onEnd }: { tourId: string; path: string; onEnd: (message?: string) => void }) {
  const tour = tourById(tourId)!
  const [index, setIndex] = useState(0)
  const [direction, setDirection] = useState<1 | -1>(1)
  const [target, setTarget] = useState<HTMLElement | null>(null)
  const [missing, setMissing] = useState(false)
  const [pos, setPos] = useState<Placement | null>(null)
  const [ring, setRing] = useState<DOMRect | null>(null)
  const card = useRef<HTMLDivElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const titleId = useId()
  const endRef = useRef(onEnd)
  endRef.current = onEnd
  const arrived = useRef(false)
  const step = tour.steps[index]

  // Leaving the walkthrough's screen ends it (after the first arrival there).
  useEffect(() => {
    if (path === tour.route) arrived.current = true
    else if (arrived.current) endRef.current('Walkthrough closed because you left the page.')
  }, [path, tour.route])

  // A modal dialog (confirmation, password prompt) takes over: end the walkthrough.
  useEffect(() => {
    const check = () => { if (modalOpen()) endRef.current('Walkthrough closed so you can finish in the dialog. Replay it from Help & Guides.') }
    const mo = new MutationObserver(check)
    mo.observe(document.body, { childList: true, subtree: true })
    return () => mo.disconnect()
  }, [])

  // Escape closes.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !modalOpen()) { e.preventDefault(); endRef.current() } }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // Wait a bounded time for this step's target.
  useEffect(() => {
    if (path !== tour.route) return
    setTarget(null)
    setMissing(false)
    setPos(null)
    let done = false
    const found = () => {
      const el = findTarget(step)
      if (!el || done) return false
      done = true
      el.scrollIntoView?.({ block: 'center', inline: 'nearest' })
      setTarget(el)
      return true
    }
    if (found()) return
    const mo = new MutationObserver(() => { if (found()) mo.disconnect() })
    mo.observe(document.body, { childList: true, subtree: true, attributes: true })
    const timer = window.setTimeout(() => {
      if (done) return
      done = true
      mo.disconnect()
      if (step.optional) {
        const next = index + direction
        if (next < 0) setIndex(0)
        else if (next >= tour.steps.length) endRef.current()
        else setIndex(next)
      } else setMissing(true)
    }, TARGET_WAIT_MS)
    return () => { done = true; mo.disconnect(); window.clearTimeout(timer) }
  }, [index, path, step, tour, direction])

  // Keep the card and highlight attached to the target.
  useLayoutEffect(() => {
    if (!card.current) return
    const box = card.current
    const update = () => {
      const vp = { width: window.innerWidth, height: window.innerHeight }
      const size = { width: box.offsetWidth || 320, height: box.offsetHeight || 160 }
      if (target && target.isConnected) {
        const r = target.getBoundingClientRect()
        setRing(r)
        setPos(place(r, size, vp, 'bottom'))
      } else {
        setRing(null)
        setPos({ top: Math.max(8, (vp.height - size.height) / 2), left: Math.max(8, (vp.width - size.width) / 2), side: 'bottom', arrow: -1, maxWidth: vp.width - 16, maxHeight: vp.height - 16 })
      }
    }
    if (!target) { update(); return }
    return watchPosition(target, box, update)
  }, [target, missing, index])

  // Move focus to the step for keyboard and screen reader users (without trapping it).
  useEffect(() => { if (target || missing) heading.current?.focus() }, [target, missing, index])

  if (path !== tour.route && !arrived.current) return null
  const last = index === tour.steps.length - 1
  const go = (d: 1 | -1) => { setDirection(d); setIndex((i) => Math.min(tour.steps.length - 1, Math.max(0, i + d))) }
  const waiting = !target && !missing

  return createPortal(
    <>
      {ring && <div className="tour-ring" aria-hidden="true" style={{ top: ring.top - 4, left: ring.left - 4, width: ring.width + 8, height: ring.height + 8 }} />}
      <div
        ref={card}
        className={`tour-card side-${pos?.side ?? 'bottom'}`}
        role="dialog"
        aria-modal="false"
        aria-labelledby={titleId}
        style={{ top: pos?.top ?? -9999, left: pos?.left ?? -9999, maxWidth: Math.min(360, pos?.maxWidth ?? 360), maxHeight: pos?.maxHeight, visibility: waiting ? 'hidden' : 'visible', ['--arrow' as string]: pos && pos.arrow >= 0 ? `${pos.arrow}px` : undefined }}
        data-testid="tour-card"
      >
        <p className="tour-progress">{tour.title} · Step {index + 1} of {tour.steps.length}</p>
        <h2 id={titleId} ref={heading} tabIndex={-1}>{step.title}</h2>
        <div className="tour-body">
          {missing
            ? <p>This part of the screen isn't showing right now. It may need other permissions or some data first. You can skip this step.</p>
            : <p>{step.body}</p>}
        </div>
        <div className="tour-actions">
          <button type="button" className="btn ghost small" onClick={() => endRef.current()}>Skip tour</button>
          <span className="tour-nav">
            <button type="button" className="btn outline small" disabled={index === 0} onClick={() => go(-1)}>Back</button>
            {last
              ? <button type="button" className="btn primary small" onClick={() => endRef.current('Walkthrough finished. Replay it any time from Help & Guides.')}>Done</button>
              : <button type="button" className="btn primary small" onClick={() => go(1)}>Next</button>}
          </span>
        </div>
        <button type="button" className="tour-close" aria-label="Close walkthrough" onClick={() => endRef.current()}>×</button>
      </div>
    </>,
    document.body,
  )
}
