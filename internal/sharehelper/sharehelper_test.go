package sharehelper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
)

type fakeHost struct {
	mu      sync.Mutex
	mounted map[string]bool
	calls   [][]string
	fail    string
}

func (h *fakeHost) run(_ context.Context, program string, args ...string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, append([]string{program}, args...))
	if h.fail != "" {
		return h.fail, errors.New("exit status 32")
	}
	switch program {
	case "mount":
		h.mounted[args[len(args)-1]] = true
	case "umount":
		delete(h.mounted, args[0])
	}
	return "", nil
}

func (h *fakeHost) isMounted(path string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mounted[path]
}

func setup(t *testing.T) (*Worker, *Client, *fakeHost) {
	t.Helper()
	root := t.TempDir()
	queue, mounts := filepath.Join(root, "queue"), filepath.Join(root, "mounts")
	for _, d := range []string{queue, filepath.Join(queue, "inbox"), filepath.Join(queue, "state"), mounts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(queue, "OWNER"), []byte(OwnerText+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := &fakeHost{mounted: map[string]bool{}}
	w := &Worker{QueueDir: queue, MountRoot: mounts, Run: host.run, Mounted: host.isMounted}
	c := &Client{QueueDir: queue, MountRoot: mounts, Mounted: host.isMounted, Wait: 5 * time.Second, Poll: 5 * time.Millisecond}
	return w, c, host
}

// serve runs the worker in the background like the systemd path unit would.
func serve(t *testing.T, w *Worker) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if err := w.Process(ctx); err != nil {
				t.Error(err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	return func() { cancel(); <-done }
}

const shareID = "0123456789abcdef0123456789abcdef"

func TestMountUnmountRoundTrip(t *testing.T) {
	w, c, host := setup(t)
	if !c.Available() {
		t.Fatal("client should see the helper queue")
	}
	stop := serve(t, w)
	defer stop()
	share := backup.ShareSettings{Host: "nas.lan", Export: "/volume1/backups", NFSVersion: "4.1", Options: []string{"hard", "noatime"}}
	st, err := c.Mount(context.Background(), shareID, share)
	if err != nil || st.State != backup.ShareMounted {
		t.Fatalf("Mount = %+v, %v", st, err)
	}
	host.mu.Lock()
	call := strings.Join(host.calls[0], " ")
	host.mu.Unlock()
	want := "mount -t nfs -o nosuid,nodev,noexec,timeo=150,retrans=3,vers=4.1,hard,noatime nas.lan:/volume1/backups " + filepath.Join(c.MountRoot, shareID)
	if call != want {
		t.Fatalf("mount call\n got %s\nwant %s", call, want)
	}
	if _, err := os.Stat(filepath.Join(w.QueueDir, "desired", shareID+".json")); err != nil {
		t.Fatal("mounted share should be remembered for boot restore")
	}
	st, err = c.Unmount(context.Background(), shareID)
	if err != nil || st.State != backup.ShareUnmounted {
		t.Fatalf("Unmount = %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(w.QueueDir, "desired", shareID+".json")); !os.IsNotExist(err) {
		t.Fatal("unmounted share must not be restored at boot")
	}
}

func TestMountFailureIsClassifiedWithoutOutput(t *testing.T) {
	w, c, host := setup(t)
	host.fail = "mount.nfs: access denied by server while mounting nas.lan:/secret-export"
	stop := serve(t, w)
	defer stop()
	st, err := c.Mount(context.Background(), shareID, backup.ShareSettings{Host: "nas.lan", Export: "/secret-export"})
	if err != nil || st.State != backup.ShareFailed || st.Error != "access_denied" {
		t.Fatalf("Mount = %+v, %v", st, err)
	}
	raw, _ := os.ReadFile(filepath.Join(w.QueueDir, "state", shareID+".json"))
	if strings.Contains(string(raw), "secret-export") || strings.Contains(string(raw), "denied by") {
		t.Fatalf("status leaked command output: %s", raw)
	}
}

func TestRestoreRemountsWantedShares(t *testing.T) {
	w, c, host := setup(t)
	stop := serve(t, w)
	if st, err := c.Mount(context.Background(), shareID, backup.ShareSettings{Host: "10.0.0.5", Export: "/exports/bms"}); err != nil || st.State != backup.ShareMounted {
		t.Fatalf("Mount = %+v, %v", st, err)
	}
	stop()
	host.mu.Lock()
	host.mounted = map[string]bool{} // reboot
	host.mu.Unlock()
	if err := w.Process(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !host.isMounted(filepath.Join(w.MountRoot, shareID)) {
		t.Fatal("boot run should remount the wanted share")
	}
}

func TestWorkerRejectsUnsafeRequests(t *testing.T) {
	w, _, host := setup(t)
	bad := []string{
		`{"version":1,"requestId":"` + strings.Repeat("a", 32) + `","op":"mount","id":"` + shareID + `","share":{"host":"nas","export":"/x","options":["exec"]}}`,
		`{"version":1,"requestId":"` + strings.Repeat("b", 32) + `","op":"mount","id":"../../etc","share":{"host":"nas","export":"/x"}}`,
		`{"version":1,"requestId":"` + strings.Repeat("c", 32) + `","op":"mount","id":"` + shareID + `","share":{"host":"-o evil","export":"/x"}}`,
		`{"version":1,"requestId":"` + strings.Repeat("d", 32) + `","op":"mount","id":"` + shareID + `","share":{"host":"nas","export":"/x/../../etc"}}`,
		`{"version":1,"requestId":"` + strings.Repeat("e", 32) + `","op":"mount","id":"` + shareID + `","extra":1,"share":{"host":"nas","export":"/x"}}`,
	}
	for i, body := range bad {
		name := strings.Repeat(string(rune('a'+i)), 32) + ".json"
		if err := os.WriteFile(filepath.Join(w.QueueDir, "inbox", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(w.QueueDir, "inbox", strings.Repeat("f", 32)+".json")); err != nil {
		t.Fatal(err)
	}
	if err := w.Process(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(host.calls) != 0 {
		t.Fatalf("unsafe requests reached mount: %v", host.calls)
	}
	entries, _ := os.ReadDir(filepath.Join(w.QueueDir, "inbox"))
	if len(entries) != 0 {
		t.Fatalf("inbox not drained: %d entries", len(entries))
	}
}

func TestStatusReportsMountHiddenFromService(t *testing.T) {
	w, c, host := setup(t)
	stop := serve(t, w)
	defer stop()
	if _, err := c.Mount(context.Background(), shareID, backup.ShareSettings{Host: "nas", Export: "/x"}); err != nil {
		t.Fatal(err)
	}
	// The host sees the mount, but the service (in a container) does not.
	c.Mounted = func(string) bool { return false }
	if st := c.Status(context.Background(), shareID); st.State != backup.ShareNotVisible {
		t.Fatalf("Status = %+v", st)
	}
	_ = host
}

func TestUnavailableWithoutSetup(t *testing.T) {
	c := NewClient(filepath.Join(t.TempDir(), "missing"), t.TempDir())
	if c.Available() {
		t.Fatal("missing queue must be unavailable")
	}
	if _, err := c.Mount(context.Background(), shareID, backup.ShareSettings{Host: "nas", Export: "/x"}); !errors.Is(err, backup.ErrShareHelperUnavailable) {
		t.Fatalf("Mount err = %v", err)
	}
}

func TestClassifyMountError(t *testing.T) {
	cases := map[string]string{
		"mount.nfs: No such device for 127.0.0.1:/x on /srv/m":                                    "nfs_client_missing",
		"mount.nfs: access denied by server while mounting nas:/x":                                "access_denied",
		"mount.nfs: mounting nas:/nope failed, reason given by server: No such file or directory": "export_not_found",
		"mount.nfs: Failed to resolve server nas.example.lan: Name or service not known":          "server_unreachable",
		"mount: /srv/m: must be superuser to use mount.":                                          "mount_not_permitted",
		"mount.nfs: Protocol not supported":                                                       "version_unsupported",
		"something else":                                                                          "mount_failed",
	}
	for out, want := range cases {
		if got := classifyMountError(out); got != want {
			t.Errorf("classifyMountError(%q) = %s, want %s", out, got, want)
		}
	}
}
