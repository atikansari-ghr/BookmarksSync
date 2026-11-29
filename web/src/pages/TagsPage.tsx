import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, isCancelled, serverMessage, type Bookmark, type Tag, type TagChangeResult, type WorkspaceApi } from '../api'
import { Busy } from '../components/common'
import { Dialog } from '../components/Dialog'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'
import { useScopes, type Scope } from '../sections/useScopes'
import { plural } from '../workspace'

const PAGE = 50

/** Tag manager: search, rename, merge, delete and bulk assignment within one collection. */
export function TagsPage() {
  return (
    <Workspace current="tags" title="Tags" subtitle="Rename, merge and clean up tags. Removing a tag never deletes a bookmark.">
      <Manager />
    </Workspace>
  )
}

function Manager() {
  const { client } = useApp()
  const { scopes, active, setActive, api, shareError } = useScopes(client)
  return (
    <section className="ws-card glass tags-page">
      {scopes.length > 1 && (
        <label className="field scope-select">
          <span>Collection</span>
          <select value={active.key} onChange={(e) => setActive(e.target.value)}>
            {scopes.map((s) => <option key={s.key} value={s.key}>{s.label}</option>)}
          </select>
        </label>
      )}
      {shareError && <p className="error" role="alert">{shareError}</p>}
      {active.readOnly && <p className="note" role="note">This shared folder is view-only, so its tags can be browsed here but not changed.</p>}
      {active.share && !active.readOnly && (
        <p className="note" role="note">Changes apply only to bookmarks in “{active.share.folderTitle}”. A bookmark that is also filed elsewhere keeps the change everywhere.</p>
      )}
      <p className="small muted">Tags are managed in BookmarksSync. Whether a browser shows them natively depends on your sync client, so treat them as web-only for now.</p>
      <TagList key={active.key} api={api} scope={active} />
    </section>
  )
}

type Action =
  | { kind: 'rename'; tag: string }
  | { kind: 'merge'; tags: string[] }
  | { kind: 'delete'; tags: string[] }
  | { kind: 'assign'; tag: string }

type ListState = { state: 'loading' } | { state: 'error'; message: string } | { state: 'ready'; tags: Tag[]; total: number; hasMore: boolean }

function TagList({ api, scope }: { api: WorkspaceApi; scope: Scope }) {
  const [q, setQ] = useState('')
  const [data, setData] = useState<ListState>({ state: 'loading' })
  const [page, setPage] = useState(0)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [action, setAction] = useState<Action | null>(null)
  const [notice, setNotice] = useState('')
  const canEdit = !scope.readOnly

  const load = useCallback(
    async (query: string, p: number) => {
      try {
        const d = await api.searchTags(query, p, PAGE)
        setData((prev) => ({
          state: 'ready',
          tags: p > 0 && prev.state === 'ready' ? [...prev.tags, ...d.tags] : d.tags,
          total: d.total,
          hasMore: d.hasMore,
        }))
        setPage(p)
      } catch (err) {
        if (!isCancelled(err)) setData({ state: 'error', message: serverMessage(err) })
      }
    },
    [api],
  )

  useEffect(() => {
    const t = setTimeout(() => void load(q, 0), q ? 250 : 0)
    return () => clearTimeout(t)
  }, [q, load])

  const toggle = (name: string) =>
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })

  async function done(message: string) {
    setAction(null)
    setSelected(new Set())
    setNotice(message)
    await load(q, 0)
  }

  const chosen = [...selected]
  return (
    <div className="stack">
      {notice && (
        <p className="notice" role="status">
          {notice}
          <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
        </p>
      )}
      <div className="row wrap">
        <input className="ws-search" type="search" aria-label="Search tags" placeholder="Search tags" value={q} onChange={(e) => setQ(e.target.value)} />
        {canEdit && (
          <>
            <button type="button" className="btn outline small" disabled={chosen.length < 2} onClick={() => setAction({ kind: 'merge', tags: chosen })}>Merge selected</button>
            <button type="button" className="btn outline small" disabled={chosen.length < 1} onClick={() => setAction({ kind: 'delete', tags: chosen })}>Remove selected</button>
          </>
        )}
      </div>
      {data.state === 'loading' && <Busy label="Loading tags…" />}
      {data.state === 'error' && (
        <div className="error" role="alert">
          Tags could not be loaded: {data.message}{' '}
          <button type="button" className="btn outline small" onClick={() => void load(q, 0)}>Try again</button>
        </div>
      )}
      {data.state === 'ready' && (
        <>
          <p className="muted">{data.total === 0 ? (q ? 'No tags match your search.' : 'No tags yet. Add tags to bookmarks in My Bookmarks.') : plural(data.total, 'tag')}</p>
          <ul className="list" aria-label="Tags">
            {data.tags.map((t) => (
              <li key={t.name} className="list-item">
                <div className="row">
                  {canEdit && <input type="checkbox" aria-label={`Select ${t.name}`} checked={selected.has(t.name)} onChange={() => toggle(t.name)} />}
                  <div>
                    <p className="item-title"><span className="tag">{t.name}</span></p>
                    <p className="small muted">{plural(t.count, 'bookmark')}</p>
                  </div>
                </div>
                {canEdit && (
                  <div className="actions">
                    <button type="button" className="btn outline small" aria-label={`Rename ${t.name}`} onClick={() => setAction({ kind: 'rename', tag: t.name })}>Rename</button>
                    <button type="button" className="btn outline small" aria-label={`Bookmarks tagged ${t.name}`} onClick={() => setAction({ kind: 'assign', tag: t.name })}>Bookmarks</button>
                    <button type="button" className="btn ghost small" aria-label={`Remove ${t.name}`} onClick={() => setAction({ kind: 'delete', tags: [t.name] })}>Remove</button>
                  </div>
                )}
              </li>
            ))}
          </ul>
          {data.hasMore && <button type="button" className="btn outline" onClick={() => void load(q, page + 1)}>Load more</button>}
        </>
      )}
      {action && action.kind !== 'assign' && <ChangeDialog api={api} action={action} scope={scope} onCancel={() => setAction(null)} onDone={done} />}
      {action && action.kind === 'assign' && <AssignDialog api={api} tag={action.tag} onCancel={() => setAction(null)} onDone={done} />}
    </div>
  )
}

