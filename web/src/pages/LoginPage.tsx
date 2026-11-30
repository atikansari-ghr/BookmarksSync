import { signInDestination } from '../connection'
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ApiError, describe, tooMany, type Provider, type SessionState } from '../api'
import { useApp } from '../context'
import { Footer } from '../components/common'
import { ArrowIcon, BookmarkLogo, EyeIcon, HeroArt, PasskeyIcon, ProviderBadge } from '../components/icons'
import { assertionJSON, requestOptions, webauthnCancelled, webauthnSupported } from '../webauthn'
import { SecondFactorForm } from './SecondFactor'
import { afterSignIn, forgetAccount, initials, loadRemembered, setRememberIntent, type RememberedAccount } from '../remembered'

/** The split-screen layout shared by the sign-in pages. */
export function AuthLayout({ children }: { children: ReactNode }) {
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
        <div className="card glass">{children}</div>
        <Footer />
      </main>
    </div>
  )
}

export function LoginPage() {
  const { client, navigate, setSession, leave, presentation } = useApp()
  const [providers, setProviders] = useState<Provider[]>([])
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [busy, setBusy] = useState<'' | 'password' | 'passkey' | string>('')
  const [error, setError] = useState('')
  const [flowId, setFlowId] = useState('')
  const [remember, setRemember] = useState(false)
  const [accounts, setAccounts] = useState<RememberedAccount[]>(loadRemembered)
  // The picker shows while this browser remembers accounts, until "Use another account".
  const [picker, setPicker] = useState(() => loadRemembered().length > 0)
  const [chosen, setChosen] = useState<RememberedAccount | null>(null)
  // The remembered account whose passkey sign-in just failed (offers the password).
  const [failed, setFailed] = useState<RememberedAccount | null>(null)
  const passwordRef = useRef<HTMLInputElement>(null)
  const usernameRef = useRef<HTMLInputElement>(null)

  async function finish(state: SessionState, rememberThis: boolean) {
    setSession(state)
    await afterSignIn(client, state, rememberThis)
    navigate(await signInDestination(state.user), { replace: true })
  }

  function openForm(account: RememberedAccount | null, message = '') {
    setPicker(false)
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
    if (left.length === 0) openForm(null)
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
    }
  }, [client, navigate, setSession])

  async function signIn(e: FormEvent) {
    e.preventDefault()
    setError('')
    if (!username.trim() || !password) {
      setError('Enter your username and password.')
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
      if (err instanceof ApiError && err.status === 401) setError('Incorrect username or password.')
      else if (err instanceof ApiError && err.status === 429) setError(tooMany(err.retryAfter))
      else setError(describe(err))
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
    try {
      const body = account ? { accountHint: account.hint } : undefined
      const begin = await client.request<{ flowId: string; options: { publicKey: Record<string, unknown> } }>('POST', '/api/v1/auth/passkey/login/begin', body, { reauth: false })
      const cred = await navigator.credentials.get({ publicKey: requestOptions(begin.options.publicKey) })
      const state = await client.request<SessionState>('POST', '/api/v1/auth/passkey/login/finish', { flowId: begin.flowId, credential: assertionJSON(cred) }, { reauth: false })
      await finish(state, !account && remember)
    } catch (err) {
      if (account) setFailed(account)
      if (webauthnCancelled(err)) setError('Passkey sign-in was cancelled.')
      else if (err instanceof ApiError && err.status === 401) {
        setError(account
          ? `That passkey could not sign you in as ${account.username}. Choose this account's passkey, or use your password.`
          : 'That passkey could not sign you in.')
      } else setError(describe(err))
    } finally {
      setBusy('')
    }
  }

  function choose(a: RememberedAccount) {
    if (a.hasPasskey && webauthnSupported()) void passkey(a)
    else openForm(a)
  }

  async function provider(p: Provider) {
    setError('')
    setBusy(p.id)
    try {
      const d = await client.request<{ authorizationUrl: string }>('POST', `/api/v1/auth/oidc/${encodeURIComponent(p.id)}/login`, undefined, { reauth: false })
      setRememberIntent(remember)
      leave(d.authorizationUrl)
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'provider_unavailable' ? `${p.name} is unavailable right now. Try again later.` : describe(err))
      setBusy('')
    }
  }

  if (flowId) {
    return (
      <AuthLayout>
        <SecondFactorForm flowId={flowId} onBack={() => { setRememberIntent(false); setFlowId('') }} />
      </AuthLayout>
    )
  }

  if (picker && accounts.length > 0) {
    return (
      <AuthLayout>
        <h1>{presentation.signinTitle}</h1>
        <p className="muted center">Choose an account</p>
        {error && <p className="error" role="alert">{error}</p>}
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
                  <span className="remembered-method">
                    {busy === `account:${a.hint}` ? 'Waiting for your passkey…' : a.hasPasskey && webauthnSupported() ? 'Passkey' : 'Password'}
                  </span>
                </button>
                <button type="button" className="remembered-forget" disabled={busy !== ''} onClick={() => forget(a)} aria-label={`Forget ${name} on this browser`} title="Forget on this browser">
                  <span aria-hidden="true">×</span>
                </button>
              </li>
            )
          })}
        </ul>
        {failed && busy === '' ? (
          <button type="button" className="btn outline block" onClick={() => openForm(failed)}>
            Use your password instead
          </button>
        ) : null}
        <button type="button" className="btn ghost block" disabled={busy !== ''} onClick={() => openForm(null)}>Use another account</button>
        <p className="muted center small">
          Anyone who uses this browser profile can see these accounts. Forgetting one removes it from this browser only; the account and its passkeys stay.
        </p>
      </AuthLayout>
    )
  }

  return (
    <AuthLayout>
      <h1>{presentation.signinTitle}</h1>
      <p className="muted center">{chosen ? `Sign in as ${chosen.fullName || chosen.username}` : 'Sign in to your account'}</p>
      {error && <p className="error" role="alert">{error}</p>}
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
      {webauthnSupported() && (
        <button type="button" className="btn outline teal block" disabled={busy !== ''} onClick={() => passkey()}>
          <PasskeyIcon />
          <span>{busy === 'passkey' ? 'Waiting for your passkey…' : 'Sign in with a passkey'}</span>
        </button>
      )}
      <p className="divider"><span>or use your password</span></p>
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
      {accounts.length > 0 ? (
        <button type="button" className="link-button" onClick={() => { setPicker(true); setChosen(null); setError('') }}>
          Back to remembered accounts
        </button>
      ) : null}
      <p className="muted center small">Accounts are created by your administrator.</p>
      <p className="muted center small">Forgot your password? Ask your administrator to reset it.</p>
    </AuthLayout>
  )
}

