import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, isCancelled, serverMessage, WorkspaceApi, type Bookmark, type Shortcut, type ShortcutLaunch } from '../api'
import { Busy } from '../components/common'
import { ConfirmDialog, Dialog } from '../components/Dialog'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'
import { useScopes } from '../sections/useScopes'
import { safeHref } from '../workspace'

const ALIAS = /^[A-Za-z][A-Za-z0-9_-]{0,63}$/

/** Personal keyword shortcuts and the command input that runs them. */
export function ShortcutsPage() {
  return (
    <Workspace current="shortcuts" title="Shortcuts" subtitle="Type a keyword to jump to a bookmark or search a site. Only you see your shortcuts.">
      <Shortcuts />
    </Workspace>
  )
}

type ListState = { state: 'loading' } | { state: 'error'; message: string } | { state: 'ready'; items: Shortcut[] }

function Shortcuts() {
  const { client } = useApp()
  const api = useRef(new WorkspaceApi(client)).current
  const [q, setQ] = useState('')
  const [data, setData] = useState<ListState>({ state: 'loading' })
  const [editing, setEditing] = useState<Shortcut | 'new' | null>(null)
  const [deleting, setDeleting] = useState<Shortcut | null>(null)
  const [deleteError, setDeleteError] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')

  const load = useCallback(
    async (query: string) => {
      try {
        const d = await api.shortcuts(query)
        setData({ state: 'ready', items: d.shortcuts })
      } catch (err) {
        if (!isCancelled(err)) setData({ state: 'error', message: serverMessage(err) })
      }
    },
    [api],
  )
  useEffect(() => {
    const t = setTimeout(() => void load(q), q ? 250 : 0)
    return () => clearTimeout(t)
  }, [q, load])

  async function remove() {
    if (!deleting) return
    setBusy(true)
    setDeleteError('')
    try {
      await api.deleteShortcut(deleting.id)
      setNotice(`Deleted the shortcut “${deleting.alias}”. The bookmark itself was not changed.`)
      setDeleting(null)
      await load(q)
    } catch (err) {
      if (!isCancelled(err)) setDeleteError(serverMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="stack">
      <section className="ws-card glass">
        <Command api={api} />
      </section>
      <section className="ws-card glass">
        {notice && (
          <p className="notice" role="status">
            {notice}
            <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
          </p>
        )}
        <div className="row wrap">
          <input className="ws-search" type="search" aria-label="Search shortcuts" placeholder="Search shortcuts" value={q} onChange={(e) => setQ(e.target.value)} />
          <button type="button" className="btn primary small" onClick={() => setEditing('new')}>New shortcut</button>
        </div>
        <p className="small muted">Shortcuts work here in BookmarksSync. They are not copied into your browser’s address bar.</p>
        {data.state === 'loading' && <Busy label="Loading shortcuts…" />}
        {data.state === 'error' && (
          <div className="error" role="alert">
            Shortcuts could not be loaded: {data.message}{' '}
            <button type="button" className="btn outline small" onClick={() => void load(q)}>Try again</button>
          </div>
        )}
        {data.state === 'ready' && data.items.length === 0 && <p className="muted">{q ? 'No shortcuts match your search.' : 'No shortcuts yet.'}</p>}
        {data.state === 'ready' && data.items.length > 0 && (
          <ul className="list" aria-label="Shortcuts">
            {data.items.map((s) => (
              <li key={s.id} className="list-item">
                <div>
                  <p className="item-title">
                    <code>{s.alias}</code> {s.name !== s.alias && <span>{s.name}</span>}{' '}
                    {s.kind === 'search' ? <span className="badge">Search</span> : s.available ? <span className="badge">Bookmark</span> : <span className="badge warn">Unavailable</span>}
                  </p>
                  <p className="small muted">
                    {s.kind === 'search' ? s.template : s.available ? `${s.bookmarkTitle || s.url} · ${s.url}` : 'The linked bookmark was removed, moved to Trash or is no longer shared with you.'}
                  </p>
                </div>
                <div className="actions">
                  <button type="button" className="btn outline small" aria-label={`Edit ${s.alias}`} onClick={() => setEditing(s)}>Edit</button>
                  <button type="button" className="btn ghost small" aria-label={`Delete ${s.alias}`} onClick={() => setDeleting(s)}>Delete</button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      {editing && (
        <EditDialog
          api={api}
          current={editing === 'new' ? null : editing}
          onCancel={() => setEditing(null)}
          onSaved={async (s) => {
            setEditing(null)
            setNotice(`Saved the shortcut “${s.alias}”.`)
            await load(q)
          }}
        />
      )}
      {deleting && (
        <ConfirmDialog
          title={`Delete “${deleting.alias}”?`}
          message="Only the shortcut is deleted. Any linked bookmark stays where it is."
          confirm="Delete shortcut"
          busy={busy}
          error={deleteError}
          onConfirm={remove}
          onCancel={() => {
            setDeleting(null)
            setDeleteError('')
          }}
        />
      )}
    </div>
  )
}

/** The command input: resolves "alias [query]" and offers the destination to open. Nothing opens automatically. */
function Command({ api }: { api: WorkspaceApi }) {
  const [input, setInput] = useState('')
  const [result, setResult] = useState<ShortcutLaunch | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!input.trim()) return
    setBusy(true)
    setError('')
    setResult(null)
    try {
      setResult(await api.launchShortcut(input))
    } catch (err) {
      if (isCancelled(err)) return
      setError(err instanceof ApiError && err.status === 404 ? `No shortcut called “${input.trim().split(/\s+/)[0]}”.` : serverMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const href = result?.status === 'ok' && result.url ? safeHref(result.url) : undefined
  return (
    <form className="stack compact" onSubmit={submit} role="search" aria-label="Run a shortcut">
      <label className="field">
        <span>Run a shortcut</span>
        <div className="row">
          <input className="ws-search" value={input} placeholder="e.g. router, or wiki networking" autoComplete="off" spellCheck={false} onChange={(e) => setInput(e.target.value)} />
          <button type="submit" className="btn primary" disabled={busy || !input.trim()}>Go</button>
        </div>
      </label>
      <div role="status" aria-live="polite">
        {result?.status === 'ok' && href && (
          <p className="notice">
            <span>
              <strong>{result.shortcut.name}</strong> opens <code className="wrap-anywhere">{result.url}</code>
              {result.queryIgnored && <span className="small"> (the extra words were ignored: this shortcut always opens the same page)</span>}
            </span>
            <a className="btn primary small" href={href} target="_blank" rel="noopener noreferrer">Open</a>
          </p>
        )}
        {result?.status === 'ok' && !href && <p className="note">“{result.shortcut.alias}” points to <code className="wrap-anywhere">{result.url}</code>. Open it from a client that supports this kind of address.</p>}
        {result?.status === 'missing_query' && <p className="note">“{result.shortcut.alias}” searches a site. Type what to search for after it, for example “{result.shortcut.alias} networking”.</p>}
        {result?.status === 'unavailable' && <p className="note">“{result.shortcut.alias}” points to a bookmark you can no longer open. It was removed, moved to Trash or is no longer shared with you. Edit the shortcut to link another bookmark.</p>}
        {result?.status === 'unsafe_url' && <p className="note">“{result.shortcut.alias}” points to a bookmark that isn’t a web page (for example a script or local file), so it can’t be opened from here.</p>}
      </div>
      {error && <p className="error" role="alert">{error}</p>}
    </form>
  )
}

function editError(err: unknown): string {
  if (err instanceof ApiError && err.status === 409) return 'You already have a shortcut with that keyword. Keywords ignore capitals.'
  if (err instanceof ApiError && err.status === 404) return 'That bookmark isn’t available to you any more. Pick another one.'
  if (err instanceof ApiError && err.status === 400) return 'Check the fields. A search address must be an http or https link with {query} once in its path or query.'
  return serverMessage(err)
}

/** Validates a search template the same way the server does, for inline guidance. */
export function templateProblem(t: string): string {
  if (!t) return ''
  const count = t.split('{query}').length - 1
  if (count !== 1) return 'Include {query} exactly once where the search words go.'
  let u: URL
  try {
    u = new URL(t.replace('{query}', 'q'))
  } catch {
    return 'This is not a valid web address.'
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return 'Only http and https addresses are allowed.'
  if (u.username || u.password) return 'The address must not contain a username or password.'
  const authorityEnd = t.indexOf('://') + 3 + t.slice(t.indexOf('://') + 3).search(/[/?#]/)
  const at = t.indexOf('{query}')
  if (authorityEnd < t.indexOf('://') + 3 || at < authorityEnd || t.slice(0, at).includes('#')) return 'Put {query} in the path or after the “?”, not in the site name.'
  return ''
}

function EditDialog({ api, current, onCancel, onSaved }: { api: WorkspaceApi; current: Shortcut | null; onCancel: () => void; onSaved: (s: Shortcut) => void }) {
  const { client } = useApp()
  const [kind, setKind] = useState<Shortcut['kind']>(current?.kind ?? 'bookmark')
  const [alias, setAlias] = useState(current?.alias ?? '')
  const [name, setName] = useState(current?.name ?? '')
  const [template, setTemplate] = useState(current?.template ?? '')
  const [bookmark, setBookmark] = useState<{ id: number; label: string } | null>(
    current?.bookmarkId && current.available ? { id: current.bookmarkId, label: current.bookmarkTitle || current.url || '' } : null,
  )
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const first = useRef<HTMLInputElement>(null)

  const aliasBad = alias !== '' && !ALIAS.test(alias)
  const tmplBad = kind === 'search' ? templateProblem(template) : ''
  const ready = ALIAS.test(alias) && (kind === 'bookmark' ? bookmark !== null : template !== '' && !tmplBad)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready) return
    setBusy(true)
    setError('')
    try {
      let saved: Shortcut
      if (current) {
        const patch: { alias?: string; name?: string; bookmarkId?: number; template?: string } = {}
        if (alias !== current.alias) patch.alias = alias
        if ((name || alias) !== current.name) patch.name = name || alias
        if (kind === 'search' && template !== current.template) patch.template = template
        if (kind === 'bookmark' && bookmark && bookmark.id !== current.bookmarkId) patch.bookmarkId = bookmark.id
        saved = await api.updateShortcut(current.id, patch)
      } else {
        saved = await api.createShortcut(kind === 'bookmark' ? { alias, name: name || undefined, kind, bookmarkId: bookmark!.id } : { alias, name: name || undefined, kind, template })
      }
      onSaved(saved)
    } catch (err) {
      if (!isCancelled(err)) setError(editError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={current ? `Edit “${current.alias}”` : 'New shortcut'} onClose={onCancel} initialFocus={first}>
      <form className="stack compact" onSubmit={submit} noValidate>
        {!current && (
          <fieldset className="field">
            <legend>Type</legend>
            <label className="check">
              <input type="radio" name="kind" checked={kind === 'bookmark'} onChange={() => setKind('bookmark')} />
              <span>Open a bookmark</span>
              <small className="muted">Always opens the bookmark’s current address.</small>
            </label>
            <label className="check">
              <input type="radio" name="kind" checked={kind === 'search'} onChange={() => setKind('search')} />
              <span>Search a site</span>
              <small className="muted">Puts the words you type into a search address.</small>
            </label>
          </fieldset>
        )}
        <div className="field">
          <label htmlFor="shortcut-alias">Keyword</label>
          <input id="shortcut-alias" ref={first} value={alias} maxLength={64} autoComplete="off" spellCheck={false} aria-invalid={aliasBad} aria-describedby="alias-help" onChange={(e) => setAlias(e.target.value)} />
          <small id="alias-help" className={aliasBad ? 'error' : 'muted'}>Letters, digits, - and _, starting with a letter (up to 64).</small>
        </div>
        <label className="field">
          <span>Name (optional)</span>
          <input value={name} maxLength={256} onChange={(e) => setName(e.target.value)} />
        </label>
        {kind === 'search' && (
          <div className="field">
            <label htmlFor="shortcut-template">Search address</label>
            <input id="shortcut-template" value={template} placeholder="https://en.wikipedia.org/w/index.php?search={query}" spellCheck={false} aria-invalid={!!tmplBad} aria-describedby="tmpl-help" onChange={(e) => setTemplate(e.target.value)} />
            <small id="tmpl-help" className={tmplBad ? 'error' : 'muted'}>{tmplBad || 'Write {query} where the search words go.'}</small>
          </div>
        )}
        {kind === 'bookmark' && (
          <BookmarkPicker client={client} value={bookmark} onChange={setBookmark} unavailable={!!current && current.kind === 'bookmark' && !current.available} />
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onCancel}>Cancel</button>
          <button type="submit" className="btn primary" disabled={busy || !ready}>Save</button>
        </div>
      </form>
    </Dialog>
  )
}

function BookmarkPicker({ client, value, onChange, unavailable }: { client: ReturnType<typeof useApp>['client']; value: { id: number; label: string } | null; onChange: (v: { id: number; label: string } | null) => void; unavailable: boolean }) {
  const { scopes, active, setActive, api } = useScopes(client)
  const [q, setQ] = useState('')
  const [found, setFound] = useState<Bookmark[]>([])
  useEffect(() => {
    if (!q.trim()) {
      setFound([])
      return
    }
    const t = setTimeout(() => {
      api.listBookmarks({ q: q.trim(), limit: 20 }).then((d) => setFound(d.items)).catch(() => setFound([]))
    }, 250)
    return () => clearTimeout(t)
  }, [api, q])
  return (
    <fieldset className="field">
      <legend>Bookmark</legend>
      {value ? (
        <p className="row">
          <span>{value.label}</span>
          <button type="button" className="btn ghost small" onClick={() => onChange(null)}>Change</button>
        </p>
      ) : (
        <>
          {unavailable && <p className="note">The previous bookmark is no longer available. Pick another one.</p>}
          {scopes.length > 1 && (
            <select aria-label="Collection" value={active.key} onChange={(e) => setActive(e.target.value)}>
              {scopes.map((s) => <option key={s.key} value={s.key}>{s.label}</option>)}
            </select>
          )}
          <input type="search" aria-label="Find a bookmark" placeholder="Find a bookmark" value={q} onChange={(e) => setQ(e.target.value)} />
          {found.length > 0 && (
            <ul className="list compact" aria-label="Matching bookmarks">
              {found.map((b) => (
                <li key={b.id}>
                  <button type="button" className="link-button" onClick={() => onChange({ id: b.id, label: b.title || b.url })}>{b.title || b.url}</button>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </fieldset>
  )
}
