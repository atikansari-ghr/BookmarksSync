---
title: Network access, GeoIP and recovery
summary: Country and IP rules, the country database, trusted proxies and management networks, safe apply with automatic rollback, and local recovery commands.
icon: globe
order: 30
keywords: network, geoip, country, maxmind, ip rules, block, trust, trusted proxies, management cidrs, policy, rollback, recovery, sign-in protection
screen: /admin/security
tour: admin-network
related: admin/activity-health, admin/notifications
---

# Network access, GeoIP and recovery

Every request passes a network check before it reaches sign-in, sync or the API. Open **Administration → Security & Access**. It has three tabs.

![Security & Access with the Access policy, Country database and Sign-in protection tabs](images/admin-security-tabs.png)
_Security & Access and its three tabs._

## Access policy

- **Country rules**: an allow list or block list of country codes. Turning country filtering off skips country rules only. IP block rules still apply.
- **Unknown locations**: what happens when an address has no country, including when the country database is missing. Denied by default.
- **Temporary country allowances**: allow a country between a start and end time, with a reason. They expire on their own.
- **IP and network rules**: **Block** refuses an address or range everywhere. **Trust** skips the country check for a range you control.

Blocks always win over trust rules and allowances.

### Apply safely

1. Make your change, then choose **Preview** to see your own result and an optional **Test address**.
2. Choose **Apply change**. The change takes effect at once, as a pending change.
3. Within 120 seconds choose **Keep this change**, from a connection the new rules still allow. If you don't, the change is rolled back automatically, even across a restart.

**Undo now** cancels a pending change. Only one change can wait at a time.

## Country database

The tab shows the loaded edition and build date, who manages the file, and recent updates.

When the server manages the database, you can:

- Enter a **MaxMind account ID** and **MaxMind license key**. The key is encrypted and never shown again.
- Choose **Update now**.
- **Upload country database file**.
- Set a **Weekly update** day and time.

When the host manages the database, this tab shows status only.

## Sign-in protection

Repeated failed sign-ins from one address block that address on every route for a while. Here you can:

- Change the threshold, the window and the block length.
- See active blocks and choose **Unblock**.
- Use **Block an address** to block one address yourself.

You can't block the address you are signed in from.

## Host settings and recovery

Some settings belong to the host and can't be changed in the app:

- **Trusted proxies** (`BOOKMARKSYNC_TRUSTED_PROXIES`): only these proxy peers may pass on the visitor's address through `X-Forwarded-For`.
- **Management networks** (`BOOKMARKSYNC_MANAGEMENT_CIDRS`): explicit ranges that skip country rules. They are your way back in if country lookups fail. Blocks still apply to them.

If you lock yourself out, run these on the server. They need no network:

```sh
bookmarksync network policy --data-dir /var/lib/bookmarksync
bookmarksync network reset-geo --data-dir /var/lib/bookmarksync
bookmarksync network unblock --all --data-dir /var/lib/bookmarksync
```

`reset-geo` restores the default policy at once. Use example addresses from your own network. Never paste real addresses into shared notes.
