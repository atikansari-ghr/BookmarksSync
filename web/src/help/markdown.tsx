import { Fragment, type ReactNode } from 'react'

/**
 * A renderer for the small Markdown subset the bundled guides use (docs/guides/README.md).
 * It builds React elements directly: no HTML string is ever parsed or injected, so a
 * guide cannot carry markup, scripts or event handlers. Links go only to other guides,
 * app paths or https pages; images only to the guide's own bundled screenshots.
 */

export type Block =
  | { kind: 'heading'; level: 1 | 2 | 3; text: string; id: string }
  | { kind: 'para'; text: string }
  | { kind: 'list'; ordered: boolean; items: string[] }
  | { kind: 'code'; text: string }
  | { kind: 'callout'; tone: 'note' | 'warning'; text: string }
  | { kind: 'image'; alt: string; src: string; caption: string }

export function slugify(text: string): string {
  return text.toLowerCase().replace(/[`*]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'section'
}

export function parseMarkdown(src: string): Block[] {
  const lines = src.replace(/\r\n/g, '\n').split('\n')
  const blocks: Block[] = []
  const used = new Map<string, number>()
  const uniqueId = (text: string) => {
    const base = slugify(text)
    const n = used.get(base) ?? 0
    used.set(base, n + 1)
    return n === 0 ? base : `${base}-${n + 1}`
  }
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    const t = line.trim()
    if (t === '') { i++; continue }
    if (t.startsWith('```')) {
      const body: string[] = []
      i++
      while (i < lines.length && !lines[i].trim().startsWith('```')) body.push(lines[i++])
      i++
      blocks.push({ kind: 'code', text: body.join('\n') })
      continue
    }
    const h = /^(#{1,3})\s+(.*)$/.exec(t)
    if (h) {
      const text = h[2].trim()
      blocks.push({ kind: 'heading', level: h[1].length as 1 | 2 | 3, text, id: uniqueId(text) })
      i++
      continue
    }
    const img = /^!\[([^\]]*)\]\(([^)\s]+)\)$/.exec(t)
    if (img) {
      // An italic line right after an image is its caption.
      let caption = ''
      const next = lines[i + 1]?.trim() ?? ''
      const cap = /^_(.+)_$/.exec(next)
      if (cap) { caption = cap[1]; i++ }
      blocks.push({ kind: 'image', alt: img[1], src: img[2], caption })
      i++
      continue
    }
    if (t.startsWith('>')) {
      const body: string[] = []
      while (i < lines.length && lines[i].trim().startsWith('>')) body.push(lines[i++].trim().replace(/^>\s?/, ''))
      let text = body.join(' ')
      let tone: 'note' | 'warning' = 'note'
      const m = /^\*\*(Note|Warning):\*\*\s*/i.exec(text)
      if (m) { tone = m[1].toLowerCase() === 'warning' ? 'warning' : 'note'; text = text.slice(m[0].length) }
      blocks.push({ kind: 'callout', tone, text })
      continue
    }
    const bullet = /^[-*]\s+/
    const number = /^\d+\.\s+/
    if (bullet.test(t) || number.test(t)) {
      const ordered = number.test(t)
      const marker = ordered ? number : bullet
      const items: string[] = []
      while (i < lines.length) {
        const cur = lines[i]
        const ct = cur.trim()
        if (marker.test(ct) && !/^\s{2,}/.test(cur)) { items.push(ct.replace(marker, '')); i++; continue }
        // Indented continuation lines (including nested bullets) join the current item.
        if (ct !== '' && /^\s{2,}/.test(cur) && items.length > 0) { items[items.length - 1] += '\n' + ct; i++; continue }
        break
      }
      blocks.push({ kind: 'list', ordered, items })
      continue
    }
    const para: string[] = []
    while (i < lines.length) {
      const pt = lines[i].trim()
      if (pt === '' || /^(#{1,3}\s|```|>|[-*]\s|\d+\.\s|!\[)/.test(pt)) break
      para.push(pt)
      i++
    }
    blocks.push({ kind: 'para', text: para.join(' ') })
  }
  return blocks
}

export interface RenderOptions {
  /** Opens another guide ("user/slug"). */
  onGuide: (id: string) => void
  /** Opens an app page. */
  onNavigate: (path: string) => void
  /** Resolves "images/x.png" to a URL, or null when not allowed. */
  imageUrl: (src: string) => string | null
  /** Shows a screenshot full size. */
  onExpand?: (src: string, alt: string) => void
}

const INLINE = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)\s]+\))/g

