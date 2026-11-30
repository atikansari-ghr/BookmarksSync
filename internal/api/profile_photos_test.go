package api_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func photoBody(t *testing.T, filename string, content []byte) (string, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("photo", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return body.String(), w.FormDataContentType()
}

func photoPNG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (e *tenv) uploadPhoto(s sess, userID int64, filename string, content []byte) map[string]any {
	e.t.Helper()
	body, ct := photoBody(e.t, filename, content)
	rec := e.do("PUT", "/api/v1/admin/users/"+strconv.FormatInt(userID, 10)+"/photo", body, append(s.mods(), withContentType(ct))...)
	if rec.Code != 200 {
		e.t.Fatalf("upload photo: %d %s", rec.Code, rec.Body.String())
	}
	return decode(e.t, rec)
}

func TestProfilePhotoUploadServeReplaceRemove(t *testing.T) {
	e := newTEnv(t)
	root, alice, bob := e.login(e.root), e.login(e.alice), e.login(e.bob)
	aliceID := strconv.FormatInt(e.alice.ID, 10)

	out := e.uploadPhoto(root, e.alice.ID, "../../me.png", photoPNG(t, 900, 600, color.NRGBA{10, 120, 200, 255}))
	url, _ := out["photoUrl"].(string)
	if !strings.HasPrefix(url, "/api/v1/profile-photos/") || strings.Contains(url, "..") || out["username"] != "alice" {
		t.Fatalf("upload response = %v", out)
	}
	id := strings.TrimPrefix(url, "/api/v1/profile-photos/")
	entries, err := os.ReadDir(e.photoDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != id+".jpg" {
		t.Fatalf("photo directory = %v %v, want one re-encoded %s.jpg", entries, err, id)
	}
	if info, _ := entries[0].Info(); info.Mode().Perm() != 0600 {
		t.Fatalf("photo mode = %v", info.Mode().Perm())
	}
	if info, _ := os.Stat(e.photoDir); info.Mode().Perm() != 0700 {
		t.Fatalf("photo directory mode = %v", info.Mode().Perm())
	}

	// The account itself and administrators can fetch it; nobody else learns it exists.
	for name, s := range map[string]sess{"owner": alice, "admin": root} {
		rec := e.do("GET", url, nil, s.mods()...)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasPrefix(rec.Header().Get("Cache-Control"), "private") {
			t.Fatalf("%s fetch: %d %v", name, rec.Code, rec.Header())
		}
		img, _, err := image.Decode(rec.Body)
		if err != nil || img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
			t.Fatalf("%s fetch: served image %v %v", name, img.Bounds(), err)
		}
	}
	if rec := e.do("GET", url, nil, bob.mods()...); rec.Code != 404 {
		t.Fatalf("other user fetch: %d", rec.Code)
	}
	if rec := e.do("GET", url, nil); rec.Code != 401 {
		t.Fatalf("anonymous fetch: %d", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/me", nil, alice.mods()...); decode(t, rec)["photoUrl"] != url {
		t.Fatalf("me photoUrl: %s", rec.Body.String())
	}
	rec := e.do("GET", "/api/v1/admin/users", nil, root.mods()...)
	if !strings.Contains(rec.Body.String(), url) {
		t.Fatalf("admin user list lacks photoUrl: %s", rec.Body.String())
	}

	// Replacing removes the old file and the old URL stops working.
	out = e.uploadPhoto(root, e.alice.ID, "new.png", photoPNG(t, 200, 200, color.NRGBA{0, 0, 0, 0}))
	next, _ := out["photoUrl"].(string)
	if next == url || next == "" {
		t.Fatalf("replacement url = %q", next)
	}
	if rec := e.do("GET", url, nil, root.mods()...); rec.Code != 404 {
		t.Fatalf("replaced photo still served: %d", rec.Code)
	}
	nextID := strings.TrimPrefix(next, "/api/v1/profile-photos/")
	entries, _ = os.ReadDir(e.photoDir)
	if len(entries) != 1 || entries[0].Name() != nextID+".png" {
		t.Fatalf("after replace = %v, want only %s.png (transparency keeps PNG)", entries, nextID)
	}

	rec = e.do("DELETE", "/api/v1/admin/users/"+aliceID+"/photo", nil, root.mods()...)
	if rec.Code != 200 || decode(t, rec)["photoUrl"] != nil {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	if entries, _ := os.ReadDir(e.photoDir); len(entries) != 0 {
		t.Fatalf("removed photo left files: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(e.photoDir, nextID+".png")); !os.IsNotExist(err) {
		t.Fatalf("removed photo file: %v", err)
	}
}

func TestProfilePhotoOnlyAdministratorsChangePhotos(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	body, ct := photoBody(t, "me.png", photoPNG(t, 64, 64, color.White))
	if rec := e.do("PUT", "/api/v1/admin/users/"+strconv.FormatInt(e.alice.ID, 10)+"/photo", body, append(alice.mods(), withContentType(ct))...); rec.Code != http.StatusForbidden {
		t.Fatalf("user sets own photo: %d", rec.Code)
	}
	if rec := e.do("DELETE", "/api/v1/admin/users/"+strconv.FormatInt(e.alice.ID, 10)+"/photo", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("user removes own photo: %d", rec.Code)
	}
	tok := e.token(e.root, identity.ScopeBookmarksWrite)
	if rec := e.do("PUT", "/api/v1/admin/users/"+strconv.FormatInt(e.alice.ID, 10)+"/photo", body, withBearer(tok), withContentType(ct)); rec.Code != http.StatusForbidden {
		t.Fatalf("API token sets photo: %d", rec.Code)
	}
}

func TestProfilePhotoRejectsUnsafeAndInvalidUploads(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	path := "/api/v1/admin/users/" + strconv.FormatInt(e.alice.ID, 10) + "/photo"
	cases := []struct {
		name, file string
		data       []byte
		status     int
		code       string
	}{
		{"svg", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), 400, "unsupported_image"},
		{"html renamed png", "x.png", []byte(`<!doctype html><script>alert(1)</script>`), 400, "unsupported_image"},
		{"tiny", "x.png", photoPNG(t, 8, 8, color.White), 400, "image_dimensions"},
		{"truncated", "x.png", photoPNG(t, 64, 64, color.White)[:60], 400, "invalid_image"},
		{"oversize", "x.png", append(photoPNG(t, 64, 64, color.White), make([]byte, 2<<20)...), http.StatusRequestEntityTooLarge, "file_too_large"},
	}
	for _, tc := range cases {
		body, ct := photoBody(t, tc.file, tc.data)
		rec := e.do("PUT", path, body, append(root.mods(), withContentType(ct))...)
		if rec.Code != tc.status || errCode(t, rec) != tc.code {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do("PUT", "/api/v1/admin/users/999999/photo", "", root.mods()...); rec.Code != 404 {
		t.Fatalf("unknown account: %d", rec.Code)
	}
	if entries, _ := os.ReadDir(e.photoDir); len(entries) != 0 {
		t.Fatalf("rejected uploads left files: %v", entries)
	}
	if rec := e.do("GET", "/api/v1/profile-photos/not-an-id", nil, root.mods()...); rec.Code != 404 {
		t.Fatalf("bad id: %d", rec.Code)
	}
}
