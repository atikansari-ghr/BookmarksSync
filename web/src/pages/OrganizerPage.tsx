import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type KeyboardEvent } from 'react'
import { ApiError, isCancelled, ROOT, serverMessage, type Bookmark, type ChildRef, type Tag, type TreeNode } from '../api'
import { Busy } from '../components/common'
import { ConfirmDialog } from '../components/Dialog'
import { GridIcon, ListIcon } from '../components/icons'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'
import { BookmarkList } from '../sections/BookmarkList'
import { type Drag, type Drop } from '../sections/dnd'
import { BookmarkDialog, FolderDialog } from '../sections/EditDialogs'
import { FolderTree } from '../sections/FolderTree'
import { LinkChecks } from '../sections/LinkChecks'
import { ShareDialog } from '../sections/ShareDialog'
import { ExportDialog, ImportDialog } from '../sections/TransferDialogs'
import { useScopes } from '../sections/useScopes'
import { descendantIds, findFolder, folderChildren, folderPath, placeRefs, plural, sameOrder, visibleFolders } from '../workspace'
import { REFRESH_INTERVAL_MS, SHARED_STALE_MS, viewCache, type CacheEntry } from '../viewCache'

type Load<T> = { state: 'loading' } | { state: 'ready'; data: T } | { state: 'error'; message: string }

/** What the list shows: fresh from the server, a saved view being revalidated, or a saved view that failed to refresh. */
type Freshness = { state: 'fresh' } | { state: 'updating' } | { state: 'stale'; at: number; message: string }

interface ViewState {
  selectedId: number
  expanded: number[]
  layout: 'list' | 'grid'
  favOnly: boolean
  activeTags: string[]
  q: string
  scrollY: number
}

type ListData = { items: Bookmark[]; hasMore: boolean; pages: number }

interface Carry {
  drag: Drag
  targets: number[]
  index: number
}

type Confirm = { kind: 'bookmark'; bookmark: Bookmark } | { kind: 'folder'; id: number; title: string }
type Dialogs =
  | { kind: 'new-bookmark' }
  | { kind: 'edit-bookmark'; bookmark: Bookmark }
  | { kind: 'new-folder' }
  | { kind: 'rename-folder' }
  | { kind: 'import' }
  | { kind: 'export' }
  | { kind: 'share' }

const HELP = 'Keyboard: Space picks up the selected bookmarks or the focused folder, arrow keys choose a destination folder, Enter drops, Escape cancels. Alt+Up and Alt+Down reorder.'

type Mode = 'bookmarks' | 'favorites' | 'shared' | 'link-checks'

/** The bookmark organizer: folder tree, bookmark list, search, tags, shares, import/export. */
export function OrganizerPage() {
  return (
    <Workspace current="bookmarks" title="Bookmarks" subtitle="Your folders and bookmarks, in the order your browsers sync them.">
      <Organizer mode="bookmarks" />
    </Workspace>
  )
}

/** Favorites across your bookmarks and the folders shared with you. */
export function FavoritesPage() {
  return (
    <Workspace current="favorites" title="Favorites" subtitle="The bookmarks you starred, in your collection and in shared folders.">
      <Organizer mode="favorites" />
    </Workspace>
  )
}

/** Folders other people shared with you, with the access they granted. */
export function SharedPage() {
  return (
    <Workspace current="shared" title="Shared with me" subtitle="Folders other accounts on this server shared with you.">
      <Organizer mode="shared" />
    </Workspace>
  )
}

/** Selection-based link checks with their exclusions. */
export function LinkChecksPage() {
  return (
    <Workspace current="link-checks" title="Link checks" subtitle="Check whether selected bookmarks still open.">
      <Organizer mode="link-checks" />
    </Workspace>
  )
}

function Organizer({ mode }: { mode: Mode }) {
  const { client } = useApp()
  const scopeState = useScopes(client, { sharedOnly: mode === 'shared' })
  if (scopeState.empty) {
    if (!scopeState.sharesLoaded) return <Busy label="Loading shared folders…" />
    return (
      <section className="ws-card surface empty-state">
        <h2>Nothing is shared with you yet</h2>
        <p className="muted">{scopeState.shareError || 'When another account shares a folder with you, it appears here with its view-only or edit access.'}</p>
      </section>
    )
  }
  // A collection switch starts from a clean view.
  return <Collection key={scopeState.active.key} {...scopeState} mode={mode} />
}

