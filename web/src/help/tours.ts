import type { NavKey } from '../shell/nav'

/**
 * Walkthroughs and the route/target inventory (spec section 10). Every step points at
 * a stable `data-tour` attribute, never at coordinates. A step marked `optional` is
 * skipped when its target isn't rendered (for example a button only editors or
 * administrators see). Tours only point: they never click, type, submit or change
 * anything. test/helpTours.test.tsx renders each route and checks every target, so a
 * renamed or removed control fails the build instead of leaving a balloon pointing at
 * empty space.
 */
export interface TourStep {
  target: string
  title: string
  body: string
  optional?: boolean
}

export interface Tour {
  id: string
  title: string
  route: string
  admin?: boolean
  steps: TourStep[]
}

export const TOURS: Tour[] = [
  {
    id: 'bookmarks-basics',
    title: 'Bookmarks basics',
    route: '/bookmarks',
    steps: [
      { target: 'folder-tree', title: 'Your folders', body: 'Pick a folder to see what is inside. The order matches what your browsers sync.' },
      { target: 'bookmark-search', title: 'Search', body: 'Search titles, addresses and tags across this collection.' },
      { target: 'bookmark-layout', title: 'List or grid', body: 'Switch how bookmarks are shown. Your choice is remembered.' },
      { target: 'bookmark-new', title: 'Add a bookmark', body: 'New bookmark adds one to the selected folder. This walkthrough will not create anything.', optional: true },
      { target: 'bookmark-list', title: 'Bookmarks in this folder', body: 'Drag to reorder, tick to select several, or use Edit and Delete on each row. Deleting asks first and moves items to Trash.' },
    ],
  },
  {
    id: 'account-tabs',
    title: 'Your account',
    route: '/account',
    steps: [
      { target: 'profile-summary', title: 'Your profile', body: 'Your name, login, role and verified email. Only administrators can change profile details.' },
      { target: 'profile-actions', title: 'Administrator controls', body: 'As an administrator you can edit your own profile and photo here.', optional: true },
      { target: 'account-tabs', title: 'Settings tabs', body: 'Security holds passkeys, the authenticator app and tokens. Sessions lists where you are signed in. Appearance changes the look.' },
    ],
  },
  {
    id: 'connections-setup',
    title: 'Connect a browser',
    route: '/connections',
    steps: [
      { target: 'connection-form', title: 'Create a connection', body: 'Name the browser, choose which bookmarks it syncs, then create it. You get an app password just for that browser.' },
      { target: 'connection-access', title: 'Access', body: 'Read and write lets the browser change bookmarks. Read only only downloads changes.' },
      { target: 'connection-list', title: 'Your connections', body: 'Rename or revoke each browser on its own. Revoking stops it syncing at once.', optional: true },
    ],
  },
  {
    id: 'admin-users',
    title: 'Manage users',
    route: '/admin/users',
    admin: true,
    steps: [
      { target: 'users-add', title: 'Add a user', body: 'Invite by email, issue a temporary password, or set a password. Nothing is created until you confirm.' },
      { target: 'users-filters', title: 'Find accounts', body: 'Search by name or email, and filter by role and state.' },
      { target: 'users-table', title: 'Accounts', body: 'Each row shows role, state, usage and last sign-in. Manage opens profile, invitation, role and suspension actions.' },
    ],
  },
  {
    id: 'admin-network',
    title: 'Change network access safely',
    route: '/admin/security',
    admin: true,
    steps: [
      { target: 'security-tabs', title: 'Three areas', body: 'Access policy, the country database and sign-in protection each have a tab.' },
      { target: 'policy-preview', title: 'Preview first', body: 'Preview shows how the proposed rules treat your own connection and a test address. Nothing is stored.', optional: true },
      { target: 'policy-apply', title: 'Apply, then keep', body: 'Apply change takes effect at once. Press Keep this change within 120 seconds or it rolls back. This walkthrough never applies anything.', optional: true },
    ],
  },
  {
    id: 'help-basics',
    title: 'Using Help & Guides',
    route: '/help',
    steps: [
      { target: 'help-search', title: 'Search the guides', body: 'Type a word such as passkey or Floccus to find the right guide.' },
      { target: 'help-topics', title: 'Topics', body: 'Guides are grouped for everyone and, for administrators, for administration.' },
    ],
  },
]

export function tourById(id: string): Tour | undefined {
  return TOURS.find((t) => t.id === id)
}

/** The guide and walkthrough behind each screen's Learn more and Show me how. */
export const SCREEN_HELP: Partial<Record<NavKey, { article: string; tour?: string }>> = {
  dashboard: { article: 'user/getting-started' },
  bookmarks: { article: 'user/bookmarks', tour: 'bookmarks-basics' },
  favorites: { article: 'user/bookmarks' },
  shared: { article: 'user/sharing' },
  tags: { article: 'user/tags' },
  shortcuts: { article: 'user/shortcuts' },
  duplicates: { article: 'user/bookmarks' },
  'link-checks': { article: 'user/bookmarks' },
  trash: { article: 'user/trash' },
  connections: { article: 'user/floccus', tour: 'connections-setup' },
  alerts: { article: 'user/notifications' },
  account: { article: 'user/account-security', tour: 'account-tabs' },
  help: { article: 'user/getting-started', tour: 'help-basics' },
  admin: { article: 'admin/activity-health' },
  'admin-users': { article: 'admin/users', tour: 'admin-users' },
  'admin-security': { article: 'admin/network-access', tour: 'admin-network' },
  'admin-activity': { article: 'admin/activity-health' },
  'admin-notifications': { article: 'admin/notifications' },
  'admin-backups': { article: 'admin/backups' },
  'admin-updates': { article: 'admin/updates' },
  'admin-settings': { article: 'admin/appearance' },
}
