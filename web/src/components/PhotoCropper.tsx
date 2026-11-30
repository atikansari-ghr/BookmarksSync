import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { ApiError, isCancelled, serverMessage } from '../api'
import { useApp } from '../context'

/** Accepted source formats. The browser decodes them; the server re-encodes the crop. */
export const PHOTO_TYPES = ['image/png', 'image/jpeg', 'image/webp']
/** Largest source file read in the browser. Only the cropped square is uploaded. */
export const PHOTO_SOURCE_LIMIT = 20 * 1024 * 1024
export const PHOTO_MIN_SIDE = 32
export const PHOTO_OUTPUT = 512
export const MAX_ZOOM = 5

/**
 * Crop state in viewport units: the round viewport is 1 x 1, `scale` is the size of
 * one source pixel, and (x, y) is the source image's top-left corner.
 */
export interface Crop { zoom: number; x: number; y: number }
export interface Size { width: number; height: number }

const baseScale = (img: Size) => 1 / Math.min(img.width, img.height)
const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/** Keeps the image covering the whole viewport, so the circle never shows a gap. */
export function constrain(img: Size, c: Crop): Crop {
  const zoom = clamp(c.zoom, 1, MAX_ZOOM)
  const s = baseScale(img) * zoom
  return { zoom, x: clamp(c.x, 1 - img.width * s, 0), y: clamp(c.y, 1 - img.height * s, 0) }
}

/** The initial crop: the image fills the circle and is centred. */
export function centred(img: Size): Crop {
  const s = baseScale(img)
  return { zoom: 1, x: (1 - img.width * s) / 2, y: (1 - img.height * s) / 2 }
}

/** Changes zoom while keeping the source point under (fx, fy) (viewport units) fixed. */
export function zoomAt(img: Size, c: Crop, zoom: number, fx = 0.5, fy = 0.5): Crop {
  const next = clamp(zoom, 1, MAX_ZOOM)
  const s = baseScale(img) * c.zoom
  const s2 = baseScale(img) * next
  const px = (fx - c.x) / s
  const py = (fy - c.y) / s
  return constrain(img, { zoom: next, x: fx - px * s2, y: fy - py * s2 })
}

/** The square of source pixels inside the viewport. */
export function sourceRect(img: Size, c: Crop) {
  const s = baseScale(img) * c.zoom
  return { sx: -c.x / s, sy: -c.y / s, size: 1 / s }
}

/** Renders the selected square to a PNG of at most PHOTO_OUTPUT pixels. */
export async function renderCrop(image: HTMLImageElement, c: Crop): Promise<Blob> {
  const img = { width: image.naturalWidth, height: image.naturalHeight }
  const { sx, sy, size } = sourceRect(img, c)
  const out = Math.round(clamp(size, 64, PHOTO_OUTPUT))
  const canvas = document.createElement('canvas')
  canvas.width = out
  canvas.height = out
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('canvas unavailable')
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(image, sx, sy, size, size, 0, 0, out, out)
  return new Promise((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('encode failed'))), 'image/png'))
}

/** Explains why a chosen file cannot be used, or returns null. */
export function photoFileProblem(file: File): string | null {
  if (!PHOTO_TYPES.includes(file.type)) return 'Choose a PNG, JPEG or WebP image.'
  if (file.size > PHOTO_SOURCE_LIMIT) return 'Choose an image smaller than 20 MB.'
  return null
}

interface Props {
  src: string
  label: string
  /** Receives the loaded image and the current crop whenever either changes. */
  onChange: (image: HTMLImageElement | null, crop: Crop | null) => void
  onError: (message: string) => void
}

/**
 * Round crop preview. Drag (mouse, touch or pen) to position, pinch, scroll or use the
 * zoom controls to zoom, and arrow keys / + and - from the keyboard.
 */
