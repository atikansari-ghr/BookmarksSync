import { useMemo, useState } from 'react'
import { WorkspaceApi } from '../api'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'
import { TrashPanel } from '../sections/TrashPanel'

/** Trash for the signed-in person's own collection: restore, delete forever, or empty. */
export function TrashPage() {
  return (
    <Workspace current="trash" title="Trash" subtitle="Deleted bookmarks and folders stay here for 30 days before they are removed.">
      <Trash />
    </Workspace>
  )
}

function Trash() {
  const { client } = useApp()
  const api = useMemo(() => new WorkspaceApi(client), [client])
  const [notice, setNotice] = useState('')
  return (
    <>
      {notice && (
        <p className="notice" role="status">
          {notice}
          <button type="button" className="link-button" onClick={() => setNotice('')} aria-label="Dismiss message">Dismiss</button>
        </p>
      )}
      <div className="ws-card surface">
        <TrashPanel api={api} onChanged={() => undefined} onNotice={setNotice} />
      </div>
    </>
  )
}
