// Package help loads the bundled Help & Guides articles and answers role-filtered
// index, article, image and search requests. User articles are for every signed-in
// account; administrator articles, their images and their search hits are only ever
// returned when the caller says the reader is an administrator, so a regular user's
// search can never reveal protected text through a snippet.
package help

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Audiences, in display order.
const (
	User  = "user"
	Admin = "admin"
)

// Article is one guide.
type Article struct {
	Audience string   `json:"audience"`
	Slug     string   `json:"slug"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Icon     string   `json:"icon"`
	Order    int      `json:"order"`
	Keywords []string `json:"keywords,omitempty"`
	Screen   string   `json:"screen,omitempty"`
	Tour     string   `json:"tour,omitempty"`
	Related  []string `json:"-"`
	Body     string   `json:"-"`
	text     string   // lower-case plain text of the body, for search
	plain    string   // plain text of the body, for snippets
}

// ID is "audience/slug".
func (a Article) ID() string { return a.Audience + "/" + a.Slug }

// Library is the loaded set of guides.
type Library struct {
	articles map[string]Article // by ID
	ordered  []Article
	images   map[string][]byte // "audience/name"
}

var (
	slugPattern  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	imagePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*\.png$`)
	linkPattern  = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)\)`)
)

// Load reads <audience>/*.md and <audience>/images/*.png from fsys.
func Load(fsys fs.FS) (*Library, error) {
	lib := &Library{articles: map[string]Article{}, images: map[string][]byte{}}
	for _, aud := range []string{User, Admin} {
		entries, err := fs.ReadDir(fsys, aud)
		if err != nil {
			return nil, fmt.Errorf("help: %s: %w", aud, err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".md") {
				continue
			}
			data, err := fs.ReadFile(fsys, aud+"/"+name)
			if err != nil {
				return nil, err
			}
			a, err := parse(aud, strings.TrimSuffix(name, ".md"), string(data))
			if err != nil {
				return nil, fmt.Errorf("help: %s/%s: %w", aud, name, err)
			}
			lib.articles[a.ID()] = a
		}
		imgs, err := fs.ReadDir(fsys, aud+"/images")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, e := range imgs {
			if e.IsDir() || !imagePattern.MatchString(e.Name()) {
				continue
			}
			data, err := fs.ReadFile(fsys, aud+"/images/"+e.Name())
			if err != nil {
				return nil, err
			}
			lib.images[aud+"/"+e.Name()] = data
		}
	}
	for _, a := range lib.articles {
		lib.ordered = append(lib.ordered, a)
	}
	sort.Slice(lib.ordered, func(i, j int) bool {
		x, y := lib.ordered[i], lib.ordered[j]
		if x.Audience != y.Audience {
			return x.Audience == User
		}
		if x.Order != y.Order {
			return x.Order < y.Order
		}
		return x.Slug < y.Slug
	})
	return lib, nil
}

func parse(aud, slug, src string) (Article, error) {
	if !slugPattern.MatchString(slug) {
		return Article{}, errors.New("file name must be lower-case words joined by hyphens")
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	rest, ok := strings.CutPrefix(src, "---\n")
	if !ok {
		return Article{}, errors.New("missing front matter")
	}
	head, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return Article{}, errors.New("unterminated front matter")
	}
	a := Article{Audience: aud, Slug: slug, Body: strings.TrimLeft(body, "\n")}
	sc := bufio.NewScanner(strings.NewReader(head))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return Article{}, fmt.Errorf("bad front matter line %q", line)
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "title":
			a.Title = v
		case "summary":
			a.Summary = v
		case "icon":
			a.Icon = v
		case "order":
			n, err := strconv.Atoi(v)
			if err != nil {
				return Article{}, errors.New("order must be a number")
			}
			a.Order = n
		case "keywords":
			a.Keywords = splitList(v)
		case "screen":
			a.Screen = v
		case "tour":
			a.Tour = v
		case "related":
			a.Related = splitList(v)
		default:
			return Article{}, fmt.Errorf("unknown front matter key %q", k)
		}
	}
	if a.Title == "" || a.Summary == "" || a.Icon == "" {
		return Article{}, errors.New("title, summary and icon are required")
	}
	a.plain = plainText(a.Body)
	a.text = strings.ToLower(a.plain)
	return a, nil
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// plainText strips the Markdown subset to readable text (one line per block).
func plainText(md string) string {
	var b strings.Builder
	fence := false
	for _, line := range strings.Split(md, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		t = strings.TrimLeft(t, "#>-* ")
		if i := strings.Index(t, ". "); i > 0 && i <= 3 {
			if _, err := strconv.Atoi(t[:i]); err == nil {
				t = t[i+2:]
			}
		}
		t = linkPattern.ReplaceAllStringFunc(t, func(m string) string {
			if strings.HasPrefix(m, "!") {
				return ""
			}
			return linkPattern.FindStringSubmatch(m)[1]
		})
		t = strings.NewReplacer("**", "", "`", "").Replace(t)
		if t != "" {
			b.WriteString(t)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Index lists the articles the reader may see.
func (l *Library) Index(admin bool) []Article {
	var out []Article
	for _, a := range l.ordered {
		if a.Audience == User || admin {
			out = append(out, a)
		}
	}
	return out
}

// Article returns one article. Callers authorize administrator articles first.
func (l *Library) Article(aud, slug string) (Article, bool) {
	a, ok := l.articles[aud+"/"+slug]
	return a, ok
}

// All returns every article (for tests and tooling).
func (l *Library) All() []Article { return append([]Article(nil), l.ordered...) }

// Image returns one screenshot. Callers authorize administrator images first.
func (l *Library) Image(aud, name string) ([]byte, bool) {
	if !imagePattern.MatchString(name) {
		return nil, false
	}
	data, ok := l.images[aud+"/"+name]
	return data, ok
}

// HasImage reports whether audience/name exists.
func (l *Library) HasImage(aud, name string) bool { _, ok := l.images[aud+"/"+name]; return ok }

// Result is one search hit.
type Result struct {
	Audience string `json:"audience"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Icon     string `json:"icon"`
	Snippet  string `json:"snippet"`
	score    int
}

// MaxQuery bounds the search text.
const MaxQuery = 200

// Search finds articles containing every word of q, best first. Administrator
// articles are searched only when admin is true.
func (l *Library) Search(q string, admin bool) []Result {
	terms := strings.Fields(strings.ToLower(q))
	if len(terms) == 0 {
		return nil
	}
	if len(terms) > 8 {
		terms = terms[:8]
	}
	var out []Result
	for _, a := range l.Index(admin) {
		title := strings.ToLower(a.Title)
		summary := strings.ToLower(a.Summary)
		keys := strings.ToLower(strings.Join(a.Keywords, " "))
		score := 0
		matched := true
		for _, t := range terms {
			s := 0
			if strings.Contains(title, t) {
				s += 8
			}
			if strings.Contains(keys, t) {
				s += 5
			}
			if strings.Contains(summary, t) {
				s += 3
			}
			if n := strings.Count(a.text, t); n > 0 {
				s += 1 + min(n, 4)
			}
			if s == 0 {
				matched = false
				break
			}
			score += s
		}
		if !matched {
			continue
		}
		out = append(out, Result{Audience: a.Audience, Slug: a.Slug, Title: a.Title, Summary: a.Summary, Icon: a.Icon, Snippet: snippet(a.plain, terms), score: score})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// snippet returns the first body line mentioning a term, trimmed to about 160 runes.
func snippet(plain string, terms []string) string {
	lines := strings.Split(plain, "\n")
	for _, line := range lines[1:] { // skip the H1 title
		low := strings.ToLower(line)
		for _, t := range terms {
			if i := strings.Index(low, t); i >= 0 {
				return trimAround(line, i)
			}
		}
	}
	if len(lines) > 1 {
		return trimAround(lines[1], 0)
	}
	return ""
}

func trimAround(line string, at int) string {
	r := []rune(line)
	pos := len([]rune(line[:at]))
	start := max(0, pos-60)
	end := min(len(r), start+160)
	s := string(r[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(r) {
		s += "…"
	}
	return s
}

// Links returns the guide links ("audience/slug") and image paths used in a body.
func Links(body string) (guides, images, other []string) {
	for _, m := range linkPattern.FindAllStringSubmatch(body, -1) {
		target := m[2]
		switch {
		case strings.HasPrefix(m[0], "!"):
			images = append(images, target)
		case strings.HasPrefix(target, User+"/") || strings.HasPrefix(target, Admin+"/"):
			guides = append(guides, target)
		default:
			other = append(other, target)
		}
	}
	return
}

// ImageName returns the file name of an "images/x.png" reference, or "".
func ImageName(ref string) string {
	if dir, name := path.Split(ref); dir == "images/" && imagePattern.MatchString(name) {
		return name
	}
	return ""
}
