---
title: Backups and restore
summary: Schedule weekly and monthly backups, add destinations, keep encryption recovery keys safe, and restore from the command line.
icon: archive
order: 60
keywords: backup, restore, schedule, destination, rclone, nfs, encryption, recovery key, retention
screen: /admin/backups
related: admin/updates, admin/notifications
---

# Backups and restore

Open **Administration → Backups & Recovery**.

## Schedule

Set the time zone, the weekly and monthly times, and how many backups to keep, then choose **Save schedule**. Schedules stay off until you turn them on. A run missed while the server was down is skipped, not caught up.

## Destinations

A destination is a **local folder**, an **NFS mount** or an **rclone remote** that the host has already set up. The app never stores cloud provider credentials.

1. Add the destination and choose **Test destination**.
2. Optionally turn on encryption for that destination.
3. Choose **Save destination**.

> **Warning:** With encryption on, choose **Download recovery key** and store the key somewhere safe, away from the server and the backups. Without it, encrypted backups can't be read. The server never backs up recovery keys.

**Recent runs** shows each run and whether it was verified. Removing a destination stops future runs but leaves its files in place.

## What a backup contains

A backup holds the database, the private runtime settings, branding images and profile photos. Treat backup files as secrets, because they contain sign-in settings.

## Restore

Restore runs on the server, from the command line, while the service is stopped:

```sh
bookmarksync backup verify --file /backup/bookmarksync-example.zip
```

See the repository's backup and restore documentation for full and user-only restore steps.
