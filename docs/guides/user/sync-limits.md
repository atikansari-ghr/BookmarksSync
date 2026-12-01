---
title: What sync can and cannot do
summary: The limits of syncing through Floccus, which browser details are kept, and what to check when a sync fails.
icon: info
order: 100
keywords: sync, limitations, floccus, troubleshooting, separators, favicons, order, conflict, error
screen: /connections
related: user/floccus, user/trash
---

# What sync can and cannot do

BookmarksSync stores what Floccus sends through the Nextcloud Bookmarks protocol: folders, bookmark titles, addresses, tags and the order of items in each folder.

## What is not synced

- Browser data that the Nextcloud Bookmarks protocol doesn't carry stays in the browser. BookmarksSync doesn't promise to keep browser-native extras such as visit history or browser keyword fields.
- Favorites (stars) and web shortcuts belong to BookmarksSync only. They are not sent to browsers.
- A shared folder syncs only through its own connection. It never appears inside your main collection's sync.

## Good habits

- Let the first sync of a new browser finish before you change bookmarks in two places at once.
- If two browsers change the same folder at the same moment, Floccus decides the result on its next run. Check Trash if something seems to be missing.

## When a sync fails

1. Check that the connection still appears under **Connections** and wasn't revoked.
2. Check that Floccus uses the **Nextcloud Bookmarks** type and the app password, not your sign-in password.
3. If your network address was blocked after repeated failures, wait for the block to end or ask an administrator.

> **Note:** BookmarksSync doesn't change or extend Floccus. Behavior inside the extension, such as its sync strategy and timing, is set in Floccus itself.
