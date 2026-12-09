---
title: Network access, GeoIP and recovery
summary: Country and IP rules, the country database, trusted proxies and management networks, safe apply with automatic rollback, and local recovery commands.
icon: globe
order: 30
keywords: network, connections, connection status, blocked, x-forwarded-for, reverse proxy, tunnel, geoip, country, maxmind, ip rules, block, trust, trusted proxies, management cidrs, policy, rollback, recovery, sign-in protection
screen: /admin/security
tour: admin-network
related: admin/activity-health, admin/notifications
---

# Network access, GeoIP and recovery

Every request passes a network check before it reaches sign-in, sync or the API. Open **Administration → Security & Access**. It has four tabs.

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

## Connections

**Connections** lists who reached the server recently and how each request was judged. Use it when someone is refused and you don't know why. Each entry shows:

- the **judged address** (the one the access policy checked) and, if the request came through a proxy or tunnel, the **TCP peer** and the `X-Forwarded-For` header it sent;
- **Allowed**, **Refused** or **Blocked address**, with the reason and the matching rule (for example *Trusted network rule · 192.0.2.0/24*);
- the account that signed in, if any, the browser or app, the request type and how many requests were seen.

Filter by **Allowed** or **Refused**, search by address, account or browser, and leave **Live** on to refresh every few seconds. A refused entry explains what to change and offers **Copy trust rule** (the address as a /32 and, for IPv4, its /24) or **Copy trusted-proxy setting** when a proxy forwarded the visitor's address but isn't a trusted proxy.

The list is kept in server memory only, holds up to 500 distinct connections, and starts empty after a restart. **Clear** empties it.

### Reverse proxies and tunnels

When a reverse proxy or tunnel connector forwards traffic, the server sees the connector's address unless that connector is listed in `BOOKMARKSYNC_TRUSTED_PROXIES` on the host. Two common fixes:

- Trust the connector's address with an IP **Trust** rule, so everything arriving through it skips the country check.
- Or add the connector to `BOOKMARKSYNC_TRUSTED_PROXIES` and restart, so the visitor's own address (from `X-Forwarded-For`) is judged instead. Then trust the visitors' range, or let their countries through.

Tunnel and VPN client addresses usually come from shared carrier-grade NAT space and have no country, so they are refused as *Location unknown* unless a trust rule contains them. Check the judged address in **Connections** and make sure your rule's range really contains it.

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
