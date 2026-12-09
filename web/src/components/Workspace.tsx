import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ApiError, type SessionState } from '../api'
import type { WorkspaceKind } from '../appearance'
import { useApp } from '../context'
import { ADMIN_NAV, BOOKMARKS_NAV, workspaceOf, type NavKey } from '../shell/nav'
import { Footer } from './common'
import { BookmarkLogo } from './icons'
import { AlertBell } from './AlertBell'
import { Avatar } from './Avatar'
import { PROFILE_CHANGED } from '../sections/Profile'
import { PageHelp } from '../help/PageHelp'

/**
 * The signed-in frame for both workspaces (spec section 4): My Bookmarks and
 * Administration each get their own navigation, and only administrators see the
 * switch between them. The frame bootstraps the session (a signed-out visitor is
 * sent to sign-in, keeping the page as a deep link) and remembers an
 * administrator's last workspace. Hiding navigation is not access control: every
 * administration request is authorized by the server.
 */
export function Workspace({ current, title, subtitle, actions, children }: {
  current: NavKey
  title: string
  subtitle: string
  actions?: ReactNode
  children: ReactNode
}) {
  const { client, navigate, session, setSession, lastWorkspace, setLastWorkspace, notice, helpIntro, dismissHelpIntro } = useApp()
  const [shownNotice, setShownNotice] = useState(current === 'account' ? '' : notice)
  const [ready, setReady] = useState(session !== null)
  const [failed, setFailed] = useState(false)
  const [menuOpen, setMenuOpen] = useState(false)
  const menuButton = useRef<HTMLButtonElement>(null)
  const workspace = workspaceOf(current)

  useEffect(() => {
    if (session) return
    let live = true
    client
      .request<SessionState>('GET', '/api/v1/auth/session', undefined, { reauth: false })
      .then((s) => {
        if (!live) return
        setSession(s)
        setReady(true)
      })
      .catch((err) => {
        if (!live) return
        if (err instanceof ApiError && err.status === 401) {
          setSession(null)
          const here = window.location.pathname + window.location.search
          navigate('/auth/login?next=' + encodeURIComponent(here), { replace: true })
        } else setFailed(true)
      })
    return () => {
      live = false
    }
    // Check the server session once, on a fresh page load.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Remember an administrator's workspace once their settings are known.
  const isAdmin = session?.user.isAdmin === true
  useEffect(() => {
    if (!isAdmin || lastWorkspace === undefined || lastWorkspace === workspace) return
    setLastWorkspace(workspace)
    void client.request('PATCH', '/api/v1/me/settings', { 'ui.last-workspace': workspace }, { reauth: false }).catch(() => undefined)
  }, [client, isAdmin, lastWorkspace, workspace, setLastWorkspace])

  // Close the phone menu with Escape and return focus to its button.
  useEffect(() => {
    if (!menuOpen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setMenuOpen(false)
        menuButton.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [menuOpen])

  async function signOut() {
    try {
      await client.request('POST', '/api/v1/auth/logout', undefined, { reauth: false })
    } catch {
      // Already signed out: leave either way.
    }
    client.clear()
    setSession(null)
    navigate('/auth/login', { replace: true })
  }

  const go = (to: string) => (e: React.MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
    e.preventDefault()
    setMenuOpen(false)
    navigate(to)
  }

  if (!ready || !session) {
    return (
      <div className="shell" data-workspace={workspace}>
        <main className="ws-main shell-loading">
          {failed ? (
            <p className="error" role="alert">Your session could not be checked. Reload the page to try again.</p>
          ) : (
            <p className="muted" aria-busy="true">{workspace === 'admin' ? 'Loading administration…' : 'Loading your bookmarks…'}</p>
          )}
        </main>
      </div>
    )
  }

  const denied = workspace === 'admin' && !session.user.isAdmin
  const groups = workspace === 'admin' && !denied ? ADMIN_NAV : BOOKMARKS_NAV

  return (
    <div className={menuOpen ? 'shell menu-open' : 'shell'} data-workspace={denied ? 'bookmarks' : workspace}>
      <a className="skip-link" href="#ws-content">Skip to content</a>
      <aside className="shell-side surface">
        <div className="shell-brand-row">
          <p className="brand small">
            <BookmarkLogo size={26} />
            <span className="brand-name">BookmarksSync</span>
          </p>
          <button
            ref={menuButton}
            type="button"
            className="btn ghost small shell-menu-button"
            aria-expanded={menuOpen}
            aria-controls="shell-nav"
            onClick={() => setMenuOpen((v) => !v)}
          >
            {menuOpen ? 'Close menu' : 'Menu'}
          </button>
        </div>
        <div className="shell-drawer" id="shell-nav">
          {session.user.isAdmin && <WorkspaceSwitch current={workspace} go={go} />}
          <nav aria-label={workspace === 'admin' && !denied ? 'Administration' : 'Workspace'} className="shell-nav">
            {groups.map((g) => (
              <div className="nav-group" key={g.label}>
                {groups.length > 1 && <p className="nav-group-label">{g.label}</p>}
                {g.items.map((item) => (
                  <a
                    key={item.key}
                    href={item.to}
                    onClick={go(item.to)}
                    aria-current={item.key === current ? 'page' : undefined}
                    className={item.key === current ? 'ws-link active' : 'ws-link'}
                  >
                    {item.label}
                  </a>
                ))}
              </div>
            ))}
          </nav>
          <div className="ws-user">
            <p className="small muted">Signed in as <strong>{session.user.username}</strong>{session.user.isAdmin && <span className="role-badge">Admin</span>}</p>
            <button type="button" className="btn ghost small" onClick={signOut}>Sign out</button>
          </div>
        </div>
      </aside>
      <div className="ws-body">
        <header className="ws-head">
          <div className="ws-head-text">
            <p className="ws-eyebrow">{workspace === 'admin' && !denied ? 'Administration' : 'My Bookmarks'}</p>
            <h1>{denied ? 'Administrators only' : title}</h1>
            <p className="muted">{denied ? 'Your account does not have administration access.' : subtitle}</p>
          </div>
          {!denied && <div className="ws-head-actions"><PageHelp current={current} isAdmin={session.user.isAdmin} />{actions}<AlertBell /><HeaderAvatar onSignOut={() => void signOut()} /></div>}
        </header>
        <main id="ws-content" className="ws-main" tabIndex={-1}>
          {denied ? (
            <section className="ws-card surface" role="alert">
              <p>Administration is only available to administrator accounts.</p>
              <p><a href="/dashboard" onClick={go('/dashboard')}>Go to My Bookmarks</a></p>
            </section>
          ) : <>
            {helpIntro && current !== 'help' && (
              <aside className="help-intro surface" aria-label="Help & Guides">
                <p><strong>New: Help & Guides.</strong> Every screen has a Learn more guide, and some have a short Show me how walkthrough. Nothing starts on its own.</p>
                <span className="help-intro-actions">
                  <a className="btn outline small" href="/help" onClick={go('/help')}>Open Help & Guides</a>
                  <button type="button" className="btn ghost small" onClick={dismissHelpIntro}>Dismiss</button>
                </span>
              </aside>
            )}
            {shownNotice && (
              <p className="notice" role="status">
                {shownNotice}
                <button type="button" className="link-button" onClick={() => setShownNotice('')} aria-label="Dismiss message">Dismiss</button>
              </p>
            )}
            {children}
          </>}
        </main>
        <Footer />
      </div>
    </div>
  )
}

function WorkspaceSwitch({ current, go }: { current: WorkspaceKind; go: (to: string) => (e: React.MouseEvent) => void }) {
  return (
    <nav className="workspace-switch" aria-label="Switch workspace">
      <a href="/dashboard" onClick={go('/dashboard')} aria-current={current === 'bookmarks' ? 'page' : undefined}>My Bookmarks</a>
      <a href="/admin" onClick={go('/admin')} aria-current={current === 'admin' ? 'page' : undefined}>Administration</a>
    </nav>
  )
}

/** A titled card, the common building block of both workspaces. */
export function Panel({ title, intro, actions, children, id }: { title: string; intro?: ReactNode; actions?: ReactNode; children: ReactNode; id?: string }) {
  const hid = id ?? `panel-${title.toLowerCase().replace(/[^a-z0-9]+/g, '-')}`
  return (
    <section className="ws-card surface ws-panel" aria-labelledby={hid}>
      <div className="panel-head">
        <div>
          <h2 id={hid}>{title}</h2>
          {intro && <p className="muted small">{intro}</p>}
        </div>
        {actions && <div className="panel-actions">{actions}</div>}
      </div>
      {children}
    </section>
  )
}

/** Accessible grouped tabs for long settings screens. */
export function Tabs<T extends string>({ label, tabs, value, onChange }: { label: string; tabs: { value: T; label: string }[]; value: T; onChange: (v: T) => void }) {
  const refs = useRef<(HTMLButtonElement | null)[]>([])
  function onKey(e: React.KeyboardEvent, i: number) {
    let n = -1
    if (e.key === 'ArrowRight') n = (i + 1) % tabs.length
    else if (e.key === 'ArrowLeft') n = (i - 1 + tabs.length) % tabs.length
    else if (e.key === 'Home') n = 0
    else if (e.key === 'End') n = tabs.length - 1
    if (n < 0) return
    e.preventDefault()
    onChange(tabs[n].value)
    refs.current[n]?.focus()
  }
  return (
    <div className="tabs" role="tablist" aria-label={label}>
      {tabs.map((t, i) => (
        <button
          key={t.value}
          ref={(el) => { refs.current[i] = el }}
          type="button"
          role="tab"
          id={`tab-${t.value}`}
          aria-selected={t.value === value}
          aria-controls={`tabpanel-${t.value}`}
          tabIndex={t.value === value ? 0 : -1}
          className={t.value === value ? 'tab active' : 'tab'}
          onClick={() => onChange(t.value)}
          onKeyDown={(e) => onKey(e, i)}
        >
          {t.label}
        </button>
      ))}
    </div>
  )
}

export function TabPanel({ value, children }: { value: string; children: ReactNode }) {
  return <div role="tabpanel" id={`tabpanel-${value}`} aria-labelledby={`tab-${value}`} className="tab-panel">{children}</div>
}

/** Account pages listen for this to switch tabs when the menu targets the page already open. */
export const ACCOUNT_TAB = 'bookmarkssync:account-tab'

type ProfileMenuItem = { key: string; label: string; to?: string; action?: () => void }

/**
 * The signed-in account's round picture (or initials). It opens a small menu
 * with My profile, Appearance, Help and Sign out. The menu follows the menu
 * button pattern: arrow keys, Home and End move between items, Escape closes it
 * and returns focus to the picture, and a click outside or Tab closes it.
 */
function HeaderAvatar({ onSignOut }: { onSignOut: () => void }) {
  const { client, navigate, session } = useApp()
  const [photoUrl, setPhotoUrl] = useState<string | null>(null)
  const [fullName, setFullName] = useState('')
  const [open, setOpen] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const focusFirst = useRef<'first' | 'last' | null>(null)
  const menuId = useId()
  useEffect(() => {
    let live = true
    const load = () => {
      client.request<{ fullName?: string; photoUrl?: string | null }>('GET', '/api/v1/me', undefined, { reauth: false })
        .then((me) => { if (live) { setPhotoUrl(me.photoUrl ?? null); setFullName(me.fullName ?? '') } })
        .catch(() => { /* initials are shown instead */ })
    }
    load()
    window.addEventListener(PROFILE_CHANGED, load)
    return () => { live = false; window.removeEventListener(PROFILE_CHANGED, load) }
  }, [client])

  const items = (): HTMLElement[] => Array.from(list.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])

  useEffect(() => {
    if (!open) return
    const want = focusFirst.current
    focusFirst.current = null
    if (want) {
      const all = items()
      ;(want === 'last' ? all[all.length - 1] : all[0])?.focus()
    }
    const onDown = (e: MouseEvent) => { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false) }
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { setOpen(false); button.current?.focus() } }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  if (!session) return null

  const menu: ProfileMenuItem[] = [
    { key: 'profile', label: 'My profile', to: '/account' },
    { key: 'appearance', label: 'Appearance', to: '/account?tab=appearance' },
    { key: 'help', label: 'Help', to: '/help' },
    { key: 'signout', label: 'Sign out', action: onSignOut },
  ]

  function choose(item: ProfileMenuItem, e: React.MouseEvent) {
    if (item.to && (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0)) return
    e.preventDefault()
    setOpen(false)
    if (item.action) { item.action(); return }
    if (!item.to) return
    const onAccount = window.location.pathname === '/account' || window.location.pathname === '/auth/security'
    navigate(item.to)
    if (onAccount && item.to.startsWith('/account')) {
      const tab = new URL(item.to, window.location.origin).searchParams.get('tab') ?? 'security'
      window.dispatchEvent(new CustomEvent(ACCOUNT_TAB, { detail: tab }))
    }
  }

  function onButtonKey(e: React.KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      focusFirst.current = e.key === 'ArrowUp' ? 'last' : 'first'
      setOpen(true)
    }
  }

  function onMenuKey(e: React.KeyboardEvent) {
    const all = items()
    const at = all.indexOf(document.activeElement as HTMLElement)
    let next = -1
    if (e.key === 'ArrowDown') next = (at + 1) % all.length
    else if (e.key === 'ArrowUp') next = (at - 1 + all.length) % all.length
    else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = all.length - 1
    else if (e.key === 'Tab') { setOpen(false); return }
    if (next >= 0) { e.preventDefault(); all[next]?.focus() }
  }

  const name = fullName || session.user.username
  return (
    <div className="profile-menu" ref={wrap}>
      <button
        ref={button}
        type="button"
        className="header-avatar-link"
        aria-label={`Account menu for ${name}`}
        title={name}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        onClick={(e) => { if (e.detail === 0) focusFirst.current = 'first'; setOpen((v) => !v) }}
        onKeyDown={onButtonKey}
      >
        <Avatar className="header-avatar" user={{ username: session.user.username, fullName, photoUrl }} />
      </button>
      {open && (
        <div id={menuId} ref={list} className="profile-menu-panel" role="menu" aria-label="Account" onKeyDown={onMenuKey}>
          {menu.map((item) => (
            <Fragment key={item.key}>
              {item.key === 'signout' && <div className="profile-menu-sep" role="separator" />}
              {item.to ? (
                <a role="menuitem" tabIndex={-1} className="profile-menu-item" href={item.to} onClick={(e) => choose(item, e)}>{item.label}</a>
              ) : (
                <button role="menuitem" tabIndex={-1} type="button" className="profile-menu-item" onClick={(e) => choose(item, e)}>{item.label}</button>
              )}
            </Fragment>
          ))}
        </div>
      )}
    </div>
  )
}
