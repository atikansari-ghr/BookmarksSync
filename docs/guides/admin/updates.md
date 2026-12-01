---
title: Software updates
summary: Check published builds, approve an update that restarts the service with a rollback backup, or apply one from the command line.
icon: download
order: 70
keywords: updates, upgrade, release, install, rollback, version
screen: /admin/updates
related: admin/backups
---

# Software updates

Open **Administration → Updates**. The page shows the **Installed commit** and the published builds.

- **Check now** reads the release catalog again.
- Pick a **Release**, tick **I approve installing this release**, and choose **Install selected update**. The service restarts and creates a rollback backup first.

Nothing is ever installed without your approval.

> **Note:** If the host doesn't have the restricted updater installed, the page says so. On Debian, apply a build with `bookmarksync upgrade --tag <release>`. The installer checks where the build came from and creates a rollback snapshot.

Take a fresh backup before an update, and check **Overview → Server health** afterwards.
