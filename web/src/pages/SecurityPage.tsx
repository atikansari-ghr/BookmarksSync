import { useCallback, useEffect, useState } from 'react'
import { type Provider } from '../api'
import { useApp } from '../context'
import { Workspace } from '../components/Workspace'
import { AppearanceSection } from '../sections/Appearance'
import { LinkedAccountsSection } from '../sections/LinkedAccounts'
import { PasskeysSection } from '../sections/Passkeys'
import { ProfileSection } from '../sections/Profile'
import { SessionsSection } from '../sections/Sessions'
import { TokensSection } from '../sections/Tokens'
import { TotpSection } from '../sections/Totp'
import { NotificationsSection } from '../sections/Notifications'

export interface Notify {
  (message: string): void
}

/**
 * Account security and appearance in My Bookmarks: interface style, passkeys,
 * authenticator app, linked providers, sessions, tokens and notifications.
 * Browser connections have their own Connections page.
 */
export function AccountPage({ initialNotice }: { initialNotice?: string }) {
  return (
    <Workspace current="account" title="Account security" subtitle="Manage how you sign in, where you are signed in, and how the app looks for you.">
      <SecurityPage initialNotice={initialNotice} />
    </Workspace>
  )
}

export function SecurityPage({ initialNotice }: { initialNotice?: string }) {
  const { client, session } = useApp()
  const [notice, setNotice] = useState(initialNotice ?? '')
  const [providers, setProviders] = useState<Provider[] | null>(null)

  useEffect(() => {
    let live = true
    client
      .request<{ providers: Provider[] }>('GET', '/api/v1/auth/oidc/providers')
      .then((d) => live && setProviders(d.providers ?? []))
      .catch(() => live && setProviders([]))
    return () => {
      live = false
    }
  }, [client])

  const notify = useCallback<Notify>((m) => setNotice(m), [])
  if (!session) return null

  return (
    <div className="account-sections">
        {notice && (
          <p className="notice" role="status">
            {notice}
            <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
          </p>
        )}
        <ProfileSection />
        <AppearanceSection notify={notify} />
        <PasskeysSection notify={notify} />
        <TotpSection notify={notify} />
        {providers && providers.length > 0 && <LinkedAccountsSection providers={providers} notify={notify} />}
        <SessionsSection notify={notify} />
        <TokensSection notify={notify} />
        <NotificationsSection notify={notify} />
    </div>
  )
}