function scopeName(scope: Scope) {
  return scope.share ? `“${scope.share.folderTitle}”` : 'your bookmarks'
}

function tagError(err: unknown, action: Action): string {
  if (err instanceof ApiError && err.status === 409 && action.kind === 'rename') return 'A tag with that name already exists here. Use Merge to combine them.'
  if (err instanceof ApiError && err.status === 403) return 'You can’t change tags in this collection.'
  if (err instanceof ApiError && err.status === 400) return 'Tag names must be 1 to 200 bytes.'
  return serverMessage(err)
}

/** Rename, merge or delete with a preview of the affected count before anything changes. */
function ChangeDialog({ api, action, scope, onCancel, onDone }: { api: WorkspaceApi; action: Exclude<Action, { kind: 'assign' }>; scope: Scope; onCancel: () => void; onDone: (msg: string) => void }) {
  const [target, setTarget] = useState(action.kind === 'rename' ? action.tag : action.kind === 'merge' ? action.tags[0] : '')
  const [preview, setPreview] = useState<TagChangeResult | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)

  const run = useCallback(
    (dry: boolean) => {
      if (action.kind === 'rename') return api.renameTag(action.tag, target, dry)
      if (action.kind === 'merge') return api.mergeTags(action.tags, target, dry)
      return api.deleteTags(action.tags, dry)
    },
    [api, action, target],
  )

  // Preview whenever the inputs change (delete has no input, so it previews once).
  useEffect(() => {
    setPreview(null)
    setError('')
    if (action.kind !== 'delete' && !target) return
    let live = true
    const t = setTimeout(() => {
      run(true).then((r) => live && setPreview(r)).catch((err) => live && !isCancelled(err) && setError(tagError(err, action)))
    }, action.kind === 'delete' ? 0 : 250)
    return () => {
      live = false
      clearTimeout(t)
    }
  }, [run, action, target])

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const r = await run(false)
      const what = action.kind === 'rename' ? `Renamed “${action.tag}” to “${target}”` : action.kind === 'merge' ? `Merged ${plural(action.tags.length, 'tag')} into “${target}”` : `Removed ${action.tags.length === 1 ? `“${action.tags[0]}”` : plural(action.tags.length, 'tag')}`
      onDone(`${what} on ${plural(r.affected, 'bookmark')}.`)
    } catch (err) {
      if (!isCancelled(err)) setError(tagError(err, action))
    } finally {
      setBusy(false)
    }
  }

  const title = action.kind === 'rename' ? `Rename “${action.tag}”` : action.kind === 'merge' ? 'Merge tags' : action.tags.length === 1 ? `Remove “${action.tags[0]}”` : 'Remove tags'
  const unchanged = action.kind === 'rename' && target === action.tag
  return (
    <Dialog title={title} onClose={onCancel} initialFocus={action.kind === 'delete' ? undefined : input}>
      <form className="stack compact" onSubmit={submit} noValidate>
        {action.kind === 'merge' && <p>Combine {action.tags.map((t) => `“${t}”`).join(', ')} into one tag.</p>}
        {action.kind === 'delete' && <p>The {action.tags.length === 1 ? 'tag is' : 'tags are'} removed from bookmarks in {scopeName(scope)}. The bookmarks themselves stay.</p>}
        {action.kind !== 'delete' && (
          <label className="field">
            <span>{action.kind === 'rename' ? 'New name' : 'Merged tag name'}</span>
            <input ref={input} value={target} maxLength={200} onChange={(e) => setTarget(e.target.value)} />
          </label>
        )}
        {action.kind !== 'delete' && <p className="small muted">Names are matched exactly, including capitals and spaces.</p>}
        <p className="muted" role="status" aria-live="polite">
          {preview ? (unchanged ? 'Nothing will change.' : `This changes ${plural(preview.affected, 'bookmark')} in ${scopeName(scope)}.`) : !error && (action.kind === 'delete' || target) ? 'Checking…' : ''}
        </p>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onCancel}>Cancel</button>
          <button type="submit" className={action.kind === 'delete' ? 'btn danger' : 'btn primary'} disabled={busy || !preview || unchanged}>
            {action.kind === 'rename' ? 'Rename' : action.kind === 'merge' ? 'Merge' : 'Remove'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}

