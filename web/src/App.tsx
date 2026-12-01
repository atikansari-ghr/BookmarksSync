import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { ApiError, Client, tooMany, type PublicPresentation, type SessionState } from './api'
import { AppContext, useApp as useAppFromProvider, type AppContextValue } from './context'
import { Dialog } from './components/Dialog'
import { DuplicatesPage } from './pages/DuplicatesPage'
import { ShortcutsPage } from './pages/ShortcutsPage'
import { AlertsPage } from './pages/AlertsPage'
import { TagsPage } from './pages/TagsPage'
import { DashboardPage } from './pages/DashboardPage'
import { AdminPage } from './pages/AdminPage'
import { LoginPage } from './pages/LoginPage'
import { OidcComplete } from './pages/OidcComplete'
import { OrganizerPage } from './pages/OrganizerPage'
import { ConnectPage } from './pages/ConnectPage'
import { applyAppearance, appearanceFromSettings, DEFAULT_APPEARANCE, type Appearance } from './appearance'
import { FavoritesPage, LinkChecksPage, SharedPage } from './pages/OrganizerPage'
import { TrashPage } from './pages/TrashPage'
import { ConnectionsPage } from './pages/ConnectionsPage'
import { AccountPage } from './pages/SecurityPage'
import { EnrollmentPage } from './pages/EnrollmentPage'
import { InvitePage } from './pages/InvitePage'
import { ownerKey, viewCache } from './viewCache'
import { HelpPage } from './help/HelpPage'
import { HelpProvider } from './help/HelpProvider'

function currentPath() {
  return window.location.pathname.replace(/\/+$/, '') || '/'
}

const defaultPresentation: PublicPresentation = {
  appTitle: 'BookmarksSync', signinTitle: 'Personal Bookmarks Server',
  tagline: 'Your bookmarks. Your browsers. Your control.',
  supportingLine: 'A self-hosted home for your bookmarks.', loginLayout: 'split',
  primaryColor: '#0f766e', accentColor: '#14b8a6', backgroundColor: '#e6f4fb', version: '', copyright: '© 2026 Atik Ansari',
}

