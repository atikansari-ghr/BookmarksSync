import { useCallback, useEffect, useState } from 'react'
import { type Provider } from '../api'
import { useApp } from '../context'
import { ACCOUNT_TAB, TabPanel, Tabs, Workspace } from '../components/Workspace'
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

export type AccountTab = 'security' | 'sessions' | 'appearance'
const TABS: { value: AccountTab; label: string }[] = [
  { value: 'security', label: 'Security' },
  { value: 'sessions', label: 'Sessions' },
  { value: 'appearance', label: 'Appearance' },
]

/** The tab named in the address (?tab=sessions), so help links and reloads land on it. */
function tabFromUrl(): AccountTab {
  const t = new URLSearchParams(window.location.search).get('tab')
  return TABS.some((x) => x.value === t) ? (t as AccountTab) : 'security'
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
  const [tab, setTab] = useState<AccountTab>(tabFromUrl)
  // The account menu can target a tab while this page is already open.
  useEffect(() => {
    const showTabs = () => document.querySelector('[data-tour="account-tabs"]')?.scrollIntoView?.({ block: 'start' })
    // Arriving on the Appearance tab (account menu or a link): bring the tabs into view, which on phones sit below the profile.
    if (tabFromUrl() === 'appearance') requestAnimationFrame(showTabs)
    const onTab = (e: Event) => {
      const t = (e as CustomEvent<string>).detail
      setTab(TABS.some((x) => x.value === t) ? (t as AccountTab) : 'security')
      if (t === 'appearance') showTabs()
    }
    window.addEventListener(ACCOUNT_TAB, onTab)
    return () => window.removeEventListener(ACCOUNT_TAB, onTab)
  }, [])
  function choose(next: AccountTab) {
    setTab(next)
    const url = new URL(window.location.href)
    if (next === 'security') url.searchParams.delete('tab')
    else url.searchParams.set('tab', next)
    window.history.replaceState(null, '', url.pathname + url.search + url.hash)
  }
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
      <div data-tour="account-tabs">
        <Tabs label="Account settings" tabs={TABS} value={tab} onChange={choose} />
      </div>
      <TabPanel value={tab}>
        {tab === 'security' && (
          <>
            <PasskeysSection notify={notify} />
            <TotpSection notify={notify} />
            {providers && providers.length > 0 && <LinkedAccountsSection providers={providers} notify={notify} />}
            <TokensSection notify={notify} />
            <NotificationsSection notify={notify} />
          </>
        )}
        {tab === 'sessions' && <SessionsSection notify={notify} />}
        {tab === 'appearance' && <AppearanceSection notify={notify} />}
      </TabPanel>
    </div>
  )
}
