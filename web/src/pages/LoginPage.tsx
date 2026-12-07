import { signInDestination } from '../connection'
import { useEffect, useLayoutEffect, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { ApiError, describe, tooMany, type Provider, type SessionState } from '../api'
import { useApp } from '../context'
import { Footer } from '../components/common'
import { ArrowIcon, BackIcon, BookmarkLogo, CheckIcon, EyeIcon, HeroArt, KeyIcon, LockIcon, PasskeyIcon, ProviderBadge } from '../components/icons'
import { assertionJSON, requestOptions, webauthnCancelled, webauthnSupported } from '../webauthn'
import { SecondFactorForm } from './SecondFactor'
import { afterSignIn, forgetAccount, initials, loadRemembered, setRememberIntent, type RememberedAccount } from '../remembered'

/** The split-screen layout shared by the sign-in pages. `bare` leaves the card to the page. */
export function AuthLayout({ children, bare = false }: { children: ReactNode; bare?: boolean }) {
  const { presentation } = useApp()
  return (
    <div className={`auth-layout auth-layout-${presentation.loginLayout}`}>
      <aside className="hero" aria-label={presentation.appTitle}>
        <p className="brand">
          {presentation.logoUrl ? <img className="login-logo" src={presentation.logoUrl} alt="" /> : <BookmarkLogo size={34} />}
          <span className="brand-name">{presentation.appTitle}</span>
        </p>
        <p className="tagline">{presentation.tagline}</p>
        <p className="supporting">{presentation.supportingLine}</p>
        {presentation.backgroundUrl ? <div className="login-background-image" aria-hidden="true" style={{ backgroundImage: `linear-gradient(135deg, color-mix(in srgb, var(--login-background) 35%, transparent), color-mix(in srgb, var(--login-primary) 48%, transparent)), url("${presentation.backgroundUrl}")` }} /> : <HeroArt />}
      </aside>
      <main className="auth-main">
        {bare ? children : <div className="card glass">{children}</div>}
        <Footer />
      </main>
    </div>
  )
}

/** How long the "Success" card shows before the app opens (none in tests). */
const SUCCESS_PAUSE_MS = import.meta.env.MODE === 'test' ? 0 : 650

/** Keeps a wrapper as tall as its content, so CSS can glide the height between views. */
function useGlide<T extends HTMLElement>() {
  const outer = useRef<HTMLDivElement>(null)
  const inner = useRef<T>(null)
  useLayoutEffect(() => {
    const o = outer.current
    const i = inner.current
    if (!o || !i || typeof ResizeObserver === 'undefined') return
    const fit = () => { o.style.height = `${i.offsetHeight}px` }
    fit()
    const ro = new ResizeObserver(fit)
    ro.observe(i)
    return () => ro.disconnect()
  }, [])
  return { outer, inner }
}

type Method = 'password' | 'passkey'
type Stage = 'choose' | 'waiting' | 'success'

export function LoginPage() {
  const { client, navigate, setSession, leave, presentation } = useApp()
  const passkeys = webauthnSupported()
  const [providers, setProviders] = useState<Provider[]>([])
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [busy, setBusy] = useState<'' | 'password' | 'passkey' | string>('')
  const [error, setError] = useState('')
  const [flowId, setFlowId] = useState('')
  const [remember, setRemember] = useState(false)
  const [accounts, setAccounts] = useState<RememberedAccount[]>(loadRemembered)
  // Remembered accounts open on the Passkey tab; a fresh browser opens on Password.
  // Without WebAuthn the tab still lists remembered accounts (they open the password form).
  const [method, setMethod] = useState<Method>(() => (loadRemembered().length > 0 ? 'passkey' : 'password'))
  const [stage, setStage] = useState<Stage>('choose')
  const [waitingFor, setWaitingFor] = useState('')
  const [chosen, setChosen] = useState<RememberedAccount | null>(null)
  // The remembered account whose passkey sign-in just failed (offers the password).
  const [failed, setFailed] = useState<RememberedAccount | null>(null)
  const [errorKey, setErrorKey] = useState(0)
  const passwordRef = useRef<HTMLInputElement>(null)
  const usernameRef = useRef<HTMLInputElement>(null)
  const abort = useRef<AbortController | null>(null)
  const glide = useGlide<HTMLDivElement>()

  function fail(message: string) {
    setError(message)
    setErrorKey((k) => k + 1)
  }

  async function finish(state: SessionState, rememberThis: boolean) {
    setSession(state)
    await afterSignIn(client, state, rememberThis)
    const destination = await signInDestination(state.user)
    setStage('success')
    if (SUCCESS_PAUSE_MS > 0) await new Promise((r) => setTimeout(r, SUCCESS_PAUSE_MS))
    navigate(destination, { replace: true })
  }

  function switchTo(m: Method) {
    setMethod(m)
    setError('')
    setFailed(null)
  }

  function openPassword(account: RememberedAccount | null, message = '') {
    setMethod('password')
    setFailed(null)
    setChosen(account)
    setUsername(account?.username ?? '')
    setPassword('')
    setError(message)
    // Focus after React shows the form.
    setTimeout(() => (account ? passwordRef.current : usernameRef.current)?.focus(), 0)
  }

  function forget(a: RememberedAccount) {
    const left = forgetAccount(a.hint)
    setAccounts(left)
    setFailed(null)
    setError('')
    if (left.length === 0 && !passkeys) openPassword(null)
  }

  useEffect(() => {
    let live = true
    client
      .request<SessionState>('GET', '/api/v1/auth/session', undefined, { reauth: false })
      .then(async (s) => {
        if (!live) return
        setSession(s)
        navigate(await signInDestination(s.user), { replace: true })
      })
      .catch(() => {})
    client
      .request<{ providers: Provider[] }>('GET', '/api/v1/auth/oidc/providers')
      .then((d) => live && setProviders(d.providers ?? []))
      .catch(() => live && setProviders([]))
    return () => {
      live = false
      abort.current?.abort()
    }
  }, [client, navigate, setSession])

  async function signIn(e: FormEvent) {
    e.preventDefault()
    setError('')
    if (!username.trim() || !password) {
      fail('Enter your username and password.')
      return
    }
    setBusy('password')
    try {
      const res = await fetch('/api/v1/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({ username, password }),
        credentials: 'same-origin',
        cache: 'no-store',
      })
      const data = await res.json().catch(() => ({}))
      if (res.status === 202 && data.flowId) {
        setPassword('')
        setRememberIntent(remember)
        setFlowId(data.flowId)
        return
      }
      if (res.ok) {
        setPassword('')
        client.setCSRF(data.csrfToken)
        await finish(data as SessionState, remember)
        return
      }
      const ra = Number(res.headers.get('Retry-After'))
      throw new ApiError(res.status, data?.error?.code ?? 'error', data?.error?.message ?? '', Number.isFinite(ra) && ra > 0 ? ra : undefined)
    } catch (err) {
      setPassword('')
      if (err instanceof ApiError && err.status === 401) fail('Incorrect username or password.')
      else if (err instanceof ApiError && err.status === 429) fail(tooMany(err.retryAfter))
      else fail(describe(err))
      passwordRef.current?.focus()
    } finally {
      setBusy('')
    }
  }

  /** A passkey sign-in; with an account, only that account's passkey can succeed. */
  async function passkey(account?: RememberedAccount) {
    setError('')
    setFailed(null)
    setBusy(account ? `account:${account.hint}` : 'passkey')
    setWaitingFor(account ? account.fullName || account.username : '')
    setStage('waiting')
    const controller = new AbortController()
    abort.current = controller
    try {
      const body = account ? { accountHint: account.hint } : undefined
      const begin = await client.request<{ flowId: string; options: { publicKey: Record<string, unknown> } }>('POST', '/api/v1/auth/passkey/login/begin', body, { reauth: false })
      if (controller.signal.aborted) throw new DOMException('Cancelled', 'AbortError')
      const cred = await navigator.credentials.get({ publicKey: requestOptions(begin.options.publicKey), signal: controller.signal })
      const state = await client.request<SessionState>('POST', '/api/v1/auth/passkey/login/finish', { flowId: begin.flowId, credential: assertionJSON(cred) }, { reauth: false })
      await finish(state, !account && remember)
    } catch (err) {
      if (controller.signal.aborted) return // cancel() already put the card back.
      setStage('choose')
      if (account) setFailed(account)
      if (webauthnCancelled(err)) fail('Passkey sign-in was cancelled.')
      else if (err instanceof ApiError && err.status === 401) {
        fail(account
          ? `That passkey could not sign you in as ${account.username}. Choose this account's passkey, or use your password.`
          : 'That passkey could not sign you in.')
      } else fail(describe(err))
    } finally {
      if (abort.current === controller) {
        abort.current = null
        setBusy('')
      }
    }
  }

  /** The back arrow while a passkey is pending: stop waiting and return to the card at once. */
  function cancel() {
    const controller = abort.current
    if (!controller) return
    abort.current = null
    controller.abort()
    setStage('choose')
    setBusy('')
    fail('Passkey sign-in was cancelled.')
  }

  function choose(a: RememberedAccount) {
    if (a.hasPasskey && passkeys) void passkey(a)
    else openPassword(a)
  }

  async function provider(p: Provider) {
    setError('')
    setBusy(p.id)
    try {
      const d = await client.request<{ authorizationUrl: string }>('POST', `/api/v1/auth/oidc/${encodeURIComponent(p.id)}/login`, undefined, { reauth: false })
      setRememberIntent(remember)
      leave(d.authorizationUrl)
    } catch (err) {
      fail(err instanceof ApiError && err.code === 'provider_unavailable' ? `${p.name} is unavailable right now. Try again later.` : describe(err))
      setBusy('')
    }
  }

  function onTabKey(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' && e.key !== 'Home' && e.key !== 'End') return
    e.preventDefault()
    const next: Method = e.key === 'Home' ? 'password' : e.key === 'End' ? 'passkey' : method === 'password' ? 'passkey' : 'password'
    switchTo(next)
    document.getElementById(`signin-tab-${next}`)?.focus()
  }

  const tabs = passkeys || accounts.length > 0
  const twoStep = flowId !== ''
  const title = twoStep ? 'Two-step verification' : stage === 'waiting' ? 'Signing in' : stage === 'success' ? 'Success' : presentation.signinTitle
  const back = twoStep
    ? { label: 'Back to sign in', run: () => { setRememberIntent(false); setFlowId('') } }
    : stage === 'waiting'
      ? { label: 'Cancel passkey sign-in', run: cancel }
      : null

  const passwordPane = (
    <div className="signin-pane" id="signin-pane-password" role={tabs ? 'tabpanel' : undefined} aria-label={tabs ? 'Password sign-in' : undefined}>
      {chosen ? <p className="muted center small">Sign in as {chosen.fullName || chosen.username}</p> : null}
      {providers.length > 0 && (
        <div className="providers">
          {providers.map((p) => (
            <button key={p.id} type="button" className="btn outline" aria-label={`Sign in with ${p.name}`} disabled={busy !== ''} onClick={() => provider(p)}>
              <ProviderBadge name={p.name} />
              <span>{p.name}</span>
            </button>
          ))}
        </div>
      )}
      {providers.length > 0 && <p className="divider"><span>or use your password</span></p>}
      <form className="stack" onSubmit={signIn} noValidate>
        <label className="field">
          <span>Username</span>
          <input ref={usernameRef} name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} required />
        </label>
        <div className="field">
          <label htmlFor="password">Password</label>
          <div className="input-with-button">
            <input
              id="password"
              ref={passwordRef}
              name="password"
              type={showPassword ? 'text' : 'password'}
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
            />
            <button type="button" className="icon-button" aria-label={showPassword ? 'Hide password' : 'Show password'} aria-pressed={showPassword} onClick={() => setShowPassword(!showPassword)}>
              <EyeIcon open={!showPassword} />
            </button>
          </div>
        </div>
        <div className="check">
          <input id="remember" type="checkbox" name="remember" checked={remember} onChange={(e) => setRemember(e.target.checked)} aria-describedby="remember-help" />
          <label htmlFor="remember">Remember this account on this browser</label>
          <small id="remember-help" className="muted">Shows your name here next time for a quicker passkey sign-in. Anyone using this browser profile can see it. Your password is never saved.</small>
        </div>
        <button type="submit" className="btn primary block" disabled={busy !== ''}>
          <span>{busy === 'password' ? 'Signing in…' : 'Sign in'}</span>
          {busy !== 'password' && <ArrowIcon />}
        </button>
      </form>
      <p className="muted center small">Accounts are created by your administrator.</p>
      <p className="muted center small">Forgot your password? Ask your administrator to reset it.</p>
    </div>
  )

  const passkeyPane = (
    <div className="signin-pane" id="signin-pane-passkey" role="tabpanel" aria-label="Passkey sign-in">
      {passkeys ? <div className="signin-tile" aria-hidden="true"><PasskeyIcon /></div> : null}
      <p className="muted center">{accounts.length === 0 ? 'Sign in quickly with a passkey' : passkeys ? 'Choose an account, then confirm with your passkey' : 'Choose an account'}</p>
      {accounts.length > 0 ? (
        <ul className="remembered-list" aria-label="Accounts remembered on this browser">
          {accounts.map((a) => {
            const name = a.fullName || a.username
            return (
              <li key={a.hint} className="remembered-item">
                <button type="button" className="remembered-account" disabled={busy !== ''} onClick={() => choose(a)}
                  aria-label={`Sign in as ${name}${a.fullName ? ` (${a.username})` : ''}`}>
                  <span className={a.photo ? 'remembered-avatar has-photo' : 'remembered-avatar'} aria-hidden="true">{a.photo ? <img src={a.photo} alt="" /> : initials(a)}</span>
                  <span className="remembered-names">
                    <span className="remembered-name">{name}</span>
                    {a.fullName ? <span className="remembered-login">{a.username}</span> : null}
                  </span>
                  <span className="remembered-method">{a.hasPasskey ? 'Passkey' : 'Password'}</span>
                </button>
                <button type="button" className="remembered-forget" disabled={busy !== ''} onClick={() => forget(a)} aria-label={`Forget ${name} on this browser`} title="Forget on this browser">
                  <span aria-hidden="true">×</span>
                </button>
              </li>
            )
          })}
        </ul>
      ) : null}
      {failed && busy === '' ? (
        <button type="button" className="btn outline block" onClick={() => openPassword(failed)}>
          Use your password instead
        </button>
      ) : null}
      {passkeys ? (
        <button type="button" className="btn primary block" disabled={busy !== ''} onClick={() => passkey()}>
          <KeyIcon />
          <span>{accounts.length > 0 ? 'Use a passkey for another account' : 'Continue with passkey'}</span>
        </button>
      ) : null}
      {accounts.length > 0 ? (
        <p className="muted center small">
          Anyone who uses this browser profile can see these accounts. Forgetting one removes it from this browser only; the account and its passkeys stay.
        </p>
      ) : null}
    </div>
  )

  return (
    <AuthLayout bare>
      <section className="card glass signin-card" aria-labelledby="signin-title">
        <header className="signin-head">
          {back ? (
            <button type="button" className="signin-round" onClick={back.run} aria-label={back.label} title={back.label}><BackIcon /></button>
          ) : <span aria-hidden="true" />}
          <h1 id="signin-title">{title}</h1>
          <span aria-hidden="true" />
        </header>
        <div className="signin-glide" ref={glide.outer}>
          <div className="signin-body" ref={glide.inner}>
            {twoStep ? (
              <div className="signin-view" key="two-step">
                <SecondFactorForm flowId={flowId} compact />
              </div>
            ) : stage === 'waiting' ? (
              <div className="signin-view signin-center" key="waiting" role="status">
                <span className="signin-ring" aria-hidden="true"><KeyIcon size={28} /></span>
                <p className="muted">{waitingFor ? `Waiting for ${waitingFor}'s passkey…` : 'Waiting for your passkey…'}</p>
              </div>
            ) : stage === 'success' ? (
              <div className="signin-view signin-center" key="success" role="status">
                <span className="signin-ok" aria-hidden="true"><CheckIcon /></span>
                <p className="muted">You're signed in. Opening your bookmarks…</p>
              </div>
            ) : (
              <div className="signin-view" key="choose">
                {tabs ? (
                  <div className="signin-tabs" role="tablist" aria-label="Sign-in method" data-on={method} onKeyDown={onTabKey}>
                    <span className="signin-thumb" aria-hidden="true" />
                    <button type="button" role="tab" id="signin-tab-password" aria-selected={method === 'password'} aria-controls="signin-pane-password" tabIndex={method === 'password' ? 0 : -1} disabled={busy !== ''} onClick={() => switchTo('password')}>
                      <LockIcon />Password
                    </button>
                    <button type="button" role="tab" id="signin-tab-passkey" aria-selected={method === 'passkey'} aria-controls="signin-pane-passkey" tabIndex={method === 'passkey' ? 0 : -1} disabled={busy !== ''} onClick={() => switchTo('passkey')}>
                      <KeyIcon />Passkey
                    </button>
                  </div>
                ) : null}
                {error && <p className="error signin-error" role="alert" key={errorKey}>{error}</p>}
                <div className={`signin-panes signin-panes-${method}`}>
                  {method === 'passkey' && tabs ? passkeyPane : passwordPane}
                </div>
              </div>
            )}
          </div>
        </div>
      </section>
    </AuthLayout>
  )
}
