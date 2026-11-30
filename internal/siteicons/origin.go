package siteicons

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/url"
	"strings"
)

// Origin reduces a stored bookmark URL to the public origin whose icon may be fetched:
// scheme, lower-cased host and a non-default port. Userinfo, path, query and fragment are
// dropped, so nothing private from the saved URL ever leaves the server. ok is false for
// anything but an absolute http(s) URL with a host.
func Origin(raw string) (origin string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Opaque != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || strings.ContainsAny(host, " %/\\@") {
		return "", false
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if strings.Contains(host, ":") { // IPv6 literal
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	}
	return scheme + "://" + hostPort, true
}

// Key is the opaque cache identifier of an origin. It never appears in a URL or response
// that could be used to probe which sites are cached.
func Key(origin string) string {
	sum := sha256.Sum256([]byte("bookmarksync-site-icon\x00" + origin))
	return hex.EncodeToString(sum[:16])
}
