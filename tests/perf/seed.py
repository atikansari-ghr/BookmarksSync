"""Seed a synthetic collection: N bookmarks over nested folders, via the import API."""
import json, sys, random, http.cookiejar, urllib.request
base, user, pw, total = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
random.seed(7)
op = urllib.request.build_opener()
COOKIE=[None]
def req(method, path, body=None, ctype='application/json', csrf=None):
    data = body if isinstance(body, (bytes, type(None))) else json.dumps(body).encode()
    r = urllib.request.Request(base + path, data=data, method=method)
    r.add_header('Accept', 'application/json'); r.add_header('Origin', base)
    if data is not None: r.add_header('Content-Type', ctype)
    if csrf: r.add_header('X-CSRF-Token', csrf)
    if COOKIE[0]: r.add_header('Cookie', COOKIE[0])
    with op.open(r) as resp:
        sc = resp.headers.get('Set-Cookie')
        if sc: COOKIE[0] = sc.split(';')[0]
        t = resp.read()
        return json.loads(t) if t else None
s = req('POST', '/api/v1/auth/login', {'username': user, 'password': pw})
csrf = s['csrfToken']
roots = req('GET', '/api/v1/folders?parent=-1&depth=1')['folders']
bar = roots[0]['id']
topics = ['Research','Work','Personal','Docs','Tools','Reading','Recipes','Travel','Music','News','Design','Finance']
words = ['alpha','bravo','cedar','delta','ember','fjord','grove','harbor','iris','juniper','kestrel','lumen','maple','nova','orbit','prism']
n = 0; batch = 0
while n < total:
    batch += 1
    parts = ['<!DOCTYPE NETSCAPE-Bookmark-file-1>\n<DL><p>\n']
    count = 0
    for t in range(10):
        if n >= total or count > 1800: break
        parts.append(f'<DT><H3>{random.choice(topics)} {batch}-{t}</H3>\n<DL><p>\n')
        count += 1
        for sub in range(4):
            parts.append(f'<DT><H3>{random.choice(words).title()} {sub}</H3>\n<DL><p>\n')
            count += 1
            for i in range(40):
                if n >= total: break
                w = random.choice(words)
                parts.append(f'<DT><A HREF="https://{w}{n % 300}.example.com/page/{n}" TAGS="{w},{random.choice(topics).lower()}">{w.title()} page {n}</A>\n')
                n += 1; count += 1
            parts.append('</DL><p>\n')
        parts.append('</DL><p>\n')
    parts.append('</DL><p>\n')
    r = req('POST', f'/api/v1/import?folder={bar}', ''.join(parts).encode(), 'text/html', csrf)
    print('batch', batch, r, file=sys.stderr)
print('seeded', n)
