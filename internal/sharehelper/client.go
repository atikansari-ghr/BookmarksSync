package sharehelper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
)

// Client is the service side. It implements backup.ShareMounter.
type Client struct {
	QueueDir  string
	MountRoot string
	// Wait bounds how long Mount and Unmount wait for the helper's answer.
	Wait    time.Duration
	Mounted func(path string) bool
	Poll    time.Duration
}

// NewClient returns a client, or nil when either path is empty.
func NewClient(queueDir, mountRoot string) *Client {
	if queueDir == "" || mountRoot == "" {
		return nil
	}
	return &Client{QueueDir: filepath.Clean(queueDir), MountRoot: filepath.Clean(mountRoot)}
}

func (c *Client) mounted(path string) bool {
	if c.Mounted != nil {
		return c.Mounted(path)
	}
	return backup.NFSMountedAt(path)
}

// Available reports whether the helper's queue exists and can take requests.
func (c *Client) Available() bool {
	if c == nil {
		return false
	}
	if CheckLayout(c.QueueDir, c.MountRoot) != nil {
		return false
	}
	probe, err := os.CreateTemp(filepath.Join(c.QueueDir, "inbox"), ".probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	probe.Close()
	_ = os.Remove(name)
	return true
}

func (c *Client) MountPoint(id string) string {
	if c == nil || !validID(id) {
		return ""
	}
	return filepath.Join(c.MountRoot, id)
}

func (c *Client) Mount(ctx context.Context, id string, share backup.ShareSettings) (backup.ShareStatus, error) {
	share.Password, share.HasPassword = "", false
	normalized, err := backup.NormalizeNFSShare(share)
	if err != nil {
		return backup.ShareStatus{}, err
	}
	return c.request(ctx, Request{Op: OpMount, ID: id, Share: &normalized})
}

func (c *Client) Unmount(ctx context.Context, id string) (backup.ShareStatus, error) {
	return c.request(ctx, Request{Op: OpUnmount, ID: id})
}

func (c *Client) Forget(ctx context.Context, id string) error {
	_, err := c.send(Request{Op: OpForget, ID: id})
	return err
}

// Status combines the helper's last answer with what this process can see.
func (c *Client) Status(_ context.Context, id string) backup.ShareStatus {
	if c == nil || !validID(id) {
		return backup.ShareStatus{State: backup.ShareUnavailable}
	}
	st, ok := c.readStatus(id)
	visible := c.mounted(c.MountPoint(id))
	out := backup.ShareStatus{State: backup.ShareUnmounted}
	if ok {
		t := st.UpdatedAt
		out = backup.ShareStatus{State: st.State, Error: st.Error, UpdatedAt: &t}
	}
	switch {
	case visible:
		out.State = backup.ShareMounted
		if out.Error == "share_busy" || out.Error == "unmount_failed" {
			break
		}
		out.Error = ""
	case out.State == backup.ShareMounted:
		// The host mounted it but this process cannot see it: usually a Docker
		// bind mount without rslave propagation.
		out.State, out.Error = backup.ShareNotVisible, "mount_not_visible"
	}
	return out
}

func (c *Client) readStatus(id string) (Status, bool) {
	raw, err := os.ReadFile(filepath.Join(c.QueueDir, "state", id+".json"))
	if err != nil || len(raw) > maxRequestBytes {
		return Status{}, false
	}
	var st Status
	if json.Unmarshal(raw, &st) != nil || st.ID != id {
		return Status{}, false
	}
	return st, true
}

func (c *Client) send(req Request) (string, error) {
	if c == nil || !validID(req.ID) {
		return "", backup.ErrShareHelperUnavailable
	}
	if CheckLayout(c.QueueDir, c.MountRoot) != nil {
		return "", backup.ErrShareHelperUnavailable
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	req.Version, req.RequestID = 1, hex.EncodeToString(b)
	raw, err := json.Marshal(req)
	if err != nil || len(raw) > maxRequestBytes {
		return "", errors.New("share request is invalid")
	}
	inbox := filepath.Join(c.QueueDir, "inbox")
	tmp, err := os.CreateTemp(inbox, ".req-*")
	if err != nil {
		return "", backup.ErrShareHelperUnavailable
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return "", errors.New("share request could not be queued")
	}
	if err := tmp.Close(); err != nil {
		return "", errors.New("share request could not be queued")
	}
	if err := os.Rename(tmp.Name(), filepath.Join(inbox, req.RequestID+".json")); err != nil {
		return "", errors.New("share request could not be queued")
	}
	return req.RequestID, nil
}

func (c *Client) request(ctx context.Context, req Request) (backup.ShareStatus, error) {
	requestID, err := c.send(req)
	if err != nil {
		return backup.ShareStatus{State: backup.ShareUnavailable}, err
	}
	wait, poll := c.Wait, c.Poll
	if wait <= 0 {
		wait = 75 * time.Second
	}
	if poll <= 0 {
		poll = 250 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		if st, ok := c.readStatus(req.ID); ok && st.RequestID == requestID {
			return c.Status(ctx, req.ID), nil
		}
		select {
		case <-ctx.Done():
			return backup.ShareStatus{State: backup.SharePending, Error: "helper_no_answer"}, nil
		case <-ticker.C:
		}
	}
}

var _ backup.ShareMounter = (*Client)(nil)
