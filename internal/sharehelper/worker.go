package sharehelper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
)

// Runner runs mount(8) or umount(8) and returns their combined output.
type Runner func(ctx context.Context, program string, args ...string) (string, error)

// Worker is the root-run side. It is started by systemd whenever the inbox
// changes and at boot (to remount shares that were mounted before).
type Worker struct {
	QueueDir  string
	MountRoot string
	Run       Runner
	Mounted   func(path string) bool
	Now       func() time.Time
}

func (w *Worker) inbox() string   { return filepath.Join(w.QueueDir, "inbox") }
func (w *Worker) state() string   { return filepath.Join(w.QueueDir, "state") }
func (w *Worker) desired() string { return filepath.Join(w.QueueDir, "desired") }

func (w *Worker) defaults() {
	if w.Run == nil {
		w.Run = execRunner
	}
	if w.Mounted == nil {
		w.Mounted = backup.NFSMountedAt
	}
	if w.Now == nil {
		w.Now = time.Now
	}
}

// CheckLayout verifies the queue and mount root were created by setup.
func CheckLayout(queueDir, mountRoot string) error {
	for _, dir := range []string{queueDir, mountRoot} {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
			return errors.New("share helper paths must be clean absolute directories")
		}
	}
	owner, err := os.ReadFile(filepath.Join(queueDir, "OWNER"))
	if err != nil || strings.TrimSpace(string(owner)) != OwnerText {
		return errors.New("share helper queue is missing or unmanaged")
	}
	for _, dir := range []string{queueDir, filepath.Join(queueDir, "inbox"), filepath.Join(queueDir, "state"), mountRoot} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("share helper directory %s is missing or unsafe", filepath.Base(dir))
		}
	}
	return nil
}

// Process restores wanted mounts and then handles every queued request.
func (w *Worker) Process(ctx context.Context) error {
	w.defaults()
	if err := CheckLayout(w.QueueDir, w.MountRoot); err != nil {
		return err
	}
	if err := os.MkdirAll(w.desired(), 0o700); err != nil {
		return errors.New("share helper desired-state directory cannot be created")
	}
	lock, err := os.OpenFile(filepath.Join(w.QueueDir, "lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return errors.New("share helper lock cannot be opened")
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return errors.New("share helper lock cannot be taken")
	}
	w.restore(ctx)
	for i := 0; i < 100; i++ { // requests that arrive while working are picked up too
		names, err := w.pending()
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return nil
		}
		for _, name := range names {
			raw, ok := w.claim(name)
			if !ok {
				continue
			}
			req, err := parseRequest(raw)
			if err != nil {
				continue
			}
			w.handle(ctx, req)
		}
	}
	return nil
}

type pendingFile struct {
	name string
	mod  time.Time
}

func (w *Worker) pending() ([]string, error) {
	entries, err := os.ReadDir(w.inbox())
	if err != nil {
		return nil, errors.New("share helper inbox cannot be read")
	}
	var files []pendingFile
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(name, ".") {
			// Still being written; leftovers from a crashed writer would keep
			// the path unit firing, so they are removed after a minute.
			if info.Mode().IsRegular() && w.Now().Sub(info.ModTime()) > time.Minute {
				_ = os.Remove(filepath.Join(w.inbox(), name))
			}
			continue
		}
		if !requestNamePattern.MatchString(name) || !info.Mode().IsRegular() {
			if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				_ = os.Remove(filepath.Join(w.inbox(), name))
			}
			continue
		}
		files = append(files, pendingFile{name: name, mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].name < files[j].name
		}
		return files[i].mod.Before(files[j].mod)
	})
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.name
	}
	return out, nil
}

func (w *Worker) claim(name string) ([]byte, bool) {
	path := filepath.Join(w.inbox(), name)
	defer os.Remove(path)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRequestBytes {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRequestBytes+1))
	if err != nil || len(raw) > maxRequestBytes {
		return nil, false
	}
	return raw, true
}

func (w *Worker) target(id string) string { return filepath.Join(w.MountRoot, id) }

func (w *Worker) handle(ctx context.Context, req Request) {
	switch req.Op {
	case OpMount:
		state, code := w.mount(ctx, req.ID, *req.Share)
		w.writeStatus(req, state, code)
	case OpUnmount:
		state, code := w.unmount(ctx, req.ID)
		w.writeStatus(req, state, code)
	case OpForget:
		state, code := w.unmount(ctx, req.ID)
		if state == backup.ShareUnmounted {
			_ = os.Remove(filepath.Join(w.state(), req.ID+".json"))
		} else {
			w.writeStatus(req, state, code)
		}
	}
}