export function PhotoCropper({ src, label, onChange, onError }: Props) {
  const id = useId()
  const frame = useRef<HTMLDivElement>(null)
  const imgRef = useRef<HTMLImageElement>(null)
  const [img, setImg] = useState<Size | null>(null)
  const [crop, setCrop] = useState<Crop | null>(null)
  const [view, setView] = useState(280)
  const pointers = useRef(new Map<number, { x: number; y: number }>())
  const pinch = useRef<{ dist: number; zoom: number } | null>(null)

  useLayoutEffect(() => {
    const el = frame.current
    if (!el) return
    const measure = () => { if (el.clientWidth > 0) setView(el.clientWidth) }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  useEffect(() => { onChange(img && imgRef.current, crop) }, [img, crop, onChange])

  const update = useCallback((fn: (img: Size, c: Crop) => Crop) => {
    setCrop((c) => (img && c ? fn(img, c) : c))
  }, [img])

  // Wheel zoom needs a non-passive listener so the page does not scroll instead.
  useEffect(() => {
    const el = frame.current
    if (!el) return
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      const fx = r.width ? (e.clientX - r.left) / r.width : 0.5
      const fy = r.height ? (e.clientY - r.top) / r.height : 0.5
      update((i, c) => zoomAt(i, c, c.zoom * Math.exp(-e.deltaY * 0.0015), fx, fy))
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => el.removeEventListener('wheel', wheel)
  }, [update])

  function loaded() {
    const el = imgRef.current
    if (!el) return
    const size = { width: el.naturalWidth, height: el.naturalHeight }
    if (size.width < PHOTO_MIN_SIDE || size.height < PHOTO_MIN_SIDE) {
      onError(`The image is too small. Choose one at least ${PHOTO_MIN_SIDE} pixels wide and tall.`)
      return
    }
    setImg(size)
    setCrop(centred(size))
  }

  function down(e: PointerEvent<HTMLDivElement>) {
    if (!img) return
    e.currentTarget.setPointerCapture?.(e.pointerId)
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()]
      pinch.current = { dist: Math.hypot(a.x - b.x, a.y - b.y) || 1, zoom: crop?.zoom ?? 1 }
    }
  }

  function move(e: PointerEvent<HTMLDivElement>) {
    const prev = pointers.current.get(e.pointerId)
    if (!prev) return
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.current.size >= 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()]
      const r = e.currentTarget.getBoundingClientRect()
      const fx = r.width ? ((a.x + b.x) / 2 - r.left) / r.width : 0.5
      const fy = r.height ? ((a.y + b.y) / 2 - r.top) / r.height : 0.5
      const target = pinch.current.zoom * (Math.hypot(a.x - b.x, a.y - b.y) / pinch.current.dist)
      update((i, c) => zoomAt(i, c, target, fx, fy))
      return
    }
    const dx = (e.clientX - prev.x) / view
    const dy = (e.clientY - prev.y) / view
    update((i, c) => constrain(i, { ...c, x: c.x + dx, y: c.y + dy }))
  }

  function up(e: PointerEvent<HTMLDivElement>) {
    pointers.current.delete(e.pointerId)
    if (pointers.current.size < 2) pinch.current = null
  }

  function key(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.shiftKey ? 0.1 : 0.02
    const moves: Record<string, [number, number]> = { ArrowLeft: [step, 0], ArrowRight: [-step, 0], ArrowUp: [0, step], ArrowDown: [0, -step] }
    if (moves[e.key]) {
      e.preventDefault()
      const [dx, dy] = moves[e.key]
      update((i, c) => constrain(i, { ...c, x: c.x + dx, y: c.y + dy }))
    } else if (e.key === '+' || e.key === '=') {
      e.preventDefault(); update((i, c) => zoomAt(i, c, c.zoom * 1.15))
    } else if (e.key === '-' || e.key === '_') {
      e.preventDefault(); update((i, c) => zoomAt(i, c, c.zoom / 1.15))
    }
  }

  const s = img && crop ? baseScale(img) * crop.zoom : 0
  const style = (px: number) => img && crop ? {
    width: `${img.width * s * px}px`, height: `${img.height * s * px}px`,
    transform: `translate(${crop.x * px}px, ${crop.y * px}px)`,
  } : { visibility: 'hidden' as const }

  return (
    <div className="photo-cropper">
      <div
        ref={frame}
        className="photo-crop-frame"
        role="group"
        tabIndex={0}
        aria-label={`${label}. Drag to position, scroll or pinch to zoom. Arrow keys move, plus and minus zoom.`}
        aria-describedby={`${id}-hint`}
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={up}
        onKeyDown={key}
      >
        <img ref={imgRef} src={src} alt="" draggable={false} onLoad={loaded} onError={() => onError('This image could not be opened. Choose a PNG, JPEG or WebP file.')} style={style(view)} />
        <span className="photo-crop-mask" aria-hidden="true" />
      </div>
      <div className="photo-crop-side">
        <div className="photo-crop-previews" aria-hidden="true">
          {[72, 40].map((px) => (
            <span key={px} className="photo-crop-preview" style={{ width: px, height: px }}>
              <img src={src} alt="" draggable={false} style={style(px)} />
            </span>
          ))}
        </div>
        <div className="photo-zoom">
          <button type="button" className="btn ghost small" aria-label="Zoom out" disabled={!crop || crop.zoom <= 1} onClick={() => update((i, c) => zoomAt(i, c, c.zoom / 1.25))}>−</button>
          <input type="range" aria-label="Zoom" min={1} max={MAX_ZOOM} step={0.01} value={crop?.zoom ?? 1} disabled={!crop}
            onChange={(e) => { const z = Number(e.target.value); update((i, c) => zoomAt(i, c, z)) }} />
          <button type="button" className="btn ghost small" aria-label="Zoom in" disabled={!crop || crop.zoom >= MAX_ZOOM} onClick={() => update((i, c) => zoomAt(i, c, c.zoom * 1.25))}>+</button>
        </div>
        <button type="button" className="btn ghost small" disabled={!crop} onClick={() => img && setCrop(centred(img))}>Reset</button>
        <p id={`${id}-hint`} className="muted small">Drag the photo to position it inside the circle. Everything outside the circle is hidden.</p>
      </div>
    </div>
  )
}

