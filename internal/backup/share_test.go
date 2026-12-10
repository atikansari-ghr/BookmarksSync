package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func rcloneReveal(t *testing.T, obscured string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(obscured)
	if err != nil || len(raw) < aes.BlockSize {
		t.Fatalf("obscured value is malformed: %v", err)
	}
	block, _ := aes.NewCipher(rcloneObscureKey[:])
	out := make([]byte, len(raw)-aes.BlockSize)
	cipher.NewCTR(block, raw[:aes.BlockSize]).XORKeyStream(out, raw[aes.BlockSize:])
	return string(out)
}

type envRunner struct {
	fakeRcloneRunner
	envs [][]string
}

func (r *envRunner) RunEnv(ctx context.Context, program string, args, env []string) ([]byte, error) {
	r.envs = append(r.envs, append([]string(nil), env...))
	return r.Run(ctx, program, args)
}

func testSealer(t *testing.T) Sealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	box, err := identity.NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v
		}
	}
	return ""
}

func TestNormalizeShareBuildsCanonicalReferences(t *testing.T) {
	smb, ref, err := normalizeShare(DestinationSMB, &ShareSettings{Host: "nas.lan", Port: 445, Share: "Backups", Folder: `\bookmarks\daily\`, Username: "backup", Password: "p@ss word"})
	if err != nil || ref != "//nas.lan/Backups/bookmarks/daily" || smb.Port != 0 || smb.Folder != "bookmarks/daily" {
		t.Fatalf("smb = %+v %q %v", smb, ref, err)
	}
	nfs, ref, err := normalizeShare(DestinationNFSShare, &ShareSettings{Host: "fd00::5", Export: "/volume1/bms/", NFSVersion: "4.2", Options: []string{"hard", "hard"}})
	if err != nil || ref != "[fd00::5]:/volume1/bms" || len(nfs.Options) != 1 {
		t.Fatalf("nfs = %+v %q %v", nfs, ref, err)
	}
	bad := []struct {
		kind DestinationKind
		s    ShareSettings
	}{
		{DestinationSMB, ShareSettings{Host: "-oProxyCommand", Share: "b", Username: "u"}},
		{DestinationSMB, ShareSettings{Host: "nas", Share: "b/c", Username: "u"}},
		{DestinationSMB, ShareSettings{Host: "nas", Share: "b", Username: ""}},
		{DestinationSMB, ShareSettings{Host: "nas", Share: "b", Username: "u", Folder: "../x"}},
		{DestinationSMB, ShareSettings{Host: "nas", Share: "b", Username: "u", Password: "a\nb"}},
		{DestinationNFSShare, ShareSettings{Host: "nas", Export: "relative"}},
		{DestinationNFSShare, ShareSettings{Host: "nas", Export: "/a/../etc"}},
		{DestinationNFSShare, ShareSettings{Host: "nas", Export: "/a", Options: []string{"exec"}}},
		{DestinationNFSShare, ShareSettings{Host: "nas", Export: "/a", Options: []string{"hard", "soft"}}},
		{DestinationNFSShare, ShareSettings{Host: "nas", Export: "/a", NFSVersion: "2"}},
	}
	for i, tc := range bad {
		s := tc.s
		if _, _, err := normalizeShare(tc.kind, &s); err == nil {
			t.Errorf("case %d accepted: %+v", i, tc.s)
		}
	}
}

func TestSMBPasswordIsSealedAndNeverReturned(t *testing.T) {
	db, dir, m := managerFixture(t)
	m.sealer = testSealer(t)
	runner := &envRunner{fakeRcloneRunner: fakeRcloneRunner{version: "rclone v1.76.0"}}
	smb := SMBDriver{Rclone: RcloneDriver{BinaryPath: "rclone", Runner: runner}, Sealer: m.sealer}
	m.drivers[DestinationSMB] = smb
	const password = "Very$ecret-Share-Pass"
	saved, err := m.SaveDestination(context.Background(), Destination{Label: "NAS", Kind: DestinationSMB, Enabled: true, Encrypted: true,
		Share: &ShareSettings{Host: "nas.lan", Share: "backups", Folder: "bms", Username: "svc", Domain: "HOME", Password: password}})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Share == nil || saved.Share.Password != "" || !saved.Share.HasPassword || saved.Reference != "//nas.lan/backups/bms" || !saved.RecoveryKeyAvailable {
		t.Fatalf("saved = %+v share=%+v", saved, saved.Share)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "bookmarksync.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(password)) {
		t.Fatal("SMB password stored in plain text")
	}
	snap, err := m.Snapshot(context.Background())
	if err != nil || len(snap.Destinations) != 1 || snap.Destinations[0].Share.Password != "" || !snap.Destinations[0].Share.HasPassword {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	// Edit without a password keeps the stored one.
	edit := snap.Destinations[0]
	edit.Label = "NAS renamed"
	if _, err := m.SaveDestination(context.Background(), edit); err != nil {
		t.Fatal(err)
	}
	stored, err := m.findDestination(context.Background(), saved.ID)
	if err != nil || len(stored.sealedSecret) == 0 {
		t.Fatalf("stored secret lost: %v", err)
	}
	source := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(source, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	name := backupArchiveName(TriggerManual, time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC), strings.Repeat("c", 32))
	if err := smb.Publish(context.Background(), stored, source, name); err != nil {
		t.Fatal(err)
	}
	if len(runner.envs) == 0 {
		t.Fatal("rclone ran without share settings")
	}
	env := runner.envs[len(runner.envs)-1]
	if got := rcloneReveal(t, envValue(env, "RCLONE_CONFIG_BOOKMARKSYNCSMB_PASS")); got != password {
		t.Fatalf("revealed password = %q", got)
	}
	if envValue(env, "RCLONE_CONFIG_BOOKMARKSYNCSMB_TYPE") != "smb" || envValue(env, "RCLONE_CONFIG_BOOKMARKSYNCSMB_DOMAIN") != "HOME" {
		t.Fatalf("env = %v", env)
	}
	for _, call := range runner.calls {
		for _, arg := range call.args {
			if strings.Contains(arg, password) {
				t.Fatal("password passed on the command line")
			}
		}
	}
	last := runner.calls[len(runner.calls)-1].args
	if got := last[len(last)-1]; got != "bookmarksyncsmb:backups/bms" {
		t.Fatalf("remote = %q", got)
	}
	// Testing a saved destination without retyping the password uses the stored one.
	runner.envs = nil
	if err := m.TestDestination(context.Background(), edit); err != nil {
		t.Fatal(err)
	}
	if rcloneReveal(t, envValue(runner.envs[0], "RCLONE_CONFIG_BOOKMARKSYNCSMB_PASS")) != password {
		t.Fatal("test did not use the stored password")
	}
	_ = db
}

func TestSMBPasswordNeedsInstanceKey(t *testing.T) {
	_, _, m := managerFixture(t)
	_, err := m.SaveDestination(context.Background(), Destination{Label: "NAS", Kind: DestinationSMB, Enabled: true,
		Share: &ShareSettings{Host: "nas", Share: "b", Username: "u", Password: "pw"}})
	if err == nil {
		t.Fatal("password saved without a sealer")
	}
}

func TestShareSettingsOnlyForShareKinds(t *testing.T) {
	_, _, m := managerFixture(t)
	dir := t.TempDir()
	saved, err := m.SaveDestination(context.Background(), Destination{Label: "L", Kind: DestinationLocal, Reference: dir, Enabled: true, Share: &ShareSettings{Host: "x"}})
	if err != nil || saved.Share != nil {
		t.Fatalf("local destination kept share settings: %+v %v", saved, err)
	}
}
