import type { WorkspaceKind } from '../appearance'

export type NavKey =
  | 'dashboard' | 'bookmarks' | 'favorites' | 'shared' | 'trash'
  | 'tags' | 'shortcuts' | 'duplicates' | 'link-checks'
  | 'connections' | 'alerts' | 'account' | 'help'
  | 'admin' | 'admin-users' | 'admin-security' | 'admin-activity' | 'admin-notifications'
  | 'admin-backups' | 'admin-updates' | 'admin-settings'

export interface NavItem { key: NavKey; to: string; label: string }
export interface NavGroup { label: string; items: NavItem[] }

/** My Bookmarks navigation, grouped (spec section 4). */
export const BOOKMARKS_NAV: NavGroup[] = [
  { label: 'Library', items: [
    { key: 'dashboard', to: '/dashboard', label: 'Dashboard' },
    { key: 'bookmarks', to: '/bookmarks', label: 'Bookmarks' },
    { key: 'favorites', to: '/favorites', label: 'Favorites' },
    { key: 'shared', to: '/shared', label: 'Shared with me' },
  ] },
  { label: 'Organize', items: [
    { key: 'tags', to: '/tags', label: 'Tags' },
    { key: 'shortcuts', to: '/shortcuts', label: 'Shortcuts' },
    { key: 'duplicates', to: '/duplicates', label: 'Duplicates' },
    { key: 'link-checks', to: '/link-checks', label: 'Link checks' },
    { key: 'trash', to: '/trash', label: 'Trash' },
  ] },
  { label: 'You', items: [
    { key: 'connections', to: '/connections', label: 'Connections' },
    { key: 'alerts', to: '/alerts', label: 'Notifications' },
    { key: 'account', to: '/account', label: 'Security & appearance' },
    { key: 'help', to: '/help', label: 'Help & Guides' },
  ] },
]

/** Administration navigation: the eight groups of spec section 4. */
export const ADMIN_NAV: NavGroup[] = [
  { label: 'Administration', items: [
    { key: 'admin', to: '/admin', label: 'Overview' },
    { key: 'admin-users', to: '/admin/users', label: 'Users' },
    { key: 'admin-security', to: '/admin/security', label: 'Security & Access' },
    { key: 'admin-activity', to: '/admin/activity', label: 'Activity & Traffic' },
    { key: 'admin-notifications', to: '/admin/notifications', label: 'Notifications' },
    { key: 'admin-backups', to: '/admin/backups', label: 'Backups & Recovery' },
    { key: 'admin-updates', to: '/admin/updates', label: 'Updates' },
    { key: 'admin-settings', to: '/admin/settings', label: 'Appearance & Settings' },
  ] },
  { label: 'Help', items: [
    { key: 'help', to: '/help', label: 'Help & Guides' },
  ] },
]

export const workspaceOf = (key: NavKey): WorkspaceKind => (key === 'admin' || key.startsWith('admin-') ? 'admin' : 'bookmarks')