/** The sign-in and account-security app (/auth/) and the bookmark workspace (/bookmarks, /duplicates). */
export function App() {
  const client = useMemo(() => new Client(), [])
  const [path, setPath] = useState(currentPath)
  const [notice, setNotice] = useState('')
  const [session, setSession] = useState<SessionState | null>(null)
  const [appearance, setAppearanceState] = useState<Appearance>(DEFAULT_APPEARANCE)
  const [lastWorkspace, setLastWorkspace] = useState<string | undefined>(undefined)
  const [presentation, setPresentation] = useState<PublicPresentation>(defaultPresentation)
  const themeTouched = useRef(false)
  const themeOwner = useRef<number | null>(null)
  const [reauth, setReauth] = useState<((ok: boolean) => void) | null>(null)
  const [helpIntro, setHelpIntro] = useState(false)

  useEffect(() => {
    const onPop = () => setPath(currentPath())
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])

  // Expose the password prompt to the API client: requests that need a recent sign-in
  // wait for the user, then retry once.
  useEffect(() => {
    client.onReauth = () => new Promise<boolean>((resolve) => setReauth(() => resolve))
    client.onUnauthorized = () => viewCache.clear()
    return () => {
      client.onReauth = null
      client.onUnauthorized = null
    }
  }, [client])

  const navigate = useCallback<AppContextValue['navigate']>((to, opts) => {
    if (opts?.replace) window.history.replaceState(null, '', to)
    else window.history.pushState(null, '', to)
    setNotice(opts?.notice ?? '')
    setPath(currentPath())
  }, [])

  const updateSession = useCallback(
    (s: SessionState | null) => {
      // Cached bookmark views belong to exactly one session and role.
      viewCache.bind(ownerKey(s))
      if (s) client.setCSRF(s.csrfToken)
      if (!s) {
        themeTouched.current = false
        themeOwner.current = null
        setAppearanceState(DEFAULT_APPEARANCE)
        setLastWorkspace(undefined)
        setHelpIntro(false)
      }
      setSession(s)
    },
    [client],
  )

  useEffect(() => {
    let live = true
    void client.request<PublicPresentation>('GET', '/api/v1/auth/presentation', undefined, { reauth: false }).then((p) => { if (live) setPresentation((old) => ({ ...old, ...p })) }).catch(() => undefined)
    return () => { live = false }
  }, [client])

  useEffect(() => {
    document.documentElement.style.setProperty('--login-primary', presentation.primaryColor)
    document.documentElement.style.setProperty('--login-accent', presentation.accentColor)
    document.documentElement.style.setProperty('--login-background', presentation.backgroundColor)
  }, [presentation])

  useEffect(() => {
    // A restricted enrollment session may read nothing but its own state.
    if (!session || session.passwordChangeRequired) return
    if (themeOwner.current !== session.user.id) {
      themeOwner.current = session.user.id
      themeTouched.current = false
    }
    let live = true
    void client.request<{ settings: Record<string, string> }>('GET', '/api/v1/me/settings', undefined, { reauth: false }).then(({ settings }) => {
      if (!live) return
      setLastWorkspace(settings['ui.last-workspace'] ?? '')
      setHelpIntro(settings['ui.help-intro-dismissed'] !== 'true')
      if (themeTouched.current) return
      setAppearanceState(appearanceFromSettings(settings))
    }).catch(() => undefined)
    return () => { live = false }
  }, [client, session?.user.id, session?.passwordChangeRequired])

  const dismissHelpIntro = useCallback(() => {
    setHelpIntro(false)
    void client.request('PATCH', '/api/v1/me/settings', { 'ui.help-intro-dismissed': 'true' }, { reauth: false }).catch(() => undefined)
  }, [client])

  const setAppearance = useCallback<AppContextValue['setAppearance']>((v) => {
    themeTouched.current = true
    setAppearanceState(v)
  }, [])

  useEffect(() => { applyAppearance(appearance) }, [appearance])

  const ctx: AppContextValue = useMemo(
    () => ({ client, navigate, session, setSession: updateSession, leave: (url: string) => window.location.assign(url), appearance, setAppearance, lastWorkspace, setLastWorkspace, notice, presentation, setPresentation, helpIntro, dismissHelpIntro }),
    [client, navigate, session, updateSession, appearance, setAppearance, lastWorkspace, notice, presentation, helpIntro, dismissHelpIntro],
  )

  let page
  switch (path) {
    case '/auth/connect':
      page = <ConnectPage />
      break
    case '/dashboard':
      page = <DashboardPage />
      break
    case '/admin':
    case '/admin/users':
    case '/admin/security':
    case '/admin/activity':
    case '/admin/notifications':
    case '/admin/backups':
    case '/admin/updates':
    case '/admin/settings':
      page = <AdminPage key={path} section={path.slice(7) || 'overview'} />
      break
    case '/auth/security':
    case '/account':
      page = <AccountPage key={notice} initialNotice={notice} />
      break
    case '/favorites':
      page = <FavoritesPage />
      break
    case '/shared':
      page = <SharedPage />
      break
    case '/link-checks':
      page = <LinkChecksPage />
      break
    case '/trash':
      page = <TrashPage />
      break
    case '/connections':
      page = <ConnectionsPage />
      break
    case '/auth/oidc/complete':
      page = <OidcComplete />
      break
    case '/bookmarks':
      page = <OrganizerPage />
      break
    case '/duplicates':
      page = <DuplicatesPage />
      break
    case '/tags':
      page = <TagsPage />
      break
    case '/shortcuts':
      page = <ShortcutsPage />
      break
    case '/alerts':
      page = <AlertsPage />
      break
    case '/help':
      page = <HelpPage />
      break
    case '/auth/invite':
      page = <InvitePage />
      break
    default:
      page = <LoginPage />
  }
  // A temporary-password sign-in yields a restricted session that the server refuses
  // for everything except replacing the password, so no other page is rendered.
  if (session?.passwordChangeRequired && path !== '/auth/invite') page = <EnrollmentPage />

  return (
    <AppContext.Provider value={ctx}>
      <HelpProvider path={path}>{page}</HelpProvider>
      {reauth && (
        <ReauthDialog
          onDone={(ok) => {
            reauth(ok)
            setReauth(null)
          }}
        />
      )}
    </AppContext.Provider>
  )
}

function ReauthDialog({ onDone }: { onDone: (ok: boolean) => void }) {
  const { client, session, setSession } = useAppFromProvider()
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const s = await client.request<SessionState>('POST', '/api/v1/auth/reauthenticate', { password }, { reauth: false })
      setPassword('')
      setSession(s)
      onDone(true)
    } catch (err) {
      setPassword('')
      if (err instanceof ApiError && err.status === 401) setError('Incorrect password.')
      else if (err instanceof ApiError && err.status === 429) setError(tooMany(err.retryAfter))
      else setError('Your password could not be checked. Try again.')
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title="Confirm your password" onClose={() => onDone(false)} initialFocus={input}>
      <form className="stack compact" onSubmit={submit} noValidate>
        <p className="muted">For your security, confirm it is you before changing how you sign in{session ? `, ${session.user.username}` : ''}.</p>
        {error && <p className="error" role="alert">{error}</p>}
        <input type="text" name="username" autoComplete="username" value={session?.user.username ?? ''} readOnly hidden />
        <label className="field">
          <span>Password</span>
          <input ref={input} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </label>
        <div className="actions">
          <button type="button" className="btn ghost" onClick={() => onDone(false)}>Cancel</button>
          <button type="submit" className="btn primary" disabled={busy || !password}>Confirm</button>
        </div>
      </form>
    </Dialog>
  )
}

