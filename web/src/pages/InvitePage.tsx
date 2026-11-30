import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, describe, tooMany, type InvitationPreview, type SessionState } from '../api'
import { signInDestination } from '../connection'
import { useApp } from '../context'
import { Busy, formatTime } from '../components/common'
import { ArrowIcon } from '../components/icons'
import { AuthLayout } from './LoginPage'
import { checkNewPassword, MIN_PASSWORD, NewPasswordFields } from './EnrollmentPage'

const INVALID = 'This invitation link is invalid, expired or already used. Ask your administrator for a new one.'

// The token read from the fragment, kept in memory only. Module scope survives a
// repeated state initializer (React strict mode) after the fragment is gone; it is
// dropped once the link is used or found invalid.
let captured = ''

/**
 * Reads the invitation token from the URL fragment and removes the fragment from the
 * address bar, so the token is not left in browser history.
 */
function takeToken(): string {
  const hash = window.location.hash.replace(/^#/, '')
  if (hash) {
    captured = (new URLSearchParams(hash).get('token') ?? '').trim()
    window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search)
  }
  return captured
}

function forgetToken() {
  captured = ''
}

/** /auth/invite#token=…: redeem an emailed invitation by choosing a password. */
export function InvitePage() {
  const { client, navigate, setSession } = useApp()
  const [token] = useState(takeToken)
  const [preview, setPreview] = useState<InvitationPreview | null>(null)
  const [state, setState] = useState<'loading' | 'ready' | 'invalid' | 'error'>(token ? 'loading' : 'invalid')
  const [loadError, setLoadError] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!token) return
    let live = true
    client
      .request<InvitationPreview>('POST', '/api/v1/auth/invitation/inspect', { token }, { reauth: false })
      .then((p) => {
        if (!live) return
        setPreview(p)
        setState('ready')
      })
      .catch((err) => {
        if (!live) return
        if (err instanceof ApiError && (err.status === 404 || err.code === 'invitation_invalid')) {
          forgetToken()
          setState('invalid')
        } else {
          setLoadError(describe(err, 'The invitation could not be checked. Reload the page to try again.'))
          setState('error')
        }
      })
    return () => {
      live = false
    }
  }, [client, token])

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
      const s = await client.request<SessionState>('POST', '/api/v1/auth/invitation/accept', { token, password }, { reauth: false })
      forgetToken()
      setPassword('')
      setConfirm('')
      client.setCSRF(s.csrfToken)
      setSession(s)
      navigate(await signInDestination(), { replace: true, notice: 'Welcome! Your account is ready.' })
    } catch (err) {
      if (err instanceof ApiError && (err.status === 404 || err.code === 'invitation_invalid')) {
        forgetToken()
        setPassword('')
        setConfirm('')
        setState('invalid')
        return
      }
      if (err instanceof ApiError && err.code === 'validation_failed') setError(`Use a password of at least ${MIN_PASSWORD} characters.`)
      else if (err instanceof ApiError && err.status === 429) setError(tooMany(err.retryAfter))
      else setError(describe(err, 'Your password could not be saved. Try again.'))
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  if (state === 'loading') {
    return (
      <AuthLayout>
        <h1>Accept invitation</h1>
        <Busy label="Checking your invitation…" />
      </AuthLayout>
    )
  }

  if (state === 'invalid' || state === 'error' || !preview) {
    return (
      <AuthLayout>
        <h1>Accept invitation</h1>
        <p className="error" role="alert">{state === 'error' ? loadError : INVALID}</p>
        <p className="center">
          <a href="/auth/login" onClick={(e) => { e.preventDefault(); navigate('/auth/login') }}>Go to sign in</a>
        </p>
      </AuthLayout>
    )
  }

  return (
    <AuthLayout>
      <h1>Welcome{preview.fullName ? `, ${preview.fullName}` : ''}</h1>
      <p className="muted center">Choose a password to finish setting up your account.</p>
      <dl className="invite-summary">
        <div><dt>Login name</dt><dd>{preview.username}</dd></div>
        {preview.fullName && <div><dt>Full name</dt><dd>{preview.fullName}</dd></div>}
        <div><dt>Invited email</dt><dd>{preview.email}</dd></div>
        <div><dt>Link expires</dt><dd>{formatTime(preview.expiresAt)}</dd></div>
      </dl>
      {error && <p className="error" role="alert">{error}</p>}
      <form className="stack" onSubmit={submit} noValidate>
        <NewPasswordFields username={preview.username} password={password} confirm={confirm} onPassword={setPassword} onConfirm={setConfirm} inputRef={input} />
        <button type="submit" className="btn primary block" disabled={busy}>
          <span>{busy ? 'Setting up…' : 'Set password and sign in'}</span>
          {!busy && <ArrowIcon />}
        </button>
      </form>
      <p className="muted center small">You sign in with your login name, not your email address.</p>
    </AuthLayout>
  )
}
