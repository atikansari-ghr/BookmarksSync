import { useEffect, useState } from 'react'
import { viewCache } from '../viewCache'

// Icons the server did not have, remembered for this session so a warm return or a
// folder switch does not repeat the same 404s and queue them ahead of bookmark
// requests. Entries expire (the background worker may fetch the icon later) and are
// forgotten with the rest of the session's cache.
const MISS_TTL_MS = 10 * 60_000
const misses = new Map<string, { at: number; generation: number }>()
function knownMissing(key: string) {
  const m = misses.get(key)
  if (!m) return false
  if (m.generation !== viewCache.generation || Date.now() - m.at > MISS_TTL_MS) {
    misses.delete(key)
    return false
  }
  return true
}
function rememberMissing(key: string) {
  if (misses.size > 5000) misses.clear()
  misses.set(key, { at: Date.now(), generation: viewCache.generation })
}

/**
 * A bookmark's cached site icon, or a letter badge when the server has none. The icon is
 * decorative (the title is the accessible name), so both forms are hidden from assistive
 * technology. The query string only varies the browser cache key when the site changes.
 */
export function SiteIcon({ src, url }: { src?: string; url: string }) {
  const host = hostOf(url)
  const key = src ? `${src}|${host}` : ''
  const [failed, setFailed] = useState(() => knownMissing(key))
  useEffect(() => { setFailed(knownMissing(key)) }, [key])
  if (!src || failed || !host) {
    return <span className="bm-icon fallback" aria-hidden="true" data-testid="site-icon-fallback">{(host.replace(/^www\./, '')[0] ?? '•').toUpperCase()}</span>
  }
  const sep = src.includes('?') ? '&' : '?'
  return <img className="bm-icon" src={`${src}${sep}h=${encodeURIComponent(host)}`} alt="" aria-hidden="true" width={20} height={20} loading="lazy" decoding="async" onError={() => { rememberMissing(key); setFailed(true) }} />
}

function hostOf(url: string): string {
  try {
    const u = new URL(url)
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.host.toLowerCase() : ''
  } catch {
    return ''
  }
}