func (w *Worker) readDesired(id string) (backup.ShareSettings, bool) {
	raw, err := os.ReadFile(filepath.Join(w.desired(), id+".json"))
	if err != nil {
		return backup.ShareSettings{}, false
	}
	var s backup.ShareSettings
	if json.Unmarshal(raw, &s) != nil {
		return backup.ShareSettings{}, false
	}
	return s, true
}

func (w *Worker) mount(ctx context.Context, id string, share backup.ShareSettings) (backup.ShareState, string) {
	target := w.target(id)
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return backup.ShareFailed, "mount_point_unsafe"
		}
	} else if err := os.Mkdir(target, 0o755); err != nil {
		return backup.ShareFailed, "mount_point_unavailable"
	}
	if w.Mounted(target) {
		if current, ok := w.readDesired(id); ok && reflect.DeepEqual(current, share) {
			return backup.ShareMounted, ""
		}
		if state, code := w.unmount(ctx, id); state != backup.ShareUnmounted {
			return state, code
		}
		if err := os.Mkdir(target, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return backup.ShareFailed, "mount_point_unavailable"
		}
	}
	out, err := w.Run(ctx, "mount", "-t", "nfs", "-o", mountOptions(share), mountSource(share), target)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return backup.ShareFailed, "mount_timeout"
		}
		_ = os.Remove(filepath.Join(w.desired(), id+".json"))
		return backup.ShareFailed, classifyMountError(out)
	}
	if !w.Mounted(target) {
		return backup.ShareFailed, "mount_failed"
	}
	raw, _ := json.Marshal(share)
	_ = writeFileAtomic(w.desired(), id+".json", raw, 0o600)
	return backup.ShareMounted, ""
}

func (w *Worker) unmount(ctx context.Context, id string) (backup.ShareState, string) {
	target := w.target(id)
	_ = os.Remove(filepath.Join(w.desired(), id+".json"))
	if w.Mounted(target) {
		out, err := w.Run(ctx, "umount", target)
		if err != nil {
			if strings.Contains(strings.ToLower(out), "busy") {
				return backup.ShareMounted, "share_busy"
			}
			return backup.ShareMounted, "unmount_failed"
		}
		if w.Mounted(target) {
			return backup.ShareMounted, "unmount_failed"
		}
	}
	if info, err := os.Lstat(target); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		_ = os.Remove(target) // only removes the empty mount point
	}
	return backup.ShareUnmounted, ""
}

// restore remounts shares that were mounted before a reboot or helper restart.
func (w *Worker) restore(ctx context.Context) {
	entries, err := os.ReadDir(w.desired())
	if err != nil {
		return
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validID(id) || !e.Type().IsRegular() {
			continue
		}
		share, ok := w.readDesired(id)
		if !ok {
			continue
		}
		normalized, err := backup.NormalizeNFSShare(share)
		if err != nil || w.Mounted(w.target(id)) {
			continue
		}
		state, code := w.mount(ctx, id, normalized)
		if state == backup.ShareFailed {
			// Keep wanting it: a NAS that boots slower than this host should
			// still be mounted by the next run.
			raw, _ := json.Marshal(normalized)
			_ = writeFileAtomic(w.desired(), id+".json", raw, 0o600)
		}
		w.writeStatus(Request{ID: id}, state, code)
	}
}

func (w *Worker) writeStatus(req Request, state backup.ShareState, code string) {
	raw, err := json.Marshal(Status{ID: req.ID, RequestID: req.RequestID, State: state, Error: code, UpdatedAt: w.Now().UTC()})
	if err != nil {
		return
	}
	_ = writeFileAtomic(w.state(), req.ID+".json", raw, 0o644)
}

func writeFileAtomic(dir, name string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// execRunner runs a fixed system program with a minimal environment.
func execRunner(ctx context.Context, program string, args ...string) (string, error) {
	var path string
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			path = candidate
			break
		}
	}
	if path == "" {
		return program + ": not found", errors.New("program not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	var out limited
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.String(), context.DeadlineExceeded
	}
	return out.String(), err
}

type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if remaining := 4096 - l.Len(); remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		l.Buffer.Write(p[:remaining])
	}
	return len(p), nil
}
