// Package sharehelper lets the unprivileged BookmarksSync service ask a small,
// root-run host helper to mount NFS exports for backup destinations.
//
// The service writes one JSON request per file into the helper's inbox. A
// systemd path unit starts the helper, which claims each request, validates
// it again, runs mount(8) or umount(8) on a fixed mount point and writes a
// status file the service can read. Requests carry no secrets, and status
// files carry only fixed error codes, never command output.
package sharehelper

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
)

const (
	// OwnerText marks a queue directory created by the setup script.
	OwnerText = "BookmarksSync share helper queue"
	// DefaultQueueDir and DefaultMountRoot are the paths the setup script uses.
	DefaultQueueDir  = "/var/lib/bookmarksync-shares"
	DefaultMountRoot = "/srv/bookmarksync-shares"

	OpMount   = "mount"
	OpUnmount = "unmount"
	OpForget  = "forget"

	maxRequestBytes = 4096
)

var (
	idPattern          = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
	requestNamePattern = regexp.MustCompile(`^([0-9a-f]{32})\.json$`)
)

// Request asks the helper to change one share.
type Request struct {
	Version   int                   `json:"version"`
	RequestID string                `json:"requestId"`
	Op        string                `json:"op"`
	ID        string                `json:"id"`
	Share     *backup.ShareSettings `json:"share,omitempty"`
}

// Status is written by the helper after each request for a share.
type Status struct {
	ID        string            `json:"id"`
	RequestID string            `json:"requestId"`
	State     backup.ShareState `json:"state"`
	Error     string            `json:"error,omitempty"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

func validID(id string) bool { return idPattern.MatchString(id) }

// parseRequest decodes and validates a request strictly.
func parseRequest(raw []byte) (Request, error) {
	if len(raw) == 0 || len(raw) > maxRequestBytes {
		return Request{}, errors.New("request size is invalid")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var r Request
	if err := dec.Decode(&r); err != nil {
		return Request{}, errors.New("request is not valid JSON")
	}
	if dec.More() {
		return Request{}, errors.New("request has trailing data")
	}
	if r.Version != 1 || !validID(r.ID) || len(r.RequestID) != 32 || !idPattern.MatchString(r.RequestID) {
		return Request{}, errors.New("request identity is invalid")
	}
	switch r.Op {
	case OpMount:
		if r.Share == nil {
			return Request{}, errors.New("mount request needs share settings")
		}
		share, err := backup.NormalizeNFSShare(*r.Share)
		if err != nil {
			return Request{}, err
		}
		r.Share = &share
	case OpUnmount, OpForget:
		r.Share = nil
	default:
		return Request{}, errors.New("request operation is invalid")
	}
	return r, nil
}

// mountOptions builds the mount(8) -o value. The helper always adds nosuid,
// nodev and noexec, and defaults to a soft mount so a vanished server fails a
// backup instead of hanging the service forever.
func mountOptions(share backup.ShareSettings) string {
	opts := []string{"nosuid", "nodev", "noexec"}
	has := func(prefix string) bool {
		for _, o := range share.Options {
			if o == prefix || strings.HasPrefix(o, prefix+"=") {
				return true
			}
		}
		return false
	}
	if !has("hard") && !has("soft") {
		opts = append(opts, "soft")
	}
	if !has("timeo") {
		opts = append(opts, "timeo=150")
	}
	if !has("retrans") {
		opts = append(opts, "retrans=3")
	}
	if share.NFSVersion != "" {
		opts = append(opts, "vers="+share.NFSVersion)
	}
	if share.Port != 0 {
		opts = append(opts, "port="+strconv.Itoa(share.Port))
	}
	opts = append(opts, share.Options...)
	return strings.Join(opts, ",")
}

// mountSource is the server:/export argument for mount(8).
func mountSource(share backup.ShareSettings) string {
	host := share.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + share.Export
}

// classifyMountError maps mount(8) output to a fixed code shown to admins.
func classifyMountError(output string) string {
	lower := strings.ToLower(output)
	has := func(s string) bool { return strings.Contains(lower, s) }
	switch {
	case has("access denied"), has("permission denied"):
		return "access_denied"
	case has("bad option"), has("wrong fs type"), has("helper program"), has("no such device"), has("unknown filesystem type"):
		return "nfs_client_missing"
	case has("no such file or directory"), has("does not exist"):
		return "export_not_found"
	case has("operation not permitted"), has("must be superuser"):
		return "mount_not_permitted"
	case has("protocol not supported"), has("requested nfs version"):
		return "version_unsupported"
	case has("connection refused"), has("timed out"), has("no route to host"), has("network is unreachable"), has("failed to resolve"), has("name or service not known"):
		return "server_unreachable"
	default:
		return "mount_failed"
	}
}