/** Bookmarks carrying a tag, with bulk removal, plus adding the tag to searched bookmarks. */
function AssignDialog({ api, tag, onCancel, onDone }: { api: WorkspaceApi; tag: string; onCancel: () => void; onDone: (msg: string) => void }) {
  const [tagged, setTagged] = useState<Bookmark[] | null>(null)
  const [q, setQ] = useState('')
  const [found, setFound] = useState<Bookmark[]>([])
  const [remove, setRemove] = useState<Set<number>>(new Set())
  const [add, setAdd] = useState<Set<number>>(new Set())
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    api.listBookmarks({ tags: [tag], limit: 1000 }).then((d) => setTagged(d.items)).catch((err) => !isCancelled(err) && setError(serverMessage(err)))
  }, [api, tag])
  useEffect(() => {
    if (!q.trim()) {
      setFound([])
      return
    }
    const t = setTimeout(() => {
      api.listBookmarks({ q: q.trim(), limit: 50 }).then((d) => setFound(d.items.filter((b) => !b.tags.includes(tag)))).catch(() => setFound([]))
    }, 250)
    return () => clearTimeout(t)
  }, [api, q, tag])

  const flip = (set: Set<number>, id: number) => {
    const next = new Set(set)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    return next
  }

  async function apply() {
    setBusy(true)
    setError('')
    try {
      let n = 0
      if (remove.size > 0) n += (await api.assignTags([...remove], [], [tag])).affected
      if (add.size > 0) n += (await api.assignTags([...add], [tag], [])).affected
      onDone(`Updated “${tag}” on ${plural(n, 'bookmark')}.`)
    } catch (err) {
      if (isCancelled(err)) return
      setError(err instanceof ApiError && err.status === 404 ? 'Some of those bookmarks are no longer available here. Nothing was changed.' : serverMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={`Bookmarks tagged “${tag}”`} onClose={onCancel}>
      <div className="stack compact">
        {tagged === null && !error && <Busy />}
        {tagged && (
          <fieldset className="field">
            <legend>Untick to remove the tag</legend>
            <ul className="list compact" aria-label="Tagged bookmarks">
              {tagged.map((b) => (
                <li key={b.id}>
                  <label className="check">
                    <input type="checkbox" checked={!remove.has(b.id)} onChange={() => setRemove((s) => flip(s, b.id))} />
                    <span>{b.title || b.url}</span>
                  </label>
                </li>
              ))}
            </ul>
          </fieldset>
        )}
        <label className="field">
          <span>Add this tag to more bookmarks</span>
          <input type="search" placeholder="Search bookmarks" value={q} onChange={(e) => setQ(e.target.value)} />
        </label>
        {found.length > 0 && (
          <ul className="list compact" aria-label="Bookmarks to tag">
            {found.map((b) => (
              <li key={b.id}>
                <label className="check">
                  <input type="checkbox" checked={add.has(b.id)} onChange={() => setAdd((s) => flip(s, b.id))} />
                  <span>{b.title || b.url}</span>
                </label>
              </li>
            ))}
          </ul>
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onCancel}>Cancel</button>
          <button type="button" className="btn primary" disabled={busy || (remove.size === 0 && add.size === 0)} onClick={apply}>
            Apply{remove.size + add.size > 0 ? ` (${remove.size + add.size})` : ''}
          </button>
        </div>
      </div>
    </Dialog>
  )
}
