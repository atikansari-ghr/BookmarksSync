import { useRef, useState, type FormEvent, type RefObject } from 'react'
import { ApiError, describe, tooMany, type SessionState } from '../api'
import { signInDestination } from '../connection'
import { useApp } from '../context'
import { ArrowIcon, EyeIcon } from '../components/icons'
import { AuthLayout } from './LoginPage'

export const MIN_PASSWORD = 12

/** Checks a new password and its confirmation; returns an error sentence or ''. */
export function checkNewPassword(password: string, confirm: string): string {
  if (password.length < MIN_PASSWORD) return `Use at least ${MIN_PASSWORD} characters.`
  if (password !== confirm) return 'The two passwords do not match.'
  return ''
}

/**
 * New password and confirmation with one show/hide toggle. A hidden username field
 * lets password managers save the new password under the right account.
 */
export function NewPasswordFields(props: {
  username: string
  password: string
  confirm: string
  onPassword: (v: string) => void
  onConfirm: (v: string) => void
  inputRef?: RefObject<HTMLInputElement | null>
}) {
  const [show, setShow] = useState(false)
  return (
    <>
      <input type="text" name="username" autoComplete="username" value={props.username} readOnly hidden />
      <div className="field">
        <label htmlFor="new-password">New password</label>
        <div className="input-with-button">
          <input
            id="new-password"
            ref={props.inputRef}
            name="new-password"
            type={show ? 'text' : 'password'}
            autoComplete="new-password"
            minLength={MIN_PASSWORD}
            aria-describedby="new-password-hint"
            value={props.password}
            onChange={(e) => props.onPassword(e.target.value)}
            required
          />
          <button type="button" className="icon-button" aria-label={show ? 'Hide password' : 'Show password'} aria-pressed={show} onClick={() => setShow(!show)}>
            <EyeIcon open={!show} />
          </button>
        </div>
        <small id="new-password-hint" className="muted small">At least {MIN_PASSWORD} characters. A long passphrase is easiest to remember.</small>
      </div>
      <label className="field">
        <span>Confirm new password</span>
        <input
          name="confirm-password"
          type={show ? 'text' : 'password'}
          autoComplete="new-password"
          value={props.confirm}
          onChange={(e) => props.onConfirm(e.target.value)}
          required
        />
      </label>
    </>
  )
}

/** Forced replacement of a temporary password, shown for restricted enrollment sessions. */
export function EnrollmentPage() {
  const { client, navigate, session, setSession } = useApp()
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [expired, setExpired] = useState(false)
  const input = useRef<HTMLInputElement>(null)

  async function finish(s: SessionState, notice: string) {
    // Resolve the destination first, then switch session and page together so the
    // page behind the restricted session never mounts with the new session.
    const to = await signInDestination()
    setSession(s)
    navigate(to, { replace: true, notice })
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    const problem = checkNewPassword(password, confirm)
    if (problem) {
      setError(problem)
      input.current?.focus()
      return
    }
    setBusy(true)
    try {
      const s = await client.request<SessionState>('POST', '/api/v1/auth/enrollment/password', { newPassword: password }, { reauth: false })
      setPassword('')
      setConfirm('')
      await finish(s, 'Your new password is set.')
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        // The restricted session lasts 30 minutes. The login page shows no notices,
        // so explain here and leave on request.
        setPassword('')
        setConfirm('')
        setExpired(true)
        return
      }
      if (err instanceof ApiError && err.code === 'enrollment_not_required') {
        try {
          const s = await client.request<SessionState>('GET', '/api/v1/auth/session', undefined, { reauth: false })
          await finish(s, '')
          return
        } catch (inner) {
          setError(describe(inner))
          return
        }
      }
      if (err instanceof ApiError && err.code === 'same_password') setError('Choose a password different from the temporary one.')
      else if (err instanceof ApiError && err.code === 'validation_failed') setError(`Use a password of at least ${MIN_PASSWORD} characters.`)
      else if (err instanceof ApiError && err.status === 429) setError(tooMany(err.retryAfter))
      else setError(describe(err, 'Your new password could not be saved. Try again.'))
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  async function signOut() {
    try {
      await client.request('POST', '/api/v1/auth/logout', undefined, { reauth: false })
    } catch {
      // The restricted session may already have expired: leave either way.
    }
    client.clear()
    setSession(null)
    navigate('/auth/login', { replace: true })
  }

  function signInAgain() {
    client.clear()
    setSession(null)
    navigate('/auth/login', { replace: true })
  }

  if (expired) {
    return (
      <AuthLayout>
        <h1>Sign in again</h1>
        <p className="error" role="alert">Your sign-in expired before the new password was set. Sign in again with your temporary password.</p>
        <button type="button" className="btn primary block" onClick={signInAgain}>
          <span>Go to sign in</span>
          <ArrowIcon />
        </button>
      </AuthLayout>
    )
  }

  return (
    <AuthLayout>
      <h1>Choose a new password</h1>
      <p className="muted center">
        {session ? <>Signed in as <strong>{session.user.username}</strong></> : 'Signed in'}
      </p>
      <p className="enroll-explainer">
        An administrator gave this account a temporary password. Choose your own password before you continue. Nothing else is available until it is set.
      </p>
      {error && <p className="error" role="alert">{error}</p>}
      <form className="stack" onSubmit={submit} noValidate>
        <NewPasswordFields username={session?.user.username ?? ''} password={password} confirm={confirm} onPassword={setPassword} onConfirm={setConfirm} inputRef={input} />
        <button type="submit" className="btn primary block" disabled={busy}>
          <span>{busy ? 'Saving…' : 'Set new password'}</span>
          {!busy && <ArrowIcon />}
        </button>
      </form>
      <p className="muted center small">This step must be finished within 30 minutes of signing in.</p>
      <p className="center">
        <button type="button" className="link-button" onClick={signOut}>Sign out</button>
      </p>
    </AuthLayout>
  )
}
