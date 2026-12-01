import { useEffect, useMemo, useState } from 'react'
import { WorkspaceApi, type Client, type Share } from '../api'
import { viewCache } from '../viewCache'

const SCOPES = 'scopes'

export interface Scope {
  key: string
  label: string
  share?: Share
  /** A view-only share: nothing may change, but favorites still work. */
  readOnly: boolean
}

/** The collections the user can open: their own and incoming shares. */
export function useScopes(client: Client, opts: { sharedOnly?: boolean } = {}) {
  // A warm return starts from the shares and the collection last shown in this session.
  const cached = viewCache.get<Share[]>(SCOPES, 'shares')
  const viewKey = `view|active|${opts.sharedOnly ? 'shared' : 'all'}`
  const [shares, setShares] = useState<Share[]>(cached?.data ?? [])
  const [shareError, setShareError] = useState('')
  const [sharesLoaded, setSharesLoaded] = useState(cached !== undefined)
  const [activeKey, setActiveKeyState] = useState(() => viewCache.get<string>(SCOPES, viewKey)?.data ?? 'private')
  const setActiveKey = (key: string) => {
    viewCache.set(SCOPES, viewKey, key, viewCache.ticket(SCOPES))
    setActiveKeyState(key)
  }

  useEffect(() => {
    let live = true
    const ticket = viewCache.ticket(SCOPES)
    new WorkspaceApi(client)
      .incomingShares()
      .then((d) => {
        if (!live) return
        const list = d.shares ?? []
        viewCache.set(SCOPES, 'shares', list, ticket)
        // A share that disappeared takes its cached contents with it.
        for (const old of cached?.data ?? []) if (!list.some((s) => s.id === old.id)) viewCache.dropScope(`share-${old.id}`)
        setShares(list)
        setSharesLoaded(true)
      })
      .catch(() => { if (live) { setShareError('Shared folders could not be loaded.'); setSharesLoaded(true) } })
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client])

  const scopes = useMemo<Scope[]>(
    () => [
      ...(opts.sharedOnly ? [] : [{ key: 'private', label: 'My bookmarks', readOnly: false }]),
      ...shares.map((s) => ({
        key: `share-${s.id}`,
        label: `${s.folderTitle} (${s.mode === 'view' ? 'view-only' : 'can edit'})`,
        share: s,
        readOnly: s.mode === 'view',
      })),
    ],
    [shares, opts.sharedOnly],
  )
  // With sharedOnly and no shares there is no scope: `empty` is set and callers show
  // an empty state instead of the placeholder.
  const active: Scope = scopes.find((s) => s.key === activeKey) ?? scopes[0] ?? { key: 'none', label: '', readOnly: true }
  const api = useMemo(() => new WorkspaceApi(client, active.share?.id), [client, active.share?.id])
  return { scopes, active, setActive: setActiveKey, api, shareError, sharesLoaded, empty: scopes.length === 0 }
}
