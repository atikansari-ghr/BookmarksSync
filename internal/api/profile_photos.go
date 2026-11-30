package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/profilephoto"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// Profile photos (spec section 5). Only administrators set or remove a photo, for
// any account including their own. Photos are decoded, cropped square, scaled and
// re-encoded (profilephoto.Normalize), stored under a random id in the private
// profile-photos directory, and served only to the account itself and to
// administrators. Nothing lists photos or maps names to photos without signing in.

// ProfilePhotos is the identity surface for photo references. *identity.Service
// implements it.
type ProfilePhotos interface {
	SetProfilePhoto(ctx context.Context, userID int64, photoID string) (string, error)
	ProfilePhotoOwner(ctx context.Context, photoID string) (int64, error)
}

var profilePhotoExts = map[string]string{".jpg": "image/jpeg", ".png": "image/png"}

func profilePhotoURL(id string) any {
	if id == "" {
		return nil
	}
	return "/api/v1/profile-photos/" + id
}

func (a *API) profilePhotos() (ProfilePhotos, bool) {
	p, ok := a.ids.(ProfilePhotos)
	return p, ok && a.photoDir != ""
}

func (a *API) serveProfilePhotos(w http.ResponseWriter, r *http.Request) bool {
	if id, ok := strings.CutPrefix(r.URL.Path, "/api/v1/profile-photos/"); ok {
		if r.Method != http.MethodGet {
			return false
		}
		a.serveProfilePhoto(w, r, id)
		return true
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/admin/users/")
	if !ok {
		return false
	}
	idPart, ok := strings.CutSuffix(rest, "/photo")
	if !ok || strings.Contains(idPart, "/") {
		return false
	}
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		return false
	}
	userID, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil || userID <= 0 {
		writeDomainError(w, identity.ErrNotFound)
		return true
	}
	photos, ok := a.profilePhotos()
	if !ok {
		server.WriteError(w, http.StatusServiceUnavailable, "photo_storage_unavailable", "profile photo storage is unavailable")
		return true
	}
	if r.Method == http.MethodDelete {
		a.replaceProfilePhoto(w, r, photos, userID, "", "")
		return true
	}
	a.uploadProfilePhoto(w, r, photos, userID)
	return true
}

func (a *API) serveProfilePhoto(w http.ResponseWriter, r *http.Request, id string) {
	photos, ok := a.profilePhotos()
	if !ok || !assetID(id) {
		http.NotFound(w, r)
		return
	}
	owner, err := photos.ProfilePhotoOwner(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	viewer := principalFrom(r).user.ID
	if owner != viewer {
		fresh, err := a.ids.GetUserByID(r.Context(), viewer)
		if err != nil || !fresh.Active || !fresh.IsAdmin {
			// Not found rather than forbidden: do not confirm that the id exists.
			http.NotFound(w, r)
			return
		}
	}
	for ext, contentType := range profilePhotoExts {
		path := filepath.Join(a.photoDir, id+ext)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		defer f.Close()
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		// The id changes whenever the photo does, so the response never goes stale;
		// "private" keeps shared caches from storing an authorized response.
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		_, _ = io.Copy(w, f)
		return
	}
	http.NotFound(w, r)
}

func (a *API) uploadProfilePhoto(w http.ResponseWriter, r *http.Request, photos ProfilePhotos, userID int64) {
	if _, err := a.ids.GetUserByID(r.Context(), userID); err != nil {
		writeDomainError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, profilephoto.MaxUploadBytes+(64<<10))
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "request body too large") {
			server.WriteError(w, http.StatusRequestEntityTooLarge, "file_too_large", "profile photo exceeds 2 MiB")
		} else {
			server.WriteError(w, http.StatusBadRequest, "invalid_upload", "a multipart image upload is required")
		}
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("photo")
	if err != nil {
		server.WriteError(w, http.StatusBadRequest, "invalid_upload", "an image file is required in the photo field")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, profilephoto.MaxUploadBytes+1))
	if err != nil {
		server.WriteError(w, http.StatusBadRequest, "invalid_upload", "image could not be read")
		return
	}
	photo, err := profilephoto.Normalize(data)
	switch {
	case errors.Is(err, profilephoto.ErrTooLarge):
		server.WriteError(w, http.StatusRequestEntityTooLarge, "file_too_large", "profile photo exceeds 2 MiB")
		return
	case errors.Is(err, profilephoto.ErrUnsupported):
		server.WriteError(w, http.StatusBadRequest, "unsupported_image", "only PNG, JPEG, and WebP images are supported")
		return
	case errors.Is(err, profilephoto.ErrDimensions):
		server.WriteError(w, http.StatusBadRequest, "image_dimensions", "images must be 32 to 8192 pixels per side and at most 16 megapixels")
		return
	case err != nil:
		server.WriteError(w, http.StatusBadRequest, "invalid_image", "the image could not be decoded")
		return
	}
	if err := a.ensurePhotoDir(); err != nil {
		server.WriteError(w, http.StatusInternalServerError, "photo_storage_error", "profile photo storage is not a private directory")
		return
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		server.WriteError(w, http.StatusInternalServerError, "photo_storage_error", "profile photo could not be stored")
		return
	}
	id := hex.EncodeToString(random)
	path := filepath.Join(a.photoDir, id+photo.Ext)
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		server.WriteError(w, http.StatusInternalServerError, "photo_storage_error", "profile photo could not be stored")
		return
	}
	_, writeErr := out.Write(photo.Data)
	syncErr := out.Sync()
	closeErr := out.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(path)
		server.WriteError(w, http.StatusInternalServerError, "photo_storage_error", "profile photo could not be stored")
		return
	}
	a.replaceProfilePhoto(w, r, photos, userID, id, path)
}

// replaceProfilePhoto switches the account to newID ("" removes the photo) and
// deletes the file it replaced. assetMu is the backup snapshot lock, so a backup
// never reads a photo reference whose file was just removed.
func (a *API) replaceProfilePhoto(w http.ResponseWriter, r *http.Request, photos ProfilePhotos, userID int64, newID, newPath string) {
	a.assetMu.Lock()
	old, err := photos.SetProfilePhoto(r.Context(), userID, newID)
	if err != nil {
		a.assetMu.Unlock()
		if newPath != "" {
			_ = os.Remove(newPath)
		}
		writeDomainError(w, err)
		return
	}
	if old != "" && old != newID {
		a.removeUnreferencedPhoto(r.Context(), photos, old)
	}
	a.assetMu.Unlock()
	a.recordAdminActivity(r, "profile_updated", "user", userID)
	info, err := a.ids.GetUserByID(r.Context(), userID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, userJSON(info))
}

// removeUnreferencedPhoto deletes a replaced photo's files unless an account still
// uses the id. Callers hold assetMu.
func (a *API) removeUnreferencedPhoto(ctx context.Context, photos ProfilePhotos, id string) {
	if !assetID(id) {
		return
	}
	if _, err := photos.ProfilePhotoOwner(ctx, id); !errors.Is(err, identity.ErrNotFound) {
		return
	}
	for ext := range profilePhotoExts {
		_ = os.Remove(filepath.Join(a.photoDir, id+ext))
	}
}

func (a *API) ensurePhotoDir() error {
	if err := os.MkdirAll(a.photoDir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(a.photoDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("profile photo directory is not a directory")
	}
	return os.Chmod(a.photoDir, 0700)
}
