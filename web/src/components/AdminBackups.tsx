import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../api'
import { useApp } from '../context'

type Schedule = { weeklyEnabled: boolean; monthlyEnabled: boolean; timezone: string; weeklyDay: number; weeklyHour: number; weeklyMinute: number; monthlyDay: number; monthlyHour: number; monthlyMinute: number; weeklyRetention: number; monthlyRetention: number }
type Share = { host: string; port?: number; share?: string; export?: string; folder?: string; username?: string; domain?: string; password?: string; hasPassword?: boolean; nfsVersion?: string; options?: string[] }
type MountState = { state: 'mounted' | 'unmounted' | 'pending' | 'failed' | 'not_visible' | 'unavailable'; error?: string; updatedAt?: string }
type Kind = 'local' | 'nfs' | 'nfs_share' | 'smb' | 'rclone'
type Destination = { id?: string; label: string; kind: Kind; reference: string; enabled: boolean; encrypted: boolean; hasRecoveryKey?: boolean; share?: Share; mount?: MountState }
type BackupRun = { id: number; batchId: string; trigger: string; destinationId: string; destinationLabel: string; archiveName: string; state: string; sizeBytes: number; errorCode?: string; startedAt: string; finishedAt?: string }
type BackupData = { schedule: Schedule; destinations: Destination[]; runs: BackupRun[]; running: boolean; shareHelper?: boolean; nfsOptions?: string[] }

const defaultSchedule: Schedule = { weeklyEnabled: false, monthlyEnabled: false, timezone: 'Asia/Riyadh', weeklyDay: 0, weeklyHour: 3, weeklyMinute: 0, monthlyDay: 1, monthlyHour: 4, monthlyMinute: 0, weeklyRetention: 8, monthlyRetention: 12 }
const emptyDestination: Destination = { label: '', kind: 'local', reference: '', enabled: true, encrypted: false }
const emptyShare: Share = { host: '', share: '', export: '', folder: '', username: '', domain: '', password: '', nfsVersion: '', options: [] }
const kindLabels: Record<Kind, string> = { local: 'Local folder', nfs: 'NFS folder already mounted on the host', nfs_share: 'NFS share (mounted from here)', smb: 'SMB / Windows share', rclone: 'Configured rclone remote' }
const isShare = (kind: Kind) => kind === 'smb' || kind === 'nfs_share'
const mountLabels: Record<MountState['state'], string> = { mounted: 'Mounted', unmounted: 'Not mounted', pending: 'Waiting for host helper', failed: 'Mount failed', not_visible: 'Mounted on host, not visible to the app', unavailable: 'Share helper not installed' }
const mountErrors: Record<string, string> = {
  access_denied: 'the server refused access; check the export permissions for this host',
  export_not_found: 'the export path does not exist on the server',
  server_unreachable: 'the server could not be reached',
  mount_not_permitted: 'this host is not allowed to mount NFS (an unprivileged LXC needs NFS mounts enabled)',
  version_unsupported: 'the server does not support the selected NFS version',
  nfs_client_missing: 'NFS support is missing on the host (install nfs-common; inside an LXC the Proxmox host must allow NFS mounts)',
  mount_timeout: 'the mount timed out',
  mount_failed: 'the mount failed',
  unmount_failed: 'the unmount failed',
  share_busy: 'the share is in use',
  mount_not_visible: 'restart the app container with compose.shares.yaml',
  helper_no_answer: 'the host helper did not answer; check that bookmarksync-shares.path is running',
  mount_point_unsafe: 'the mount point on the host is unsafe',
  mount_point_unavailable: 'the mount point could not be created',
}
const days = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

