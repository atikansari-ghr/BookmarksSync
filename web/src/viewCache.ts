// Session-memory cache for workspace views (safe cached return).
//
// Bookmark contents are kept only in this module's memory: never in localStorage,
// sessionStorage, IndexedDB or the HTTP cache, so nothing survives a reload, a new tab
// or a browser restart. Entries are bound to one signed-in session: the owner key is the
// user id, the server session id and the role, and any change (sign-out, account switch,
// a new session, promotion or demotion) clears everything. A 401 clears everything; a
// 403/404 from a shared folder drops that share's entries.
//
// Every write carries the generation and the scope epoch read when its request started.
// clear() bumps the generation and a mutation bumps the scope's epoch, so a response that
// was in flight across a sign-out, account switch or newer change is discarded instead of
// repopulating the cache.

export interface CacheEntry<T> {
  data: T
  /** Epoch milliseconds when the server answered. */
  at: number
}

export interface Ticket {
  generation: number
  epoch: number
}

/** Bounds: entries, and total weight (roughly the number of bookmarks held). */
export const MAX_ENTRIES = 80
export const MAX_WEIGHT = 20_000
/** How often a mounted view revalidates while the page is visible (server-side sync writes). */
export const REFRESH_INTERVAL_MS = 60_000
/** Shared-folder content older than this is not shown when it cannot be revalidated. */
export const SHARED_STALE_MS = 5 * 60_000

type Stored = CacheEntry<unknown> & { weight: number }

export class ViewCache {
  private owner = ''
  private entries = new Map<string, Stored>()
  private weight = 0
  private epochs = new Map<string, number>()
  private gen = 0

  /** Binds the cache to a session; a different (or no) session clears it. */
  bind(owner: string) {
    if (owner === this.owner) return
    this.clear()
    this.owner = owner
  }

  get boundTo() {
    return this.owner
  }

  get generation() {
    return this.gen
  }

  /** Forgets everything and invalidates every in-flight request. */
  clear() {
    this.entries.clear()
    this.epochs.clear()
    this.weight = 0
    this.gen++
  }

  /** Captured when a request starts; pass it back to set(). */
  ticket(scope: string): Ticket {
    return { generation: this.gen, epoch: this.epochs.get(scope) ?? 0 }
  }

  get<T>(scope: string, key: string): CacheEntry<T> | undefined {
    const k = scope + '\u0000' + key
    const e = this.entries.get(k)
    if (!e) return undefined
    // Least recently used goes first: re-insert on read.
    this.entries.delete(k)
    this.entries.set(k, e)
    return { data: e.data as T, at: e.at }
  }

  /** Stores data unless the session or the scope changed since the ticket was taken. */
  set<T>(scope: string, key: string, data: T, t: Ticket, weight = 1): boolean {
    if (!this.owner || t.generation !== this.gen || t.epoch !== (this.epochs.get(scope) ?? 0)) return false
    const k = scope + '\u0000' + key
    const old = this.entries.get(k)
    if (old) {
      this.weight -= old.weight
      this.entries.delete(k)
    }
    const w = Math.max(1, weight)
    this.entries.set(k, { data, at: Date.now(), weight: w })
    this.weight += w
    for (const [key2, e] of this.entries) {
      if (this.entries.size <= MAX_ENTRIES && this.weight <= MAX_WEIGHT) break
      if (key2 === k) continue
      this.entries.delete(key2)
      this.weight -= e.weight
    }
    return true
  }

  /**
   * A change in this scope: in-flight reads are discarded and content entries whose key
   * starts with one of the prefixes are dropped (all content when none are given). View
   * state such as the selected folder is kept.
   */
  mutated(scope: string, ...prefixes: string[]) {
    this.epochs.set(scope, (this.epochs.get(scope) ?? 0) + 1)
    const head = scope + '\u0000'
    for (const [k, e] of this.entries) {
      if (!k.startsWith(head)) continue
      const key = k.slice(head.length)
      if (key.startsWith('view')) continue
      if (prefixes.length > 0 && !prefixes.some((p) => key.startsWith(p))) continue
      this.entries.delete(k)
      this.weight -= e.weight
    }
  }

  /** Drops everything held for a scope (access to a shared folder was lost). */
  dropScope(scope: string) {
    this.epochs.set(scope, (this.epochs.get(scope) ?? 0) + 1)
    const head = scope + '\u0000'
    for (const [k, e] of this.entries) {
      if (k.startsWith(head)) {
        this.entries.delete(k)
        this.weight -= e.weight
      }
    }
  }

  get size() {
    return this.entries.size
  }

  get totalWeight() {
    return this.weight
  }
}

/** The one cache for this page. */
export const viewCache = new ViewCache()

/** The cache owner for a session: user, server session and role. */
export function ownerKey(s: { user: { id: number; isAdmin: boolean }; session: { id: number } } | null): string {
  return s ? `${s.user.id}:${s.session.id}:${s.user.isAdmin ? 'admin' : 'user'}` : ''
}
