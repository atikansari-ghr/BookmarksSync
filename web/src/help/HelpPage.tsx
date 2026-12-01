import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { useApp } from '../context'
import { Workspace } from '../components/Workspace'
import { Busy } from '../components/common'
import { Dialog } from '../components/Dialog'
import { helpApi, helpImageUrl, isGuideId, type HelpArticle, type HelpArticleMeta, type HelpResult } from './api'
import { useHelp } from './HelpProvider'
import { TopicIcon } from './icons'
import { Markdown, outline, parseMarkdown } from './markdown'
import { tourById } from './tours'

function readUrl(): { article: string | null; q: string } {
  const p = new URLSearchParams(window.location.search)
  const a = p.get('article')
  return { article: isGuideId(a) ? a : null, q: p.get('q') ?? '' }
}

function writeUrl(article: string | null, q: string, push: boolean) {
  const p = new URLSearchParams()
  if (article) p.set('article', article)
  else if (q) p.set('q', q)
  const url = '/help' + (p.toString() ? `?${p}` : '')
  if (push) window.history.pushState(null, '', url)
  else window.history.replaceState(null, '', url)
}

/**
 * Help & Guides: searchable topic cards for users and (administrators only)
 * administration, and readable articles with breadcrumbs, a table of contents,
 * related topics and the screen's Show me how walkthrough. Everything comes from the
 * server bundled with the app; nothing is fetched from the internet.
 */
export function HelpPage() {
  return (
    <Workspace current="help" title="Help & Guides" subtitle="Step-by-step guides for every screen, bundled with this server.">
      <HelpContent />
    </Workspace>
  )
}