export function AdminBackups() {
  const { client } = useApp()
  const [data, setData] = useState<BackupData | null>(null)
  const [schedule, setSchedule] = useState(defaultSchedule)
  const [destination, setDestination] = useState<Destination>(emptyDestination)
  const [editing, setEditing] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const load = useCallback(async (refreshSchedule = true) => {
    const response = await client.request<BackupData>('GET', '/api/v1/admin/backups')
    setData(response)
    if (refreshSchedule) setSchedule(response.schedule ?? defaultSchedule)
  }, [client])

  useEffect(() => { void load().catch((e: unknown) => setError(e instanceof ApiError ? e.message : 'Backup settings could not be loaded.')) }, [load])
  useEffect(() => {
    if (!data?.running) return
    const timer = window.setInterval(() => { void load(false).catch(() => undefined) }, 4000)
    return () => window.clearInterval(timer)
  }, [data?.running, load])

  async function saveSchedule() {
    setBusy(true); setError(''); setNotice('')
    try { await client.request('PUT', '/api/v1/admin/backups/schedule', schedule); setNotice('Backup schedule saved.'); await load() }
    catch (e) { setError(e instanceof ApiError ? e.message : 'Backup schedule could not be saved.') }
    finally { setBusy(false) }
  }

  async function testDestination() {
    setBusy(true); setError(''); setNotice('')
    try { await client.request('POST', '/api/v1/admin/backups/destinations/test', toRequest(destination)); setNotice('Destination test passed. Temporary test data was removed.') }
    catch (e) { setError(e instanceof ApiError ? e.message : 'Destination test failed.') }
    finally { setBusy(false) }
  }

  async function saveDestination() {
    setBusy(true); setError(''); setNotice('')
    try {
      const path = destination.id ? `/api/v1/admin/backups/destinations/${destination.id}` : '/api/v1/admin/backups/destinations'
      await client.request(destination.id ? 'PUT' : 'POST', path, toRequest(destination))
      setDestination(emptyDestination); setEditing(''); setNotice('Backup destination saved.'); await load()
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Backup destination could not be saved.') }
    finally { setBusy(false) }
  }

  async function downloadRecoveryKey(id: string) {
    if (!window.confirm('Download this destination recovery key now and store it separately from the backup archives? Anyone with the key and an archive can read the backup.')) return
    setBusy(true); setError(''); setNotice('')
    try {
      const response = await client.request<{ recoveryKey: string }>('GET', `/api/v1/admin/backups/destinations/${id}/recovery-key`)
      const blob = new Blob([`${response.recoveryKey}\n`], { type: 'text/plain;charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a'); anchor.href = url; anchor.download = `bookmarksync-${id}-recovery-key.txt`; anchor.click()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
      setNotice('Recovery key downloaded. Store it separately from your backup files.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Recovery key could not be downloaded.') }
    finally { setBusy(false) }
  }

  async function removeDestination(id: string) {
    if (!window.confirm('Remove this destination from BookmarksSync? Existing backup files and its host recovery key will be left in place. Download and store the recovery key before removing this destination; it will no longer be downloadable here.')) return
    setBusy(true); setError(''); setNotice('')
    try { await client.request('DELETE', `/api/v1/admin/backups/destinations/${id}`); setNotice('Backup destination removed.'); await load() }
    catch (e) { setError(e instanceof ApiError ? e.message : 'Backup destination could not be removed.') }
    finally { setBusy(false) }
  }

  async function startNow() {
    setBusy(true); setError(''); setNotice('')
    try { await client.request('POST', '/api/v1/admin/backups/run'); setNotice('Backup started. This page will refresh its status automatically.'); await load() }
    catch (e) { setError(e instanceof ApiError ? e.message : 'Backup could not be started.') }
    finally { setBusy(false) }
  }

  async function changeMount(id: string, action: 'mount' | 'unmount') {
    setBusy(true); setError(''); setNotice('')
    try {
      const result = await client.request<MountState>('POST', `/api/v1/admin/backups/destinations/${id}/${action}`)
      if (result.state === 'mounted' && action === 'mount') setNotice('Share mounted.')
      else if (result.state === 'unmounted' && action === 'unmount') setNotice('Share unmounted. Backups mount it again when they run.')
      else setError(`${mountLabels[result.state] ?? result.state}${result.error ? `: ${mountErrors[result.error] ?? result.error.replaceAll('_', ' ')}` : ''}.`)
      await load(false)
    } catch (e) { setError(e instanceof ApiError ? e.message : 'The share request could not be completed.') }
    finally { setBusy(false) }
  }

  function editDestination(value: Destination) { setDestination({ ...value, share: value.share ? { ...emptyShare, ...value.share, password: '' } : undefined }); setEditing(value.id ?? 'new') }
  function setKind(kind: Kind) { setDestination({ ...destination, kind, reference: isShare(kind) ? '' : destination.reference, share: isShare(kind) ? { ...emptyShare, ...destination.share } : undefined }) }
  const share = destination.share ?? emptyShare
  function setShare(patch: Partial<Share>) { setDestination({ ...destination, share: { ...share, ...patch } }) }
  function toggleOption(option: string, on: boolean) {
    const current = (share.options ?? []).filter((o) => o !== option)
    setShare({ options: on ? [...current, option] : current })
  }

  return <section className="ws-card glass admin-section" aria-labelledby="backups-title">
    <div className="admin-section-head"><div><h2 id="backups-title">System backups</h2><p className="muted small">Compressed full-system archives include server and user settings. Remote credentials stay on the host.</p></div><button className="btn primary" type="button" disabled={busy || data?.running || !data?.destinations.some((d) => d.enabled)} onClick={() => void startNow()}>{data?.running ? 'Backup running…' : 'Run backup now'}</button></div>
    {error && <p className="error" role="alert">{error}</p>}{notice && <p className="success" role="status">{notice}</p>}
    {data && <>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); void saveSchedule() }}>
        <h3>Schedule</h3>
        <div className="admin-brand-grid">
          <label className="check"><input type="checkbox" checked={schedule.weeklyEnabled} onChange={(e) => setSchedule({ ...schedule, weeklyEnabled: e.target.checked })} />Weekly backups</label>
          <label className="field"><span>Day</span><select value={schedule.weeklyDay} onChange={(e) => setSchedule({ ...schedule, weeklyDay: Number(e.target.value) })}>{days.map((day, i) => <option key={day} value={i}>{day}</option>)}</select></label>
          <label className="field"><span>Time</span><input type="time" value={`${String(schedule.weeklyHour).padStart(2, '0')}:${String(schedule.weeklyMinute).padStart(2, '0')}`} onChange={(e) => { const [hour, minute] = e.target.value.split(':').map(Number); setSchedule({ ...schedule, weeklyHour: hour, weeklyMinute: minute }) }} /></label>
          <label className="field"><span>Keep weekly archives</span><input type="number" min={1} max={100} value={schedule.weeklyRetention} onChange={(e) => setSchedule({ ...schedule, weeklyRetention: Number(e.target.value) })} /></label>
          <label className="check"><input type="checkbox" checked={schedule.monthlyEnabled} onChange={(e) => setSchedule({ ...schedule, monthlyEnabled: e.target.checked })} />Monthly backups</label>
          <label className="field"><span>Day of month (1–28)</span><input type="number" min={1} max={28} value={schedule.monthlyDay} onChange={(e) => setSchedule({ ...schedule, monthlyDay: Number(e.target.value) })} /></label>
          <label className="field"><span>Time</span><input type="time" value={`${String(schedule.monthlyHour).padStart(2, '0')}:${String(schedule.monthlyMinute).padStart(2, '0')}`} onChange={(e) => { const [hour, minute] = e.target.value.split(':').map(Number); setSchedule({ ...schedule, monthlyHour: hour, monthlyMinute: minute }) }} /></label>
          <label className="field"><span>Keep monthly archives</span><input type="number" min={1} max={100} value={schedule.monthlyRetention} onChange={(e) => setSchedule({ ...schedule, monthlyRetention: Number(e.target.value) })} /></label>
          <label className="field"><span>Time zone (IANA)</span><input value={schedule.timezone} onChange={(e) => setSchedule({ ...schedule, timezone: e.target.value })} placeholder="Asia/Riyadh" /></label>
        </div>
        <p className="muted small">Missed schedule times are skipped after downtime. Weekly and monthly retention are managed separately.</p>
        <div className="actions"><button className="btn primary" type="submit" disabled={busy}>Save schedule</button></div>
      </form>

      <div className="stack">
        <h3>Destinations</h3>
        <p className="muted small">Local paths must exist. SMB shares are reached directly with the user name and password you enter here; the password is encrypted and never shown again. NFS shares are mounted from this page by the host share helper. Configure rclone remotes on the host, then enter a path such as <code>nas:bookmarks</code>. After a destination has backup history, its type and location are fixed; add a new destination to change where future archives go.</p>
        {data.destinations.length ? <ul className="admin-activity">{data.destinations.map((item) => <li key={item.id}><span><strong>{item.label}</strong> · {kindLabels[item.kind] ?? item.kind} · {item.reference} · {item.enabled ? 'Enabled' : 'Disabled'} · {item.encrypted ? 'Encrypted' : 'Plain'}{item.encrypted && !item.hasRecoveryKey ? ' · Recovery key unavailable' : ''}{item.kind === 'smb' && item.share?.username ? ` · as ${item.share.domain ? `${item.share.domain}\\` : ''}${item.share.username}` : ''}{item.mount && <> · <span className={`badge${item.mount.state === 'mounted' ? '' : item.mount.state === 'failed' || item.mount.state === 'not_visible' ? ' danger' : ' warn'}`}>{mountLabels[item.mount.state] ?? item.mount.state}{item.mount.error ? ` (${mountErrors[item.mount.error] ?? item.mount.error.replaceAll('_', ' ')})` : ''}</span></>}</span><span className="actions">{item.kind === 'nfs_share' && item.id && (item.mount?.state === 'mounted' || item.mount?.state === 'not_visible'
          ? <button className="btn ghost small" type="button" disabled={busy || data.running} onClick={() => void changeMount(item.id!, 'unmount')}>Unmount</button>
          : <button className="btn ghost small" type="button" disabled={busy || !data.shareHelper} onClick={() => void changeMount(item.id!, 'mount')}>Mount</button>)}{item.encrypted && item.hasRecoveryKey && item.id && <button className="btn ghost small" type="button" disabled={busy} onClick={() => void downloadRecoveryKey(item.id!)}>Download recovery key</button>}<button className="btn ghost small" type="button" onClick={() => editDestination(item)}>Edit</button><button className="btn ghost small" type="button" disabled={busy} onClick={() => item.id && void removeDestination(item.id)}>Remove</button></span></li>)}</ul> : <p className="muted">No backup destinations configured.</p>}
        <form className="stack" onSubmit={(e) => { e.preventDefault(); void saveDestination() }}>
          <h4>{editing ? 'Edit destination' : 'Add destination'}</h4>
          <div className="admin-brand-grid">
            <label className="field"><span>Label</span><input maxLength={80} value={destination.label} onChange={(e) => setDestination({ ...destination, label: e.target.value })} /></label>
            <label className="field"><span>Type</span><select value={destination.kind} onChange={(e) => setKind(e.target.value as Kind)}>{(['local', 'smb', 'nfs_share', 'nfs', 'rclone'] as Kind[]).map((kind) => <option key={kind} value={kind}>{kindLabels[kind]}</option>)}</select></label>
            {!isShare(destination.kind) && <label className="field"><span>{destination.kind === 'rclone' ? 'Remote path' : 'Absolute host folder path'}</span><input value={destination.reference} onChange={(e) => setDestination({ ...destination, reference: e.target.value })} placeholder={destination.kind === 'rclone' ? 'nas:bookmarks' : '/mnt/backup/bookmarksync'} /></label>}
            {isShare(destination.kind) && <>
              <label className="field"><span>Server</span><input value={share.host} onChange={(e) => setShare({ host: e.target.value })} placeholder="nas.local or 192.0.2.20" autoComplete="off" /></label>
              {destination.kind === 'smb'
                ? <label className="field"><span>Share name</span><input value={share.share ?? ''} onChange={(e) => setShare({ share: e.target.value })} placeholder="backups" /></label>
                : <label className="field"><span>Export path</span><input value={share.export ?? ''} onChange={(e) => setShare({ export: e.target.value })} placeholder="/volume1/backups" /></label>}
              <label className="field"><span>Folder inside the share (optional)</span><input value={share.folder ?? ''} onChange={(e) => setShare({ folder: e.target.value })} placeholder="bookmarksync" /></label>
              <label className="field"><span>Port (optional)</span><input type="number" min={1} max={65535} value={share.port || ''} onChange={(e) => setShare({ port: e.target.value ? Number(e.target.value) : 0 })} placeholder={destination.kind === 'smb' ? '445' : '2049'} /></label>
            </>}
            {destination.kind === 'smb' && <>
              <label className="field"><span>User name</span><input value={share.username ?? ''} onChange={(e) => setShare({ username: e.target.value })} autoComplete="off" /></label>
              <label className="field"><span>Domain or workgroup (optional)</span><input value={share.domain ?? ''} onChange={(e) => setShare({ domain: e.target.value })} placeholder="WORKGROUP" autoComplete="off" /></label>
              <label className="field"><span>Password</span><input type="password" value={share.password ?? ''} onChange={(e) => setShare({ password: e.target.value })} placeholder={share.hasPassword ? 'Saved; leave empty to keep it' : ''} autoComplete="new-password" /></label>
            </>}
            {destination.kind === 'nfs_share' && <>
              <label className="field"><span>NFS version</span><select value={share.nfsVersion ?? ''} onChange={(e) => setShare({ nfsVersion: e.target.value })}><option value="">Automatic</option><option value="3">NFSv3</option><option value="4">NFSv4</option><option value="4.1">NFSv4.1</option><option value="4.2">NFSv4.2</option></select></label>
            </>}
            <label className="check"><input type="checkbox" checked={destination.enabled} onChange={(e) => setDestination({ ...destination, enabled: e.target.checked })} />Use for backups</label>
            <label className="check"><input type="checkbox" checked={destination.encrypted} onChange={(e) => setDestination({ ...destination, encrypted: e.target.checked })} />Encrypt backup archives at this destination</label>
          </div>
          {destination.kind === 'nfs_share' && <fieldset className="stack share-options"><legend>Mount options (optional)</legend><div className="row wrap">{(data.nfsOptions ?? []).map((option) => <label key={option} className="check"><input type="checkbox" checked={(share.options ?? []).includes(option)} onChange={(e) => toggleOption(option, e.target.checked)} /><code>{option}</code></label>)}</div><p className="muted small">The helper always mounts with <code>nosuid,nodev,noexec</code> and uses a soft mount unless you pick <code>hard</code>, so an unreachable server fails a backup instead of hanging it.</p></fieldset>}
          {destination.kind === 'nfs_share' && !data.shareHelper && <p className="warning-box small" role="note">The NFS share helper is not installed on this host, so shares cannot be mounted yet. On the host run <code>sudo bash scripts/share-helper/setup.sh --image &lt;image&gt;</code> (Docker, then add <code>compose.shares.yaml</code>) or <code>--native</code> (Debian service). See Help &amp; Guides → Backups and restore.</p>}
          {destination.kind === 'smb' && <p className="muted small">BookmarksSync connects to the share itself (SMB 2/3); nothing is mounted on the host. Test the destination to check the user name and password.</p>}
          <p className="muted small">Encryption is off by default. Download the recovery key and store it separately; losing it makes encrypted archives unrecoverable.</p>
          <div className="actions"><button className="btn ghost" type="button" disabled={busy} onClick={() => void testDestination()}>Test destination</button><button className="btn primary" type="submit" disabled={busy}>Save destination</button>{editing && <button className="btn ghost" type="button" onClick={() => { setDestination(emptyDestination); setEditing('') }}>Cancel</button>}</div>
        </form>
      </div>

      <div className="stack"><h3>Recent runs</h3>{data.runs.length ? <ul className="admin-activity">{data.runs.map((run) => <li key={run.id}><span><strong>{run.destinationLabel}</strong> · {run.trigger} · {run.state}{run.errorCode ? ` (${run.errorCode.replaceAll('_', ' ')})` : ''}</span><span className="muted">{new Date(run.startedAt).toLocaleString()} · {run.sizeBytes ? formatBytes(run.sizeBytes) : '—'}</span></li>)}</ul> : <p className="muted">No backup runs yet.</p>}</div>
    </>}
  </section>
}

function toRequest(value: Destination) {
  const { hasRecoveryKey: _hasRecoveryKey, mount: _mount, share, ...rest } = value
  if (!isShare(value.kind) || !share) return rest
  const { hasPassword: _hasPassword, ...shareFields } = share
  const clean: Share = { ...shareFields, port: shareFields.port || undefined }
  if (value.kind === 'smb') { delete clean.export; delete clean.nfsVersion; delete clean.options; if (!clean.password) delete clean.password }
  else { delete clean.share; delete clean.username; delete clean.domain; delete clean.password }
  return { ...rest, reference: '', share: clean }
}

function formatBytes(value: number) { if (!value) return '0 B'; const n = Math.floor(Math.log(value) / Math.log(1024)); return `${(value / 1024 ** n).toLocaleString(undefined, { maximumFractionDigits: n ? 1 : 0 })} ${['B', 'KB', 'MB', 'GB', 'TB'][n]}` }
