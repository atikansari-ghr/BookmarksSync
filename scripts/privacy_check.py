#!/usr/bin/env python3
"""Privacy and secret check for tracked files (run in CI: python3 -I scripts/privacy_check.py).

Fails when a tracked file contains:
  * credential material: API tokens, private keys, bot tokens, assigned licence keys;
  * workstation paths (Windows user or project folders);
  * host-specific private IPv4 addresses in documentation or shipped source
    (tests may use private ranges; documentation uses RFC 5737 addresses such as
    192.0.2.0/24 and example.com names; generic ranges such as 10.0.0.0/8 are fine);
  * personal email addresses (documentation uses example.com);
  * images carrying text or EXIF metadata chunks (strip them before committing).

Reviewed exceptions live in scripts/privacy-allowlist.txt as `path-glob<TAB>substring`
lines: the required Git author address, third-party copyright notices and similar.
Matches are reported by file, line and category with the value masked, so the check
itself never prints a secret.
"""
import fnmatch
import ipaddress
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ALLOWLIST = os.path.join(ROOT, 'scripts', 'privacy-allowlist.txt')

SECRET = re.compile(
    r'(ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|gh[ousr]_[A-Za-z0-9]{30,}|sk-[A-Za-z0-9]{32,}'
    r'|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|xox[abprs]-[A-Za-z0-9-]{10,}'
    r'|\b\d{8,10}:AA[A-Za-z0-9_-]{30,}\b)'
)
LICENCE = re.compile(r'(?i)\b(?:GEOIPUPDATE_LICENSE_KEY|MAXMIND_LICENSE_KEY)\s*=\s*([A-Za-z0-9_]{12,})')
WORKSTATION = re.compile(r'\b[A-Za-z]:\\+(?:Users|Projects)\\+[^\s`"\']+')
IPV4 = re.compile(r'(?<![\w.])((?:\d{1,3}\.){3}\d{1,3})(?:/(\d{1,2}))?(?![\w.])')
# The last label must be alphabetic so tool@v1.2.3 and user@192.0.2.1 are not emails.
EMAIL = re.compile(r'[A-Za-z0-9._%+-]+@((?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,})\b')
SAFE_EMAIL_DOMAINS = ('example.com', 'example.org', 'example.net', 'users.noreply.github.com')
SAFE_EMAIL_SUFFIXES = ('.example', '.test', '.invalid', '.localhost', '.example.com')

PRIVATE = [ipaddress.ip_network(n) for n in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '100.64.0.0/10')]


def is_test(path):
    return (path.endswith(('_test.go', '.test.tsx', '.test.ts', '.test.mjs')) or '/test/' in path or '/testdata/' in path
            or path.startswith('tests/') or os.path.basename(path).startswith('test-'))


def load_allowlist():
    rules = []
    if os.path.exists(ALLOWLIST):
        for line in open(ALLOWLIST, encoding='utf-8'):
            line = line.rstrip('\n')
            if not line or line.startswith('#'):
                continue
            glob, _, needle = line.partition('\t')
            rules.append((glob, needle))
    return rules


def allowed(rules, path, value):
    return any(fnmatch.fnmatch(path, g) and n and n in value for g, n in rules)


def mask(v):
    return v[:3] + '…' + f'[{len(v)} chars]'


def png_metadata(data):
    pos, found = 8, []
    while pos + 8 <= len(data):
        length = int.from_bytes(data[pos:pos + 4], 'big')
        kind = data[pos + 4:pos + 8]
        if kind in (b'tEXt', b'iTXt', b'zTXt', b'eXIf'):
            found.append(kind.decode())
        if kind == b'IEND':
            break
        pos += 12 + length
    return found


def jpeg_metadata(data):
    return ['EXIF'] if b'Exif\0\0' in data[:65536] else []


def main():
    files = subprocess.run(['git', '-C', ROOT, 'ls-files', '-z'], capture_output=True, check=True).stdout.decode().split('\0')
    rules = load_allowlist()
    problems = []
    for path in filter(None, files):
        full = os.path.join(ROOT, path)
        if not os.path.isfile(full) or path in ('scripts/privacy_check.py', 'scripts/privacy-allowlist.txt'):
            continue
        data = open(full, 'rb').read()
        lower = path.lower()
        if lower.endswith('.png'):
            problems += [(path, 0, 'image-metadata', k) for k in png_metadata(data) if not allowed(rules, path, k)]
            continue
        if lower.endswith(('.jpg', '.jpeg')):
            problems += [(path, 0, 'image-metadata', k) for k in jpeg_metadata(data) if not allowed(rules, path, k)]
            continue
        if b'\0' in data[:8192]:
            continue
        text = data.decode('utf-8', 'replace')
        doc_or_source = not is_test(path)
        for n, line in enumerate(text.split('\n'), 1):
            for m in SECRET.finditer(line):
                if not allowed(rules, path, m.group(0)):
                    problems.append((path, n, 'secret', mask(m.group(0))))
            for m in LICENCE.finditer(line):
                if not allowed(rules, path, m.group(1)):
                    problems.append((path, n, 'licence-key', mask(m.group(1))))
            for m in WORKSTATION.finditer(line):
                if not allowed(rules, path, m.group(0)):
                    problems.append((path, n, 'workstation-path', mask(m.group(0))))
            for m in EMAIL.finditer(line):
                domain = m.group(1).lower()
                if domain in SAFE_EMAIL_DOMAINS or domain.endswith(SAFE_EMAIL_SUFFIXES) or allowed(rules, path, m.group(0)):
                    continue
                if is_test(path) and domain.endswith(('.test', '.example')):
                    continue
                problems.append((path, n, 'email', mask(m.group(0))))
            if doc_or_source:
                for m in IPV4.finditer(line):
                    try:
                        addr = ipaddress.ip_address(m.group(1))
                    except ValueError:
                        continue
                    prefix = int(m.group(2)) if m.group(2) else 32
                    if not any(addr in net for net in PRIVATE):
                        continue
                    # A generic range (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16) is a technical
                    # reference; a host or narrow subnet describes somebody's network.
                    if prefix <= 16 and int(addr) & ((1 << (32 - prefix)) - 1) == 0:
                        continue
                    if allowed(rules, path, m.group(0)):
                        continue
                    problems.append((path, n, 'private-address', mask(m.group(0))))
    for path, n, kind, value in problems:
        print(f'{path}:{n}: {kind}: {value}')
    if problems:
        print(f'\n{len(problems)} privacy finding(s). Replace private values with example.com names, RFC 5737 '
              'addresses (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24) or placeholders, strip image metadata, '
              'or add a reviewed exception to scripts/privacy-allowlist.txt.', file=sys.stderr)
        return 1
    print(f'privacy check: {len(files) - 1} tracked files clean')
    return 0


if __name__ == '__main__':
    sys.exit(main())