export function renderInline(text: string, opts: RenderOptions): ReactNode[] {
  const out: ReactNode[] = []
  let last = 0
  let key = 0
  for (const m of text.matchAll(INLINE)) {
    const at = m.index ?? 0
    if (at > last) out.push(text.slice(last, at))
    const tok = m[0]
    if (tok.startsWith('**')) out.push(<strong key={key++}>{tok.slice(2, -2)}</strong>)
    else if (tok.startsWith('`')) out.push(<code key={key++}>{tok.slice(1, -1)}</code>)
    else {
      const lm = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(tok)!
      out.push(<GuideLink key={key++} label={lm[1]} target={lm[2]} opts={opts} />)
    }
    last = at + tok.length
  }
  if (last < text.length) out.push(text.slice(last))
  return out
}

function GuideLink({ label, target, opts }: { label: string; target: string; opts: RenderOptions }) {
  if (/^(user|admin)\/[a-z0-9-]+$/.test(target)) {
    return <a href={`/help?article=${target}`} onClick={(e) => { if (plain(e)) { e.preventDefault(); opts.onGuide(target) } }}>{label}</a>
  }
  if (/^\/[a-z0-9/-]*(\?[a-z0-9=&-]*)?$/.test(target)) {
    return <a href={target} onClick={(e) => { if (plain(e)) { e.preventDefault(); opts.onNavigate(target) } }}>{label}</a>
  }
  if (/^https:\/\/[^\s"'<>]+$/.test(target)) return <a href={target} target="_blank" rel="noopener noreferrer">{label}</a>
  return <>{label}</>
}

const plain = (e: React.MouseEvent) => !(e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0)

function ListItem({ text, opts }: { text: string; opts: RenderOptions }) {
  const [first, ...rest] = text.split('\n')
  const nested = rest.filter((r) => /^[-*]\s+/.test(r)).map((r) => r.replace(/^[-*]\s+/, ''))
  const more = rest.filter((r) => !/^[-*]\s+/.test(r))
  return (
    <li>
      {renderInline([first, ...more].join(' '), opts)}
      {nested.length > 0 && <ul>{nested.map((n, i) => <li key={i}>{renderInline(n, opts)}</li>)}</ul>}
    </li>
  )
}

/** Renders the article body. The H1 is skipped: the page shows the title itself. */
export function Markdown({ blocks, opts }: { blocks: Block[]; opts: RenderOptions }) {
  return (
    <>
      {blocks.map((b, i) => {
        switch (b.kind) {
          case 'heading':
            if (b.level === 1) return null
            return b.level === 2 ? <h2 key={i} id={b.id}>{renderInline(b.text, opts)}</h2> : <h3 key={i} id={b.id}>{renderInline(b.text, opts)}</h3>
          case 'para':
            return <p key={i}>{renderInline(b.text, opts)}</p>
          case 'list':
            return b.ordered
              ? <ol key={i}>{b.items.map((t, j) => <ListItem key={j} text={t} opts={opts} />)}</ol>
              : <ul key={i}>{b.items.map((t, j) => <ListItem key={j} text={t} opts={opts} />)}</ul>
          case 'code':
            return <pre key={i} className="guide-code"><code>{b.text}</code></pre>
          case 'callout':
            return (
              <div key={i} className={`guide-callout ${b.tone}`} role="note">
                <strong>{b.tone === 'warning' ? 'Warning' : 'Note'}</strong>
                <p>{renderInline(b.text, opts)}</p>
              </div>
            )
          case 'image': {
            const url = opts.imageUrl(b.src)
            if (!url) return null
            return (
              <figure key={i} className="guide-figure">
                <button type="button" className="guide-figure-button" onClick={() => opts.onExpand?.(url, b.alt)} aria-label={`Enlarge screenshot: ${b.alt}`}>
                  <img src={url} alt={b.alt} loading="lazy" />
                </button>
                {b.caption && <figcaption>{renderInline(b.caption, opts)}</figcaption>}
              </figure>
            )
          }
        }
        return <Fragment key={i} />
      })}
    </>
  )
}

/** The section headings for a local table of contents. */
export function outline(blocks: Block[]): { id: string; text: string; level: 2 | 3 }[] {
  return blocks.filter((b): b is Extract<Block, { kind: 'heading' }> => b.kind === 'heading' && b.level > 1).map((b) => ({ id: b.id, text: b.text.replace(/\*\*|`/g, ''), level: b.level as 2 | 3 }))
}
