package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
	"github.com/atikansari-ghr/BookmarksSync/internal/sharehelper"
)

// deferredSealer lets the backup manager be built before the instance key is
// loaded. Until set, sealing fails and SMB passwords cannot be stored.
type deferredSealer struct {
	mu  sync.RWMutex
	box backup.Sealer
}

func (d *deferredSealer) set(box backup.Sealer) {
	d.mu.Lock()
	d.box = box
	d.mu.Unlock()
}

func (d *deferredSealer) get() (backup.Sealer, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.box == nil {
		return nil, errors.New("instance key is not configured (set BOOKMARKSYNC_PUBLIC_URL)")
	}
	return d.box, nil
}

func (d *deferredSealer) Seal(plain []byte, binding string) ([]byte, error) {
	box, err := d.get()
	if err != nil {
		return nil, err
	}
	return box.Seal(plain, binding)
}

func (d *deferredSealer) Open(sealed []byte, binding string) ([]byte, error) {
	box, err := d.get()
	if err != nil {
		return nil, err
	}
	return box.Open(sealed, binding)
}

const shareHelperUsage = `usage: bookmarksync share-helper [--queue DIR] [--mount-root DIR] [--check]

Runs as root from the bookmarksync-shares systemd units installed by
scripts/share-helper/setup.sh. It remounts wanted NFS shares, handles queued
mount and unmount requests from the web interface, and exits.
`

func shareHelperCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("share-helper", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	queue := fs.String("queue", sharehelper.DefaultQueueDir, "")
	root := fs.String("mount-root", sharehelper.DefaultMountRoot, "")
	check := fs.Bool("check", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, shareHelperUsage)
			return 0
		}
		fmt.Fprint(stderr, shareHelperUsage)
		return 2
	}
	if err := sharehelper.CheckLayout(*queue, *root); err != nil {
		fmt.Fprintf(stderr, "bookmarksync share-helper: %v\n", err)
		return 1
	}
	if *check {
		fmt.Fprintln(stdout, "bookmarksync share-helper: layout OK")
		return 0
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(stderr, "bookmarksync share-helper: must run as root")
		return 1
	}
	w := &sharehelper.Worker{QueueDir: *queue, MountRoot: *root}
	if err := w.Process(ctx); err != nil {
		fmt.Fprintf(stderr, "bookmarksync share-helper: %v\n", err)
		return 1
	}
	return 0
}
