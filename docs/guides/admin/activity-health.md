---
title: Activity, traffic and server health
summary: Read the overview, server health, the security audit log, traffic totals and administrator changes, and export them.
icon: pulse
order: 50
keywords: activity, audit, traffic, health, cpu, memory, disk, uptime, export, retention, overview
screen: /admin/activity
related: admin/network-access, admin/backups
---

# Activity, traffic and server health

## Overview

**Administration → Overview** summarizes accounts, storage, browser connections, the last backup and the installed release. **Server health** shows CPU, memory, disk, uptime and whether the database is ready.

> **Note:** A recent browser contact doesn't prove that a sync finished. Bookmark titles, addresses, tags and searches are never shown in Administration.

## Audit & traffic

Open **Administration → Activity & Traffic**.

- **Security audit log**: sign-ins, blocks, unblocks and setting changes. Use **Filter by event** and **Filter by outcome**. **Show older entries** loads more.
- **Traffic**: requests per hour by kind, result, country and **Access decision**, for a chosen **Traffic period**.
- **Export audit log** and **Export traffic totals** download the data. Exporting asks for your password again if you haven't signed in recently.
- **Activity settings**: how long to keep records, and whether to count traffic at all.

The audit log stores event codes, outcomes, account numbers and the client address. It never stores typed usernames, passwords, request paths or bookmark data.

## Administrator changes

The **Administrator changes** tab lists changes made by administrators, newest first.
