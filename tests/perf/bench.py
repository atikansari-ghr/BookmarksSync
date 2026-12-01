"""Repeatable endpoint timings (median/p95) and payload sizes for the organizer's requests."""
import json, sys, time, statistics, urllib.request
base, user, pw = sys.argv[1], sys.argv[2], sys.argv[3]
runs = int(sys.argv[4]) if len(sys.argv) > 4 else 30
op = urllib.request.build_opener(); COOKIE=[None]
def req(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    r = urllib.request.Request(base + path, data=data, method=method)
    r.add_header('Accept', 'application/json'); r.add_header('Origin', base)
    if data is not None: r.add_header('Content-Type', 'application/json')
    if COOKIE[0]: r.add_header('Cookie', COOKIE[0])
    with op.open(r) as resp:
        sc = resp.headers.get('Set-Cookie')
        if sc: COOKIE[0] = sc.split(';')[0]
        return resp.read()
req('POST', '/api/v1/auth/login', {'username': user, 'password': pw})
tree = json.loads(req('GET', '/api/v1/folders?parent=-1&depth=1000'))['folders']
def deepest(nodes):
    for n in nodes:
        if n.get('children'):
            d = deepest(n['children'])
            if d: return d
        if n['type']=='folder' and not n.get('children'): pass
    for n in nodes:
        if n['type']=='folder': return n['id']
leaf = None
def walk(nodes, depth=0):
    global leaf
    for n in nodes:
        if n['type']=='folder':
            if depth>=2 and leaf is None: leaf=n['id']
            walk(n.get('children') or [], depth+1)
walk(tree)
cases = {
  'folder tree (depth 1000)': '/api/v1/folders?parent=-1&depth=1000',
  'list all, page 0 (200)': '/api/v1/bookmarks?folder=0&page=0&limit=200',
  f'list folder {leaf}': f'/api/v1/bookmarks?folder={leaf}&page=0&limit=200',
  f'list folder {leaf} sort=position': f'/api/v1/bookmarks?folder={leaf}&sort=position&page=0&limit=200',
  'children (bookmarks=true)': f'/api/v1/folders?parent={leaf}&depth=1&bookmarks=true',
  'search "maple"': '/api/v1/bookmarks?folder=0&q=maple&page=0&limit=200',
  'tags': '/api/v1/tags',
  'session': '/api/v1/auth/session',
}
print(f"{'case':32} {'median ms':>10} {'p95 ms':>8} {'bytes':>9}")
for name, path in cases.items():
    ts=[]; size=0
    for i in range(runs):
        t=time.perf_counter(); b=req('GET', path); ts.append((time.perf_counter()-t)*1000); size=len(b)
    ts.sort()
    print(f"{name:32} {statistics.median(ts):10.1f} {ts[int(len(ts)*0.95)-1]:8.1f} {size:9d}")
