import { useEffect, useState } from 'react'

/**
 * A bookmark's cached site icon, or a letter badge when the server has none. The icon is
 * decorative (the title is the accessible name), so both forms are hidden from assistive
 * technology. The query string only varies the browser cache key when the site changes.
 */
export function SiteIcon({ src, url }: { src?: string; url: string }) {
  const host = hostOf(url)
  const [failed, setFailed] = useState(false)
  useEffect(() => { setFailed(false) }, [src, host])
  if (!src || failed || !host) {
    return <span className="bm-icon fallback" aria-hidden="true" data-testid="site-icon-fallback">{(host.replace(/^www\./, '')[0] ?? '•').toUpperCase()}</span>
  }
  const sep = src.includes('?') ? '&' : '?'
  return <img className="bm-icon" src={`${src}${sep}h=${encodeURIComponent(host)}`} alt="" aria-hidden="true" width={20} height={20} loading="lazy" decoding="async" onError={() => setFailed(true)} />
}

function hostOf(url: string): string {
  try {
    const u = new URL(url)
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.host.toLowerCase() : ''
  } catch {
    return ''
  }
}