function HelpContent() {
  const { client, navigate, session } = useApp()
  const { startTour } = useHelp()
  const api = useMemo(() => helpApi(client), [client])
  const [{ article, q }, setState] = useState(readUrl)
  const [query, setQuery] = useState(q)
  const [index, setIndex] = useState<{ articles: HelpArticleMeta[]; admin: boolean } | null>(null)
  const [indexError, setIndexError] = useState(false)
  const [results, setResults] = useState<HelpResult[] | null>(null)
  const [doc, setDoc] = useState<HelpArticle | null>(null)
  const [docError, setDocError] = useState('')
  const [zoom, setZoom] = useState<{ url: string; alt: string } | null>(null)

  useEffect(() => {
    const onPop = () => { const s = readUrl(); setState(s); setQuery(s.q) }
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])

  useEffect(() => {
    let live = true
    api.index().then((d) => { if (live) setIndex(d) }).catch(() => { if (live) setIndexError(true) })
    return () => { live = false }
  }, [api, session?.user.id])

  useEffect(() => {
    if (!q) { setResults(null); return }
    let live = true
    api.search(q).then((d) => { if (live) setResults(d.results) }).catch(() => { if (live) setResults([]) })
    return () => { live = false }
  }, [api, q])

  useEffect(() => {
    if (!article) { setDoc(null); return }
    let live = true
    setDoc(null)
    setDocError('')
    api.article(article).then((d) => {
      if (!live) return
      setDoc(d)
      window.scrollTo?.(0, 0)
      requestAnimationFrame(() => document.getElementById('guide-title')?.focus({ preventScroll: true }))
    }).catch(() => { if (live) setDocError('This guide is not available to your account, or it no longer exists.') })
    return () => { live = false }
  }, [api, article])

  const open = (id: string | null) => { writeUrl(id, id ? '' : q, true); setState({ article: id, q: id ? '' : q }) }
  function submit(e: FormEvent) {
    e.preventDefault()
    const text = query.trim()
    writeUrl(null, text, true)
    setState({ article: null, q: text })
  }

  const blocks = useMemo(() => (doc ? parseMarkdown(doc.body) : []), [doc])
  const toc = useMemo(() => outline(blocks), [blocks])
  const opts = {
    onGuide: (id: string) => open(id),
    onNavigate: (p: string) => navigate(p),
    imageUrl: (src: string) => (doc ? helpImageUrl(doc.article.audience, src) : null),
    onExpand: (url: string, alt: string) => setZoom({ url, alt }),
  }

  const search = (
    <form className="help-search" role="search" onSubmit={submit} data-tour="help-search">
      <label className="visually-hidden" htmlFor="help-q">Search the guides</label>
      <input id="help-q" type="search" placeholder="Search the guides, for example passkey or Floccus" value={query} maxLength={200} onChange={(e) => setQuery(e.target.value)} />
      <button type="submit" className="btn primary">Search</button>
    </form>
  )

  if (article) {
    const meta = doc?.article
    const tour = meta?.tour ? tourById(meta.tour) : undefined
    return (
      <div className="help-layout">
        <nav className="help-crumbs" aria-label="Breadcrumb">
          <ol>
            <li><a href="/help" onClick={(e) => { e.preventDefault(); open(null) }}>Help & Guides</a></li>
            <li>{article.startsWith('admin/') ? 'Administrator guides' : 'User guides'}</li>
            <li aria-current="page">{meta?.title ?? '…'}</li>
          </ol>
        </nav>
        {docError && <p className="error" role="alert">{docError}</p>}
        {!doc && !docError && <Busy label="Loading the guide…" />}
        {doc && meta && (
          <div className="help-article-grid">
            <article className="help-article ws-card surface" aria-labelledby="guide-title">
              <header className="help-article-head">
                <span className="help-topic-icon"><TopicIcon name={meta.icon} size={28} /></span>
                <div>
                  <h2 id="guide-title" tabIndex={-1}>{meta.title}</h2>
                  <p className="muted">{meta.summary}</p>
                </div>
              </header>
              <div className="help-article-actions">
                {meta.screen && <a className="btn outline small" href={meta.screen} onClick={(e) => { e.preventDefault(); navigate(meta.screen!) }}>Open this screen</a>}
                {tour && (!tour.admin || session?.user.isAdmin) && <button type="button" className="btn outline small" onClick={() => startTour(tour.id)}>Show me how</button>}
              </div>
              <div className="guide-body"><Markdown blocks={blocks} opts={opts} /></div>
            </article>
            <aside className="help-aside">
              {toc.length > 0 && (
                <nav className="help-toc ws-card surface" aria-label="On this page">
                  <p className="help-aside-title">On this page</p>
                  <ul>
                    {toc.map((h) => (
                      <li key={h.id} className={h.level === 3 ? 'sub' : undefined}>
                        <a href={`#${h.id}`} onClick={(e) => { e.preventDefault(); document.getElementById(h.id)?.scrollIntoView({ block: 'start' }) }}>{h.text}</a>
                      </li>
                    ))}
                  </ul>
                </nav>
              )}
              {doc.related.length > 0 && (
                <nav className="help-related ws-card surface" aria-label="Related guides">
                  <p className="help-aside-title">Related</p>
                  <ul>
                    {doc.related.map((r) => (
                      <li key={`${r.audience}/${r.slug}`}><a href={`/help?article=${r.audience}/${r.slug}`} onClick={(e) => { e.preventDefault(); open(`${r.audience}/${r.slug}`) }}>{r.title}</a></li>
                    ))}
                  </ul>
                </nav>
              )}
            </aside>
          </div>
        )}
        {zoom && (
          <Dialog title={zoom.alt || 'Screenshot'} onClose={() => setZoom(null)}>
            <img className="guide-zoom" src={zoom.url} alt={zoom.alt} />
            <div className="actions"><button type="button" className="btn primary" onClick={() => setZoom(null)}>Close</button></div>
          </Dialog>
        )}
      </div>
    )
  }

  const groups: { key: 'user' | 'admin'; title: string; intro: string }[] = [
    { key: 'user', title: 'User guides', intro: 'Everyday tasks for every account.' },
    { key: 'admin', title: 'Administrator guides', intro: 'Running the server and managing accounts.' },
  ]

  return (
    <div className="help-layout">
      {search}
      {q && (
        <section className="ws-card surface help-results" aria-labelledby="help-results-title">
          <h2 id="help-results-title">{results === null ? 'Searching…' : `${results.length} ${results.length === 1 ? 'guide' : 'guides'} for “${q}”`}</h2>
          {results && results.length === 0 && <p className="muted">No guide matches. Try another word, or browse the topics below.</p>}
          {results && results.length > 0 && (
            <ul className="help-result-list">
              {results.map((r) => (
                <li key={`${r.audience}/${r.slug}`}>
                  <a href={`/help?article=${r.audience}/${r.slug}`} onClick={(e) => { e.preventDefault(); open(`${r.audience}/${r.slug}`) }}>
                    <TopicIcon name={r.icon} size={18} /> <strong>{r.title}</strong>
                  </a>
                  <span className="pill">{r.audience === 'admin' ? 'Administrator' : 'User'}</span>
                  <p className="muted small">{r.snippet || r.summary}</p>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
      {indexError && <p className="error" role="alert">The guides could not be loaded right now.</p>}
      {!index && !indexError && <Busy label="Loading guides…" />}
      {index && (
        <div data-tour="help-topics" className="help-groups">
          {groups.filter((g) => g.key === 'user' || index.admin).map((g) => (
            <section key={g.key} className="help-group" aria-labelledby={`help-${g.key}`}>
              <h2 id={`help-${g.key}`}>{g.title}</h2>
              <p className="muted small">{g.intro}</p>
              <ul className="help-cards">
                {index.articles.filter((a) => a.audience === g.key).map((a) => (
                  <li key={a.slug}>
                    <a className="help-card surface" href={`/help?article=${a.audience}/${a.slug}`} onClick={(e) => { e.preventDefault(); open(`${a.audience}/${a.slug}`) }}>
                      <span className="help-topic-icon"><TopicIcon name={a.icon} /></span>
                      <span className="help-card-text">
                        <span className="help-card-title">{a.title}</span>
                        <span className="muted small">{a.summary}</span>
                      </span>
                    </a>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
      <section className="ws-card surface help-replay" aria-labelledby="help-tours">
        <h2 id="help-tours">Walkthroughs</h2>
        <p className="muted small">Short guided tours that point at the controls on a screen. They never change anything.</p>
        <ul className="help-tour-list">
          {(['bookmarks-basics', 'account-tabs', 'connections-setup', 'help-basics', 'admin-users', 'admin-network'] as const).map((id) => tourById(id)!).filter((t) => !t.admin || session?.user.isAdmin).map((t) => (
            <li key={t.id}><button type="button" className="btn outline small" onClick={() => startTour(t.id)}>{t.title}</button></li>
          ))}
        </ul>
      </section>
    </div>
  )
}