function Collection({ scopes, active, setActive, api, shareError, mode }: ReturnType<typeof useScopes> & { mode: Mode }) {
  const { client } = useApp()
  const canWrite = !active.readOnly
  const isPrivate = active.share === undefined
  // Cache scope: one per collection. The cache itself is bound to the signed-in session.
  const cs = active.key
  const viewKey = `view|${mode}`
  // Shared-folder content is shown from memory only while recent (it may be revoked elsewhere).
  const usable = <T,>(e: CacheEntry<T> | undefined) => (e && (isPrivate || Date.now() - e.at < SHARED_STALE_MS) ? e : undefined)
  const [saved] = useState(() => viewCache.get<ViewState>(cs, viewKey)?.data)
  const [cachedTree] = useState(() => usable(viewCache.get<TreeNode[]>(cs, 'tree')))

  const [tree, setTree] = useState<Load<TreeNode[]>>(cachedTree ? { state: 'ready', data: cachedTree.data } : { state: 'loading' })
  const [treeFresh, setTreeFresh] = useState<Freshness>(cachedTree ? { state: 'updating' } : { state: 'fresh' })
  const [expanded, setExpanded] = useState<Set<number>>(() => new Set(saved?.expanded ?? []))
  const [selectedId, setSelectedId] = useState(saved?.selectedId ?? 0)
  const [qInput, setQInput] = useState(saved?.q ?? '')
  const [q, setQ] = useState(saved?.q ?? '')
  const [activeTags, setActiveTags] = useState<string[]>(saved?.activeTags ?? [])
  const [favOnly, setFavOnly] = useState(saved?.favOnly ?? mode === 'favorites')
  const [layout, setLayout] = useState<'list' | 'grid'>(saved?.layout ?? 'list')
  const [tags, setTags] = useState<Tag[]>(() => usable(viewCache.get<Tag[]>(cs, 'tags'))?.data ?? [])
  const [list, setList] = useState<Load<ListData>>({ state: 'loading' })
  const [listFresh, setListFresh] = useState<Freshness>({ state: 'fresh' })
  const [rev, setRev] = useState(0)
  const [selection, setSelection] = useState<Set<number>>(new Set())
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const [dialog, setDialog] = useState<Dialogs | null>(null)
  const [confirm, setConfirm] = useState<Confirm | null>(null)
  const [confirmBusy, setConfirmBusy] = useState(false)
  const [confirmError, setConfirmError] = useState('')
  const [drag, setDrag] = useState<Drag | null>(null)
  const [carry, setCarry] = useState<Carry | null>(null)
  const [announce, setAnnounce] = useState('')
  const [roving, setRoving] = useState(0)
  const seq = useRef(0)
  const initialised = useRef(saved !== undefined || cachedTree !== undefined)
  const restoreScroll = useRef(saved?.scrollY ?? 0)

  const roots = tree.state === 'ready' ? tree.data : []
  const selected = selectedId === 0 || findFolder(roots, selectedId) ? selectedId : 0
  const selectedFolder = selected > 0 ? findFolder(roots, selected) : undefined
  const searching = q !== ''
  const canMove = canWrite && selected > 0 && !searching

  /**
   * Access errors end the saved view: a 401 already cleared the whole cache; a shared
   * folder answering 403/404 lost its access, so its contents are dropped and hidden.
   */
  const accessLost = useCallback((err: unknown) => {
    if (!(err instanceof ApiError)) return false
    if (err.status === 401) return true
    if (!isPrivate && (err.status === 403 || err.status === 404)) {
      viewCache.dropScope(cs)
      return true
    }
    return false
  }, [cs, isPrivate])

  const loadTree = useCallback(async () => {
    const ticket = viewCache.ticket(cs)
    setTreeFresh((f) => (f.state === 'fresh' ? f : { state: 'updating' }))
    try {
      const d = await api.folders()
      const nodes = d.folders ?? []
      viewCache.set(cs, 'tree', nodes, ticket, 1)
      setTree({ state: 'ready', data: nodes })
      setTreeFresh({ state: 'fresh' })
      if (!initialised.current) {
        initialised.current = true
        setExpanded(new Set(nodes.filter((n) => n.type === 'folder').map((n) => n.id)))
      }
    } catch (err) {
      if (isCancelled(err)) return
      if (accessLost(err)) {
        setTree({ state: 'error', message: serverMessage(err) })
        setList({ state: 'loading' })
        return
      }
      setTree((prev) => {
        if (prev.state === 'ready') {
          setTreeFresh({ state: 'stale', at: Date.now(), message: serverMessage(err) })
          return prev
        }
        return { state: 'error', message: serverMessage(err) }
      })
    }
  }, [api, cs, accessLost])

  const loadTags = useCallback(async () => {
    const ticket = viewCache.ticket(cs)
    try {
      const t = (await api.tags()).tags ?? []
      viewCache.set(cs, 'tags', t, ticket, 1)
      setTags(t)
    } catch {
      // Tag chips are optional; the list and search still work without them.
    }
  }, [api, cs])

  /** After a change: saved lists of this collection are stale and in-flight reads are discarded. */
  const refresh = useCallback(() => {
    viewCache.mutated(cs)
    void loadTree()
    void loadTags()
    setRev((r) => r + 1)
  }, [cs, loadTree, loadTags])

  /** Revalidation without a change (focus, interval): keeps showing the saved view meanwhile. */
  const revalidate = useCallback(() => {
    void loadTree()
    void loadTags()
    setRev((r) => r + 1)
  }, [loadTree, loadTags])

  // Server-side sync writes (Floccus) are noticed on focus and on a bounded interval.
  useEffect(() => {
    let last = Date.now()
    const maybe = () => {
      if (document.visibilityState !== 'visible' || Date.now() - last < 15_000) return
      last = Date.now()
      revalidate()
    }
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') {
        last = Date.now()
        revalidate()
      }
    }, REFRESH_INTERVAL_MS)
    window.addEventListener('focus', maybe)
    document.addEventListener('visibilitychange', maybe)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener('focus', maybe)
      document.removeEventListener('visibilitychange', maybe)
    }
  }, [revalidate])

  useEffect(() => {
    void loadTree()
    void loadTags()
  }, [loadTree, loadTags])

  // Debounce the search box.
  useEffect(() => {
    const t = setTimeout(() => setQ(qInput.trim()), 250)
    return () => clearTimeout(t)
  }, [qInput])

  const tagKey = activeTags.join('\u0000')
  // Until the tree confirms it, a restored folder is requested as saved: the list request
  // runs in parallel with the tree instead of after it. A folder that no longer exists
  // falls back to All bookmarks once the tree arrives.
  const listFolder = searching ? 0 : tree.state === 'ready' ? selected : selectedId
  const listKey = `list|${listFolder}|${q}|${tagKey}|${favOnly ? 1 : 0}`
  const loadList = useCallback(
    async (pages: number, opts: { more?: boolean } = {}) => {
      const mine = ++seq.current
      const ticket = viewCache.ticket(cs)
      const cached = opts.more ? undefined : usable(viewCache.get<ListData>(cs, listKey))
      if (!opts.more) {
        const same = listKeyRef.current === listKey
        listKeyRef.current = listKey
        if (cached) {
          setList({ state: 'ready', data: cached.data })
          setListFresh({ state: 'updating' })
        } else if (!same) {
          // Another folder or filter: never show the previous rows under the new heading.
          setList({ state: 'loading' })
          setListFresh({ state: 'fresh' })
        }
      }
      const want = opts.more ? 1 : Math.max(1, cached?.data.pages ?? pages)
      const first = opts.more ? pages - 1 : 0
      try {
        const filter = { folder: listFolder, q, tags: tagKey ? tagKey.split('\u0000') : undefined, favorite: favOnly ? true : undefined, position: listFolder > 0 }
        const answers = await Promise.all(Array.from({ length: want }, (_, i) => api.listBookmarks({ ...filter, page: first + i })))
        if (mine !== seq.current) return
        const fetched = answers.flatMap((r) => r.items)
        const hasMore = answers[answers.length - 1].hasMore
        setList((prev) => {
          const items = opts.more && prev.state === 'ready' ? [...prev.data.items, ...fetched] : fetched
          const data = { items, hasMore, pages: first + want }
          viewCache.set(cs, listKey, data, ticket, items.length)
          return { state: 'ready', data }
        })
        setListFresh({ state: 'fresh' })
      } catch (err) {
        if (mine !== seq.current || isCancelled(err)) return
        if (accessLost(err)) {
          setList({ state: 'error', message: serverMessage(err) })
          setListFresh({ state: 'fresh' })
          return
        }
        // A network failure is not an empty folder, and not a successful refresh.
        if (cached && !opts.more) setListFresh({ state: 'stale', at: cached.at, message: serverMessage(err) })
        else setList({ state: 'error', message: serverMessage(err) })
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [api, cs, listKey, accessLost],
  )
  const listKeyRef = useRef('')
  const page = useRef(1)
  useEffect(() => {
    if (tree.state === 'error') return
    void loadList(1).then(() => {
      if (restoreScroll.current > 0) {
        const y = restoreScroll.current
        restoreScroll.current = 0
        requestAnimationFrame(() => window.scrollTo(0, y))
      }
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadList, rev])
  useEffect(() => {
    if (list.state === 'ready') page.current = list.data.pages
  }, [list])

  // Remember where the user was, for a warm return in this session.
  const viewRef = useRef<ViewState | null>(null)
  viewRef.current = { selectedId: selected, expanded: [...expanded], layout, favOnly, activeTags, q: qInput, scrollY: 0 }
  useEffect(() => {
    const t = viewCache.ticket(cs)
    viewCache.set(cs, viewKey, viewRef.current, { ...t })
  }, [cs, viewKey, selected, expanded, layout, favOnly, activeTags, qInput])
  useEffect(() => {
    return () => {
      if (viewRef.current) viewCache.set(cs, viewKey, { ...viewRef.current, scrollY: window.scrollY }, viewCache.ticket(cs))
    }
  }, [cs, viewKey])

  // The server returns a folder's bookmarks in sync order (sort=position).
  const shown = useMemo(() => (list.state === 'ready' ? list.data.items : []), [list])

  // Drop selections that are no longer on screen.
  useEffect(() => {
    setSelection((prev) => {
      const present = new Set(shown.map((b) => b.id))
      const next = new Set([...prev].filter((id) => present.has(id)))
      return next.size === prev.size ? prev : next
    })
  }, [shown])

  const folderChoices = useMemo(
    () => visibleFolders(roots, new Set(allIds(roots))).map((r) => ({ id: r.node.id, path: folderPath(roots, r.node.id) })),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [tree],
  )

  async function act(fn: () => Promise<string | void>) {
    setError('')
    setNotice('')
    try {
      const done = await fn()
      if (done) setNotice(done)
    } catch (err) {
      if (!isCancelled(err)) setError(serverMessage(err))
    } finally {
      // Always show what the server holds now: a rejected change leaves the view as it was.
      refresh()
    }
  }

  const titleOf = (id: number) => findFolder(roots, id)?.node.title ?? 'the folder'

  function moveBookmarks(ids: number[], dest: number) {
    if (!canMove || ids.length === 0 || dest === selected) return
    return act(async () => {
      await api.bulkMove(ids, selected, dest)
      setSelection(new Set())
      return `Moved ${plural(ids.length, 'bookmark')} to ${titleOf(dest)}.`
    })
  }

  function moveFolder(id: number, dest: number) {
    const me = findFolder(roots, id)
    if (!canWrite || !me || id === dest || descendantIds(me.node).has(dest)) return
    return act(async () => {
      await api.updateFolder(id, { parentId: dest })
      setExpanded((e) => new Set(e).add(dest))
      return `Moved ${me.node.title} into ${titleOf(dest)}.`
    })
  }

  /** A folder's children as the server orders them: folders and bookmarks mixed, as browsers sync them. */
  async function mixedChildren(parent: number): Promise<ChildRef[]> {
    return (await api.children(parent)).folders.map((c) => ({ type: c.type, id: c.id }))
  }

  function reorder(parent: number, moved: ChildRef[], target: ChildRef, where: 'before' | 'after') {
    return act(async () => {
      const current = await mixedChildren(parent)
      const next = placeRefs(current, moved, target, where)
      if (sameOrder(current, next)) return
      await api.reorder(parent, next)
      return 'Order saved.'
    })
  }

  function placeFolderNear(id: number, targetId: number, where: 'before' | 'after') {
    const me = findFolder(roots, id)
    const t = findFolder(roots, targetId)
    if (!me || !t || id === targetId || descendantIds(me.node).has(targetId)) return
    if (me.parentId === t.parentId) return reorder(t.parentId, [{ type: 'folder', id }], { type: 'folder', id: targetId }, where)
    return act(async () => {
      await api.updateFolder(id, { parentId: t.parentId })
      const mine: ChildRef = { type: 'folder', id }
      const base = (await mixedChildren(t.parentId)).filter((c) => !(c.type === 'folder' && c.id === id))
      await api.reorder(t.parentId, placeRefs([...base, mine], [mine], { type: 'folder', id: targetId }, where))
      return `Moved ${me.node.title}.`
    })
  }

  // ---- pointer drag and drop ----
  function dragBookmark(id: number, e: DragEvent) {
    const ids = selection.has(id) ? shown.filter((b) => selection.has(b.id)).map((b) => b.id) : [id]
    setDrag({ kind: 'bookmarks', ids })
    e.dataTransfer?.setData('text/plain', ids.join(','))
    if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
  }
  function dragFolder(id: number, e: DragEvent) {
    setDrag({ kind: 'folder', id })
    e.dataTransfer?.setData('text/plain', `folder:${id}`)
    if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
  }
  function dropOnFolder(id: number, where: Drop) {
    const d = drag
    setDrag(null)
    if (!d) return
    if (d.kind === 'bookmarks') return void moveBookmarks(d.ids, id)
    if (where === 'into') return void moveFolder(d.id, id)
    void placeFolderNear(d.id, id, where)
  }
  function dropOnBookmark(id: number, where: Drop) {
    const d = drag
    setDrag(null)
    if (!d || d.kind !== 'bookmarks' || !canMove || where === 'into') return
    void reorder(selected, d.ids.map((i) => ({ type: 'bookmark', id: i })), { type: 'bookmark', id }, where)
  }

  // ---- keyboard: pick up, choose a folder, drop; Alt+arrows reorder ----
  function pickUp(drag: Drag, targets: number[], what: string) {
    if (targets.length === 0) return setAnnounce('There is no folder to move to.')
    setCarry({ drag, targets, index: -1 })
    setAnnounce(`Picked up ${what}. Use the arrow keys to choose a folder, Enter to drop, Escape to cancel.`)
  }

  function startBookmarkPickUp(id: number) {
    if (!canWrite) return
    if (!canMove) return setAnnounce(searching ? 'Clear the search to move bookmarks.' : 'Open a folder to move bookmarks.')
    const ids = selection.has(id) ? shown.filter((b) => selection.has(b.id)).map((b) => b.id) : [id]
    const targets = visibleFolders(roots, expanded).filter((r) => r.node.id !== selected).map((r) => r.node.id)
    pickUp({ kind: 'bookmarks', ids }, targets, plural(ids.length, 'bookmark'))
  }

  function startFolderPickUp(id: number) {
    const me = findFolder(roots, id)
    if (!canWrite || !me) return
    if (isPrivate && me.parentId === ROOT) return setAnnounce('This folder cannot be moved.')
    const banned = descendantIds(me.node).add(id)
    const targets = visibleFolders(roots, expanded).filter((r) => !banned.has(r.node.id) && r.node.id !== me.parentId).map((r) => r.node.id)
    pickUp({ kind: 'folder', id }, targets, `folder ${me.node.title}`)
  }

  function carryKey(e: KeyboardEvent) {
    if (!carry) return
    const n = carry.targets.length
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      const index = e.key === 'ArrowDown' ? (carry.index + 1) % n : carry.index <= 0 ? n - 1 : carry.index - 1
      setCarry({ ...carry, index })
      setAnnounce(`Move to ${titleOf(carry.targets[index])}. Press Enter to drop, Escape to cancel.`)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (carry.index < 0) return setAnnounce('Choose a destination folder with the arrow keys first.')
      const dest = carry.targets[carry.index]
      const d = carry.drag
      setCarry(null)
      setAnnounce('')
      if (d.kind === 'bookmarks') void moveBookmarks(d.ids, dest)
      else void moveFolder(d.id, dest)
    } else if (e.key === 'Escape' || e.key === 'Tab') {
      if (e.key === 'Escape') e.preventDefault()
      setCarry(null)
      setAnnounce('Move cancelled.')
    }
  }

  function focusSibling(current: HTMLElement, selector: string, step: number) {
    const all = Array.from(current.closest('[data-keynav]')?.querySelectorAll<HTMLElement>(selector) ?? [])
    const next = all[all.indexOf(current) + step]
    next?.focus()
  }

  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (carry) return carryKey(e)
    const t = e.target as HTMLElement
    const row = t.closest<HTMLElement>('[data-bm-id]')
    const item = t.closest<HTMLElement>('[data-folder-id]')
    if (row && t === row) {
      const id = Number(row.dataset.bmId)
      if (e.key === ' ') {
        e.preventDefault()
        startBookmarkPickUp(id)
      } else if (e.altKey && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
        e.preventDefault()
        if (!canMove) return
        const at = shown.findIndex((b) => b.id === id)
        const other = shown[at + (e.key === 'ArrowDown' ? 1 : -1)]
        if (other) void reorder(selected, [{ type: 'bookmark', id }], { type: 'bookmark', id: other.id }, e.key === 'ArrowDown' ? 'after' : 'before')
      } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        focusSibling(row, '[data-bm-id]', e.key === 'ArrowDown' ? 1 : -1)
      }
    } else if (item && t === item) {
      const id = Number(item.dataset.folderId)
      const me = id > 0 ? findFolder(roots, id) : undefined
      if (e.altKey && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
        e.preventDefault()
        if (!canWrite || !me) return
        const parent = me.parentId === ROOT ? roots : (findFolder(roots, me.parentId)?.node.children ?? [])
        const sibs = folderChildren({ children: parent })
        const other = sibs[sibs.findIndex((s) => s.id === id) + (e.key === 'ArrowDown' ? 1 : -1)]
        if (other) void reorder(me.parentId, [{ type: 'folder', id }], { type: 'folder', id: other.id }, e.key === 'ArrowDown' ? 'after' : 'before')
      } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        focusSibling(item, '[data-folder-id]', e.key === 'ArrowDown' ? 1 : -1)
      } else if (e.key === 'ArrowRight' && me && folderChildren(me.node).length > 0 && !expanded.has(id)) {
        e.preventDefault()
        toggle(id)
      } else if (e.key === 'ArrowLeft' && me && expanded.has(id)) {
        e.preventDefault()
        toggle(id)
      } else if (e.key === 'Enter') {
        e.preventDefault()
        selectFolder(id)
      } else if (e.key === ' ') {
        e.preventDefault()
        if (id > 0) startFolderPickUp(id)
      }
    }
  }

  function toggle(id: number) {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  function selectFolder(id: number) {
    setSelectedId(id)
    setSelection(new Set())
  }

  async function runConfirm() {
    if (!confirm) return
    setConfirmBusy(true)
    setConfirmError('')
    try {
      if (confirm.kind === 'bookmark') {
        await api.deleteBookmark(confirm.bookmark.id)
        setNotice(`Moved “${confirm.bookmark.title}” to Trash.`)
      } else {
        await api.deleteFolder(confirm.id)
        if (selectedId === confirm.id) setSelectedId(0)
        setNotice(`Moved folder “${confirm.title}” to Trash.`)
      }
      setError('')
      setConfirm(null)
      refresh()
    } catch (err) {
      if (!isCancelled(err)) setConfirmError(serverMessage(err))
      else setConfirm(null)
    } finally {
      setConfirmBusy(false)
    }
  }

  const canEditFolder = canWrite && selectedFolder !== undefined && !(isPrivate && selectedFolder.parentId === ROOT)
  const heading = searching ? 'Search results' : selectedFolder ? selectedFolder.node.title : 'All bookmarks'
  const target = carry && carry.index >= 0 ? carry.targets[carry.index] : null
  const carriedBookmarks = new Set(carry?.drag.kind === 'bookmarks' ? carry.drag.ids : [])
  const items = shown
  const rovingId = items.some((b) => b.id === roving) ? roving : (items[0]?.id ?? 0)
  const exportName = selectedFolder ? selectedFolder.node.title : 'all bookmarks'
  const stale = treeFresh.state === 'stale' ? treeFresh : listFresh.state === 'stale' ? listFresh : null
  const updating = !stale && (treeFresh.state === 'updating' || listFresh.state === 'updating')

  return (
    <div className="organizer" onKeyDown={onKeyDown}>
      <section className="scopes" aria-label="Collections">
        {scopes.map((s) => (
          <button key={s.key} type="button" className={s.key === active.key ? 'scope active' : 'scope'} aria-pressed={s.key === active.key} onClick={() => setActive(s.key)}>{s.label}</button>
        ))}
        {shareError && <span className="muted small">{shareError}</span>}
      </section>

      {notice && (
        <p className="notice" role="status">
          {notice}
          <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
        </p>
      )}
      {error && (
        <p className="error" role="alert">
          {error}{' '}
          <button type="button" className="link-button" onClick={() => setError('')} aria-label="Dismiss error">Dismiss</button>
        </p>
      )}
      {active.readOnly && <p className="note" role="note">This shared folder is view-only. You can browse, search, export and mark favorites, but nothing here can be changed.</p>}

      {tree.state === 'loading' && <Busy label="Loading your folders…" />}
      {tree.state === 'error' && (
        <div className="error" role="alert">
          Your folders could not be loaded: {tree.message}{' '}
          <button type="button" className="btn outline small" onClick={refresh}>Try again</button>
        </div>
      )}

      {tree.state === 'ready' && (
        <div className="ws-card glass">
          <div className="ws-toolbar">
            <input
              type="search"
              className="ws-search"
              data-tour="bookmark-search"
              aria-label="Search bookmarks"
              placeholder="Search bookmarks…"
              value={qInput}
              onChange={(e) => setQInput(e.target.value)}
            />
            <SyncStatus updating={updating} stale={stale} onRetry={revalidate} />
            <div className="seg" role="group" aria-label="Layout" data-tour="bookmark-layout">
              <button type="button" className="icon-btn" aria-label="List view" aria-pressed={layout === 'list'} onClick={() => setLayout('list')}><ListIcon /></button>
              <button type="button" className="icon-btn" aria-label="Grid view" aria-pressed={layout === 'grid'} onClick={() => setLayout('grid')}><GridIcon /></button>
            </div>
            {canWrite && <button type="button" className="btn outline" onClick={() => setDialog({ kind: 'new-folder' })}>New folder</button>}
            {canWrite && <button type="button" className="btn primary" data-tour="bookmark-new" onClick={() => setDialog({ kind: 'new-bookmark' })}>New bookmark</button>}
          </div>
          <div className="ws-subtools">
            {mode !== 'favorites' && <button type="button" className="btn ghost small" aria-pressed={favOnly} onClick={() => setFavOnly((v) => !v)}>Favorites only</button>}
            {canWrite && <button type="button" className="btn ghost small" onClick={() => setDialog({ kind: 'import' })}>Import</button>}
            <button type="button" className="btn ghost small" onClick={() => setDialog({ kind: 'export' })}>Export</button>
            {canEditFolder && <button type="button" className="btn ghost small" onClick={() => setDialog({ kind: 'rename-folder' })}>Rename folder</button>}
            {canEditFolder && <button type="button" className="btn ghost small" onClick={() => setConfirm({ kind: 'folder', id: selected, title: selectedFolder!.node.title })}>Delete folder</button>}
            {canEditFolder && isPrivate && <button type="button" className="btn ghost small" onClick={() => setDialog({ kind: 'share' })}>Share folder</button>}
          </div>
          <LinkChecks
            api={api}
            client={client}
            bookmarkIds={shown.filter((b) => selection.has(b.id)).map((b) => b.id)}
            canSubmit={canWrite}
            onNotice={setNotice}
          />

          {mode === 'link-checks' && (
            <p className="note" role="note">Select up to 50 bookmarks with their checkboxes, then choose Check links. Checks only reach public addresses, and exclusions skip the domains or ranges you list.</p>
          )}
          {(
            <div className="ws-panes" data-keynav>
              <div className="pane-tree" data-tour="folder-tree">
                <FolderTree
                  roots={roots}
                  expanded={expanded}
                  selected={selected}
                  onSelect={selectFolder}
                  onToggle={toggle}
                  canEdit={canWrite}
                  fixedRoots={isPrivate}
                  drag={drag}
                  onDragStart={dragFolder}
                  onDragEnd={() => setDrag(null)}
                  onDrop={dropOnFolder}
                  target={target}
                  carrying={carry?.drag.kind === 'folder' ? carry.drag.id : null}
                />
              </div>
              <section className="pane-list" aria-label={heading} data-tour="bookmark-list">
                <div className="pane-head">
                  <h2>{heading}</h2>
                  {list.state === 'ready' && <p className="muted small">{plural(items.length, 'bookmark')}{list.data.hasMore ? ' loaded' : ''}</p>}
                </div>
                {tags.length > 0 && (
                  <div className="tag-bar" role="group" aria-label="Filter by tag">
                    {tags.map((t) => (
                      <button
                        key={t.name}
                        type="button"
                        className="tag-chip"
                        aria-pressed={activeTags.includes(t.name)}
                        onClick={() => setActiveTags((cur) => (cur.includes(t.name) ? cur.filter((x) => x !== t.name) : [...cur, t.name]))}
                      >
                        {t.name} <span className="count">{t.count}</span>
                      </button>
                    ))}
                  </div>
                )}
                {selection.size > 0 && (
                  <p className="selection-bar">
                    {plural(selection.size, 'bookmark')} selected
                    <button type="button" className="link-button" onClick={() => setSelection(new Set())}>Clear selection</button>
                  </p>
                )}
                {list.state === 'loading' && <Busy label="Loading bookmarks…" />}
                {list.state === 'error' && (
                  <div className="error" role="alert">
                    Bookmarks could not be loaded: {list.message}{' '}
                    <button type="button" className="btn outline small" onClick={() => void loadList(1)}>Try again</button>
                  </div>
                )}
                {list.state === 'ready' && items.length === 0 && (
                  <p className="muted">{searching || activeTags.length > 0 || favOnly ? 'No bookmarks match.' : 'No bookmarks here yet.'}</p>
                )}
                {list.state === 'ready' && items.length > 0 && (
                  <BookmarkList
                    items={items}
                    layout={layout}
                    canEdit={canWrite}
                    canMove={canMove}
                    selection={selection}
                    onSelect={(id, on) => setSelection((cur) => {
                      const next = new Set(cur)
                      if (on) next.add(id)
                      else next.delete(id)
                      return next
                    })}
                    onEdit={(b) => setDialog({ kind: 'edit-bookmark', bookmark: b })}
                    onDelete={(b) => setConfirm({ kind: 'bookmark', bookmark: b })}
                    onFavorite={(b) => void act(async () => { await api.setFavorite(b.id, !b.favorite) })}
                    onDragStart={dragBookmark}
                    onDragEnd={() => setDrag(null)}
                    onDrop={dropOnBookmark}
                    dragging={drag?.kind === 'bookmarks'}
                    rovingId={rovingId}
                    onRove={setRoving}
                    carried={carriedBookmarks}
                    iconUrl={(id) => api.iconUrl(id)}
                  />
                )}
                {list.state === 'ready' && list.data.hasMore && (
                  <button type="button" className="btn outline" onClick={() => void loadList(page.current + 1, { more: true })}>Load more</button>
                )}
                {canWrite && <p className="muted small help">{HELP}</p>}
              </section>
            </div>
          )}
        </div>
      )}
      <p className="visually-hidden" aria-live="polite" data-testid="announcer">{announce}</p>

      {dialog?.kind === 'new-bookmark' && (
        <BookmarkDialog
          folders={folderChoices}
          initialFolder={selected > 0 ? selected : (folderChoices[0]?.id ?? 0)}
          onClose={() => setDialog(null)}
          onSave={async (v) => {
            await api.createBookmark({ url: v.url, title: v.title, folders: [v.folder], tags: v.tags })
            setDialog(null)
            setError('')
            setNotice('Bookmark saved.')
            refresh()
          }}
        />
      )}
      {dialog?.kind === 'edit-bookmark' && (
        <BookmarkDialog
          bookmark={dialog.bookmark}
          folders={folderChoices}
          initialFolder={0}
          onClose={() => setDialog(null)}
          onSave={async (v) => {
            await api.updateBookmark(dialog.bookmark.id, { title: v.title, url: v.url, tags: v.tags })
            setDialog(null)
            setError('')
            setNotice('Bookmark saved.')
            refresh()
          }}
        />
      )}
      {dialog?.kind === 'new-folder' && (
        <FolderDialog
          onClose={() => setDialog(null)}
          onSave={async (name) => {
            await api.createFolder(selected > 0 ? selected : ROOT, name)
            if (selected > 0) setExpanded((e) => new Set(e).add(selected))
            setDialog(null)
            setError('')
            setNotice('Folder created.')
            refresh()
          }}
        />
      )}
      {dialog?.kind === 'rename-folder' && selectedFolder && (
        <FolderDialog
          initial={selectedFolder.node.title}
          onClose={() => setDialog(null)}
          onSave={async (name) => {
            await api.updateFolder(selected, { title: name })
            setDialog(null)
            setError('')
            setNotice('Folder renamed.')
            refresh()
          }}
        />
      )}
      {dialog?.kind === 'import' && (
        <ImportDialog
          api={api}
          folder={selected}
          folderName={selectedFolder ? selectedFolder.node.title : 'the top level'}
          onClose={() => setDialog(null)}
          onDone={(n) => {
            setDialog(null)
            setError('')
            setNotice(`Imported ${plural(n, 'bookmark')}.`)
            refresh()
          }}
        />
      )}
      {dialog?.kind === 'export' && (
        <ExportDialog
          api={api}
          folder={selected}
          folderName={exportName}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null)
            setNotice('Export downloaded.')
          }}
        />
      )}
      {dialog?.kind === 'share' && selectedFolder && (
        <ShareDialog
          api={api}
          folderId={selected}
          folderName={selectedFolder.node.title}
          onClose={() => setDialog(null)}
          onChanged={setNotice}
        />
      )}
      {confirm && (
        <ConfirmDialog
          title="Move to Trash?"
          message={confirm.kind === 'bookmark' ? `“${confirm.bookmark.title}” will move to Trash. You can restore it for 30 days.` : `The folder “${confirm.title}” and everything in it will move to Trash. You can restore it for 30 days.`}
          confirm="Move to Trash"
          busy={confirmBusy}
          error={confirmError}
          onConfirm={runConfirm}
          onCancel={() => {
            setConfirm(null)
            setConfirmError('')
          }}
        />
      )}
    </div>
  )
}

/**
 * The saved-view indicator: a saved view is shown at once and revalidated in the
 * background. A failed refresh says so (and when the view was saved) instead of
 * pretending the content is current.
 */
function SyncStatus({ updating, stale, onRetry }: { updating: boolean; stale: { at: number; message: string } | null; onRetry: () => void }) {
  if (stale) {
    const at = new Date(stale.at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
    return (
      <p className="sync-status stale" role="status" data-testid="sync-status">
        <span className="dot" aria-hidden="true" />
        <span>Couldn’t refresh. Showing the view saved at {at}.</span>
        <button type="button" className="link-button" onClick={onRetry}>Retry</button>
      </p>
    )
  }
  if (!updating) return null
  return (
    <p className="sync-status" role="status" data-testid="sync-status">
      <span className="spinner" aria-hidden="true" />
      <span>Showing saved view · Updating…</span>
    </p>
  )
}

function allIds(nodes: TreeNode[]): number[] {
  return nodes.flatMap((n) => (n.type === 'folder' ? [n.id, ...allIds(n.children ?? [])] : []))
}