/** Choose an image, position it in the round crop, and upload only the cropped square. */
export function PhotoUploadStep({ userId, label, onCancel, onSaved }: { userId: number; label: string; onCancel: () => void; onSaved: () => void }) {
  const { client } = useApp()
  const input = useRef<HTMLInputElement>(null)
  const hint = useId()
  const [src, setSrc] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const current = useRef<{ image: HTMLImageElement | null; crop: Crop | null }>({ image: null, crop: null })
  const [ready, setReady] = useState(false)

  useEffect(() => () => { if (src) URL.revokeObjectURL(src) }, [src])
  useEffect(() => { input.current?.focus() }, [])

  const changed = useCallback((image: HTMLImageElement | null, crop: Crop | null) => {
    current.current = { image, crop }
    setReady(Boolean(image && crop))
  }, [])

  function choose(file: File | undefined) {
    setError('')
    if (!file) return
    const problem = photoFileProblem(file)
    if (problem) { setError(problem); return }
    setReady(false)
    setSrc(URL.createObjectURL(file))
  }

  async function save() {
    const { image, crop } = current.current
    if (!image || !crop) return
    setBusy(true); setError('')
    try {
      const blob = await renderCrop(image, crop)
      const form = new FormData()
      form.append('photo', blob, 'photo.png')
      await client.uploadForm(`/api/v1/admin/users/${userId}/photo`, form, 'PUT')
      onSaved()
    } catch (e) {
      if (!isCancelled(e)) setError(e instanceof ApiError ? serverMessage(e, 'The photo could not be saved.') : 'The photo could not be prepared in this browser. Try another image.')
    } finally { setBusy(false) }
  }

  return (
    <div className="stack compact">
      <div className="field">
        <label htmlFor={`${hint}-file`}>{src ? 'Choose a different image' : 'Choose an image'}</label>
        <input ref={input} id={`${hint}-file`} type="file" accept={PHOTO_TYPES.join(',')} aria-describedby={hint} onChange={(e) => { choose(e.target.files?.[0]); e.target.value = '' }} />
        <small id={hint} className="muted">PNG, JPEG or WebP. Only the part inside the circle is saved, at up to 512 × 512 pixels, with location and camera data removed.</small>
      </div>
      {src && <PhotoCropper key={src} src={src} label={label} onChange={changed} onError={(m) => { setError(m); setSrc(null) }} />}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="actions">
        <button type="button" className="btn ghost" onClick={onCancel}>Back</button>
        <button type="button" className="btn primary" disabled={!ready || busy} onClick={() => void save()}>{busy ? 'Saving…' : 'Save photo'}</button>
      </div>
    </div>
  )
}
