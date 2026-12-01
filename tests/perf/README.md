# Organizer performance measurements

Repeatable timings for the bookmark organizer, used for the before/after numbers in
`docs/ACCEPTANCE_EVIDENCE.md`. Run them against disposable local servers only. Never
point them at a live server.

## Setup

Start a server on loopback with a fresh data directory and an administrator account:

```sh
mkdir -p /tmp/bms-perf && cd /tmp/bms-perf
printf '%s\n' 'choose-a-long-password' | bookmarksync user create --username perf.demo --password-stdin --admin --data-dir ./data
BOOKMARKSYNC_MANAGEMENT_CIDRS=127.0.0.0/8,::1/128 bookmarksync serve --listen 127.0.0.1:8081 --data-dir ./data --public-url http://localhost:8081
```

To compare two builds, run each with its own data directory and port.

## Scripts

| Script | What it does |
| --- | --- |
| `python3 -I seed.py <base> <user> <password> <count>` | Imports `<count>` synthetic bookmarks on `*.example.com` into nested folders (10,000 makes about 300 folders). |
| `python3 -I bench.py <base> <user> <password> [runs]` | Times the organizer's API requests (folder tree, folder list, ordered list, children, search, tags): median, p95 and payload size. |
| `node uibench.js <base> <user> <password> [runs] [rttMs]` | Drives Chromium through cold load, warm return, folder switch and search, timed inside the page with a MutationObserver. `rttMs` adds simulated network latency. Needs Playwright (`NODE_PATH=$(npm root -g)` works with a global install). |

`<base>` is `http://localhost:8081`. The scripts set the Origin header and pass the
`__Host-` session cookie by hand, because it is Secure and plain http would drop it.

## Reading the results

- **Cold**: a full page load of `/bookmarks` until the first bookmark row appears.
- **Warm**: leaving Bookmarks inside the app and coming back. With the view cache, rows
  appear from memory with no request first. `warmBlank` counts runs that waited for the network.
- **Folder switch**: from the click until the new folder's own rows are shown.
- **Search**: includes the 250 ms typing debounce.

Report the hardware, browser version and run count with any numbers you publish.
