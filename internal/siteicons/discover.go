package siteicons

import (
	"bytes"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const maxHTMLTokens = 20000

// discoverIcons scans an origin's root page (already bounded to MaxHTMLBytes) for
// <link rel="icon">-style elements and returns at most maxCandidates absolute http(s)
// URLs, best first. Parsing stops at </head> or <body> and after maxHTMLTokens tokens; no
// script runs and nothing else in the page is used.
func discoverIcons(body []byte, base *url.URL) []*url.URL {
	type cand struct {
		u     *url.URL
		score int
		order int
	}
	var out []cand
	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(64 << 10)
	for i := 0; i < maxHTMLTokens; i++ {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		name, hasAttr := z.TagName()
		tag := string(name)
		if tt == html.EndTagToken && tag == "head" || tt == html.StartTagToken && tag == "body" {
			break
		}
		if tag == "base" && hasAttr && (tt == html.StartTagToken || tt == html.SelfClosingTagToken) {
			for {
				k, v, more := z.TagAttr()
				if string(k) == "href" {
					if b, err := base.Parse(strings.TrimSpace(string(v))); err == nil && (b.Scheme == "http" || b.Scheme == "https") {
						base = b
					}
				}
				if !more {
					break
				}
			}
			continue
		}
		if tag != "link" || !hasAttr || (tt != html.StartTagToken && tt != html.SelfClosingTagToken) {
			continue
		}
		var rel, href, sizes, typ string
		for {
			k, v, more := z.TagAttr()
			switch string(k) {
			case "rel":
				rel = strings.ToLower(string(v))
			case "href":
				href = strings.TrimSpace(string(v))
			case "sizes":
				sizes = strings.ToLower(string(v))
			case "type":
				typ = strings.ToLower(string(v))
			}
			if !more {
				break
			}
		}
		score, ok := relScore(rel)
		if !ok || href == "" || strings.Contains(typ, "svg") || strings.HasSuffix(strings.ToLower(href), ".svg") {
			continue
		}
		u, err := base.Parse(href)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		u.Fragment, u.User = "", nil
		out = append(out, cand{u: u, score: score + sizeScore(sizes), order: len(out)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].order < out[j].order
	})
	var urls []*url.URL
	for _, c := range out {
		if len(urls) == maxCandidates {
			break
		}
		urls = append(urls, c.u)
	}
	return urls
}

func relScore(rel string) (int, bool) {
	fields := strings.Fields(rel)
	has := func(s string) bool {
		for _, f := range fields {
			if f == s {
				return true
			}
		}
		return false
	}
	switch {
	case has("icon"):
		return 100, true
	case has("apple-touch-icon") || has("apple-touch-icon-precomposed"):
		return 50, true
	}
	return 0, false
}

// sizeScore prefers icons close to the 32-64 px we display; "any" usually means SVG.
func sizeScore(sizes string) int {
	best := 0
	for _, s := range strings.Fields(sizes) {
		w, _, ok := strings.Cut(s, "x")
		n, err := strconv.Atoi(w)
		if !ok || err != nil || n <= 0 {
			continue
		}
		var sc int
		switch {
		case n >= 32 && n <= 64:
			sc = 30
		case n > 64 && n <= 192:
			sc = 20
		case n >= 16 && n < 32:
			sc = 10
		default:
			sc = 1
		}
		best = max(best, sc)
	}
	return best
}
