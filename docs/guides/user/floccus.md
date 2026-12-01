---
title: Connect browsers with Floccus
summary: Create a connection with its own app password, then add it to the stock Floccus extension in Chrome, Edge, Brave or Firefox.
icon: sync
order: 90
keywords: floccus, sync, browser, chrome, edge, brave, firefox, connection, app password, nextcloud
screen: /connections
tour: connections-setup
related: user/sync-limits, user/sharing
---

# Connect browsers with Floccus

BookmarksSync syncs through the unmodified **Floccus** browser extension, using its **Nextcloud Bookmarks** account type. You don't need any other extension or helper.

## 1. Create a connection

1. Open **Connections**.
2. Enter a **Connection name**, for example the browser and computer it is for.
3. Under **Bookmarks**, choose **Your bookmarks** or one of the folders shared with you.
4. Under **Access**, choose **Read and write**, or **Read only (download changes)**.
5. Choose **Create connection**.

![The Connections page with the new connection form and three existing connections](images/connections.png)
_Connections: the form at the top, your existing connections below._

The app shows the **Server URL**, your **Username** and a new **App password**.

> **Warning:** The app password is shown only once. Copy it straight into Floccus. Your sign-in password never works for sync.

## 2. Add it to Floccus

Install Floccus from your browser's own extension store:

- **Chrome** and **Brave**: Chrome Web Store.
- **Edge**: Microsoft Edge Add-ons.
- **Firefox**: Firefox Browser Add-ons.

Then, in Floccus:

1. Add a new profile and choose **Nextcloud Bookmarks**.
2. Enter the Server URL, Username and App password exactly as shown.
3. Choose the browser folder to sync, and save.
4. Run the first sync.

Use one connection per browser profile. That way you can revoke one browser without touching the others.

## Manage connections

- The list shows each connection's scope, access and when it was last used.
- **Rename** changes only the name shown here. Floccus keeps working.
- **Revoke** stops that browser syncing immediately.
