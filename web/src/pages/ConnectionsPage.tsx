import { useCallback, useState } from 'react'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'
import { ConnectionsSection } from '../sections/Connections'

/** Browser and Floccus connections for the signed-in account. */
export function ConnectionsPage() {
  return (
    <Workspace current="connections" title="Connections" subtitle="Browsers and apps that sync with your account, and how to add another.">
      <Connections />
    </Workspace>
  )
}

function Connections() {
  const { session } = useApp()
  const [notice, setNotice] = useState('')
  const notify = useCallback((m: string) => setNotice(m), [])
  return (
    <div className="account-sections">
      {notice && (
        <p className="notice" role="status">
          {notice}
          <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
        </p>
      )}
      <ConnectionsSection notify={notify} username={session?.user.username ?? ''} />
    </div>
  )
}
