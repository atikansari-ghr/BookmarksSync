---
title: Backups and restore
summary: Schedule weekly and monthly backups, add destinations, keep encryption recovery keys safe, and restore from the command line.
icon: archive
order: 60
keywords: backup, restore, schedule, destination, rclone, nfs, smb, cifs, windows share, nas, mount, encryption, recovery key, retention
screen: /admin/backups
related: admin/updates, admin/notifications
---

# Backups and restore

Open **Administration → Backups & Recovery**.

## Schedule

Set the time zone, the weekly and monthly times, and how many backups to keep, then choose **Save schedule**. Schedules stay off until you turn them on. A run missed while the server was down is skipped, not caught up.

## Destinations

A destination can be:

- a **local folder** on the server,
- an **SMB / Windows share** on a NAS or Windows PC,
- an **NFS share (mounted from here)**,
- an **NFS folder already mounted on the host**, or
- an **rclone remote** that the host has already set up.

1. Add the destination and choose **Test destination**.
2. Optionally turn on encryption for that destination.
3. Choose **Save destination**.

> **Warning:** With encryption on, choose **Download recovery key** and store the key somewhere safe, away from the server and the backups. Without it, encrypted backups can't be read. The server never backs up recovery keys.

### SMB / Windows shares

Enter the server name or IP address, the share name, an optional folder inside the share, and the user name and password (and a domain or workgroup if your NAS needs one). BookmarksSync connects to the share itself over SMB 2/3, so nothing is mounted on the host and no host setup is needed.

The password is encrypted with this server's private key. It is never shown again, never written to logs and never sent back to the browser. When you edit the destination, leave **Password** empty to keep the saved one.

### NFS shares

Enter the server, the export path (for example `/volume1/backups`), an optional folder, the NFS version and any extra mount options. Then use **Mount** and **Unmount** in the destination list. The status shows **Mounted**, **Not mounted** or why a mount failed, for example when the server refuses this host or the export does not exist. Backups mount the share again when they run, and a share that was mounted is mounted again after the host restarts.

The app does not run with root rights, so NFS mounts are done by a small helper on the host that an administrator installs once:

On a Docker host:

```sh
sudo bash scripts/share-helper/setup.sh --image <your BookmarksSync image>
docker compose -f compose.yaml -f compose.shares.yaml up -d --force-recreate bookmarksync
```

On a Debian service install:

```sh
sudo bash scripts/share-helper/setup.sh --native
sudo systemctl restart bookmarksync
```

> **Note:** The host needs the NFS client (`nfs-common`). In an unprivileged Proxmox LXC the kernel blocks NFS mounts; allow NFS in the container's features or use an SMB share instead.

**Recent runs** shows each run and whether it was verified. Removing a destination stops future runs but leaves its files in place.

## What a backup contains

A backup holds the database, the private runtime settings, branding images and profile photos. Treat backup files as secrets, because they contain sign-in settings.

## Restore

Restore runs on the server, from the command line, while the service is stopped:

```sh
bookmarksync backup verify --file /backup/bookmarksync-example.zip
```

See the repository's backup and restore documentation for full and user-only restore steps.
