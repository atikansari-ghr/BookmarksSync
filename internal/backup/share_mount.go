package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// ShareState is the mount state of a host-mounted NFS share.
type ShareState string

const (
	ShareMounted     ShareState = "mounted"
	ShareUnmounted   ShareState = "unmounted"
	SharePending     ShareState = "pending"
	ShareFailed      ShareState = "failed"
	ShareNotVisible  ShareState = "not_visible"
	ShareUnavailable ShareState = "unavailable"
)

// ShareStatus is what administrators see about a host-mounted share. Error is
// a fixed code, never raw command output.
type ShareStatus struct {
	State     ShareState `json:"state"`
	Error     string     `json:"error,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// ShareMounter asks the host share helper to mount or unmount NFS exports.
type ShareMounter interface {
	Available() bool
	MountPoint(id string) string
	Mount(ctx context.Context, id string, share ShareSettings) (ShareStatus, error)
	Unmount(ctx context.Context, id string) (ShareStatus, error)
	Forget(ctx context.Context, id string) error
	Status(ctx context.Context, id string) ShareStatus
}

// NormalizeNFSShare validates NFS share settings the same way destinations do.
func NormalizeNFSShare(s ShareSettings) (ShareSettings, error) {
	out, _, err := normalizeShare(DestinationNFSShare, &s)
	return out, err
}

// ErrShareHelperUnavailable means the host share helper is not installed.
var ErrShareHelperUnavailable = errors.New("NFS share helper is not installed on this host")

// NFSShareDriver writes archives into an NFS export mounted by the host share
// helper. It mounts the export on demand and then behaves like an NFS folder.
type NFSShareDriver struct {
	Mounter ShareMounter
}

func (d NFSShareDriver) directory(ctx context.Context, destination Destination) (Destination, error) {
	if destination.Kind != DestinationNFSShare || destination.ID == "" {
		return Destination{}, errors.New("NFS share destination must be saved before use")
	}
	if d.Mounter == nil || !d.Mounter.Available() {
		return Destination{}, ErrShareHelperUnavailable
	}
	share, _, err := normalizeShare(DestinationNFSShare, destination.Share)
	if err != nil {
		return Destination{}, errors.New("NFS share destination is invalid")
	}
	point := d.Mounter.MountPoint(destination.ID)
	if point == "" {
		return Destination{}, ErrShareHelperUnavailable
	}
	if !nfsMountedAt(point) {
		status, err := d.Mounter.Mount(ctx, destination.ID, share)
		if err != nil {
			return Destination{}, err
		}
		if status.State != ShareMounted || !nfsMountedAt(point) {
			return Destination{}, errors.New("NFS share is not mounted")
		}
	}
	dir := point
	if share.Folder != "" {
		dir = filepath.Join(point, filepath.FromSlash(share.Folder))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Destination{}, errors.New("NFS share folder could not be created")
		}
	}
	return Destination{Kind: DestinationNFS, Reference: filepath.Clean(dir)}, nil
}

func (d NFSShareDriver) Test(ctx context.Context, destination Destination) error {
	target, err := d.directory(ctx, destination)
	if err != nil {
		return err
	}
	return FilesystemDriver{}.Test(ctx, target)
}

func (d NFSShareDriver) Publish(ctx context.Context, destination Destination, sourcePath, name string) error {
	target, err := d.directory(ctx, destination)
	if err != nil {
		return err
	}
	return FilesystemDriver{}.Publish(ctx, target, sourcePath, name)
}

func (d NFSShareDriver) Delete(ctx context.Context, destination Destination, name string) error {
	target, err := d.directory(ctx, destination)
	if err != nil {
		return err
	}
	return FilesystemDriver{}.Delete(ctx, target, name)
}

var _ DestinationDriver = NFSShareDriver{}

// nfsMountedAt reports whether an NFS file system is mounted exactly at path,
// as seen by this process.
func nfsMountedAt(path string) bool {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	point, kind := mountPointFromInfo(path, string(data))
	return point == filepath.Clean(path) && (kind == "nfs" || kind == "nfs4")
}

// NFSMountedAt is nfsMountedAt for the share helper and its client.
func NFSMountedAt(path string) bool { return nfsMountedAt(path) }

// ShareStatus returns the mount state of a host-mounted NFS share destination.
func (m *Manager) ShareStatus(ctx context.Context, id string) (ShareStatus, error) {
	destination, err := m.findDestination(ctx, id)
	if err != nil {
		return ShareStatus{}, err
	}
	if destination.Kind != DestinationNFSShare {
		return ShareStatus{}, ErrInvalidDestination
	}
	if m.shares == nil || !m.shares.Available() {
		return ShareStatus{State: ShareUnavailable}, nil
	}
	return m.shares.Status(ctx, id), nil
}

// MountShare asks the host helper to mount a saved NFS share destination.
func (m *Manager) MountShare(ctx context.Context, id string) (ShareStatus, error) {
	destination, err := m.findDestination(ctx, id)
	if err != nil {
		return ShareStatus{}, err
	}
	if destination.Kind != DestinationNFSShare || destination.Share == nil {
		return ShareStatus{}, ErrInvalidDestination
	}
	if m.shares == nil || !m.shares.Available() {
		return ShareStatus{State: ShareUnavailable}, ErrShareHelperUnavailable
	}
	return m.shares.Mount(ctx, id, *destination.Share)
}

// UnmountShare asks the host helper to unmount a saved NFS share destination.
func (m *Manager) UnmountShare(ctx context.Context, id string) (ShareStatus, error) {
	destination, err := m.findDestination(ctx, id)
	if err != nil {
		return ShareStatus{}, err
	}
	if destination.Kind != DestinationNFSShare {
		return ShareStatus{}, ErrInvalidDestination
	}
	if m.shares == nil || !m.shares.Available() {
		return ShareStatus{State: ShareUnavailable}, ErrShareHelperUnavailable
	}
	if len(m.gate) > 0 {
		return ShareStatus{}, ErrAlreadyRunning
	}
	return m.shares.Unmount(ctx, id)
}

// ShareHelperAvailable reports whether host-mounted NFS shares can be used.
func (m *Manager) ShareHelperAvailable() bool { return m.shares != nil && m.shares.Available() }
