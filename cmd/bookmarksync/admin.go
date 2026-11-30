package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/config"
	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/geoip"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/network"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
)

// errUsage marks a mistake in how a command was invoked (exit status 2).
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

func usageErr(format string, a ...any) error { return errUsage{fmt.Sprintf(format, a...)} }

type adminCmd struct {
	name    string
	summary string
	flags   string // flag help, shown by --help
	run     func(e *adminEnv, fs *flag.FlagSet) error
	setup   func(fs *flag.FlagSet, o *cmdOpts)
}

// cmdOpts holds flag values shared by the admin commands.
type cmdOpts struct {
	dataDir                            string
	username, label, mode, owner, user string
	geoFile                            string
	geoTarget                          string
	shareOwner                         string
	folderID, shareFolder, id          int64
	admin, passwordStdin, active       bool
	history, all                       bool
}

type adminEnv struct {
	ctx    context.Context
	db     *database.DB
	ids    *identity.Service
	svc    *bookmarks.Service
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	o      *cmdOpts
}

var adminGroups = map[string][]adminCmd{
	"user": {
		{name: "create", summary: "create a user (the password is read from standard input)",
			flags: "  --username NAME   login name (no ':' or control characters)\n  --password-stdin  read the password (at least 12 bytes) from the first line of standard input\n  --admin           give the user the admin role\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) {
				fs.StringVar(&o.username, "username", "", "")
				fs.BoolVar(&o.passwordStdin, "password-stdin", false, "")
				fs.BoolVar(&o.admin, "admin", false, "")
			}, run: userCreate},
		{name: "list", summary: "list users", setup: func(fs *flag.FlagSet, o *cmdOpts) {}, run: userList},
		{name: "set-active", summary: "enable or disable a user (disabling revokes all their credentials for good; reactivation needs new ones)",
			flags: "  --username NAME   the user\n  --active=true|false\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) {
				fs.StringVar(&o.username, "username", "", "")
				fs.BoolVar(&o.active, "active", true, "")
			}, run: userSetActive},
	},
	"credential": {
		{name: "create", summary: "create a per-device app credential; its secret is printed once",
			flags: "  --username NAME      the user the credential belongs to\n" +
				"  --mode view|edit     required: view = download-only (reads and lock only), edit = read and write\n" +
				"  --label TEXT         a name for the device\n" +
				"  --share-owner OWNER --share-folder FOLDER_ID\n" +
				"                       bind the credential to a folder OWNER has shared with --username\n" +
				"                       (default: the user's own private collection)\n\n" +
				"The secret is written once to standard output (nothing else is printed there) and\n" +
				"cannot be shown again; use it as the floccus password. Never reuse the website password.\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) {
				fs.StringVar(&o.username, "username", "", "")
				fs.StringVar(&o.mode, "mode", "", "")
				fs.StringVar(&o.label, "label", "", "")
				fs.StringVar(&o.shareOwner, "share-owner", "", "")
				fs.Int64Var(&o.shareFolder, "share-folder", 0, "")
			}, run: credentialCreate},
		{name: "list", summary: "list a user's credentials (never shows secrets)",
			flags: "  --username NAME\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) { fs.StringVar(&o.username, "username", "", "") }, run: credentialList},
		{name: "revoke", summary: "revoke a credential immediately",
			flags: "  --id ID   credential id from \"credential list\"\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) { fs.Int64Var(&o.id, "id", 0, "") }, run: credentialRevoke},
	},
	"share": {
		{name: "grant", summary: "share a folder with an existing user (or change the mode of an existing grant)",
			flags: "  --owner NAME      the folder's owner\n  --folder-id ID    the folder (not a Bookmarks Bar / Other Bookmarks root)\n  --user NAME       the recipient\n  --mode view|edit  required\n",
			setup: shareFlags(true), run: shareGrant},
		{name: "revoke", summary: "remove a grant; credentials bound to it stop working immediately",
			flags: "  --owner NAME\n  --folder-id ID\n  --user NAME\n",
			setup: shareFlags(false), run: shareRevoke},
		{name: "list", summary: "list the grants an owner has made",
			flags: "  --owner NAME\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) { fs.StringVar(&o.owner, "owner", "", "") }, run: shareList},
	},
	"network": {
		{name: "reset-geo", summary: "restore the default access policy (geographic filtering on, allow Saudi Arabia and India, deny unknown, no IP rules or allowances) and cancel any change waiting for confirmation", setup: func(fs *flag.FlagSet, o *cmdOpts) {}, run: networkResetGeo},
		{name: "policy", summary: "show the access policy the server enforces now and any change waiting for confirmation", setup: func(fs *flag.FlagSet, o *cmdOpts) {}, run: networkShowPolicy},
		{name: "validate-geo", summary: "validate a GeoIP Country database and print its build time",
			flags: "  --file PATH   path to an MMDB Country database\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) { fs.StringVar(&o.geoFile, "file", "", "") }, run: networkValidateGeo},
		{name: "import-geo", summary: "validate a Country database and install it as the server-managed database",
			flags: "  --file PATH   path to an MMDB Country database\n  --target PATH database to replace (default: geoip/GeoLite2-Country.mmdb in the data directory)\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) {
				fs.StringVar(&o.geoFile, "file", "", "")
				fs.StringVar(&o.geoTarget, "target", "", "")
			}, run: networkImportGeo},
		{name: "blocks", summary: "list client addresses blocked after failed sign-ins or by an administrator",
			flags: "  --history   include expired and lifted blocks\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) { fs.BoolVar(&o.history, "history", false, "") }, run: networkBlocks},
		{name: "unblock", summary: "lift a client-address block (local recovery; a running server applies it within 15 seconds)",
			flags: "  --id ID   block id from \"network blocks\"\n  --all     lift every active block\n",
			setup: func(fs *flag.FlagSet, o *cmdOpts) {
				fs.Int64Var(&o.id, "id", 0, "")
				fs.BoolVar(&o.all, "all", false, "")
			}, run: networkUnblock},
	},
}

func shareFlags(withMode bool) func(*flag.FlagSet, *cmdOpts) {
	return func(fs *flag.FlagSet, o *cmdOpts) {
		fs.StringVar(&o.owner, "owner", "", "")
		fs.Int64Var(&o.folderID, "folder-id", 0, "")
		fs.StringVar(&o.user, "user", "", "")
		if withMode {
			fs.StringVar(&o.mode, "mode", "", "")
		}
	}
}

func groupUsage(group string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "usage: bookmarksync %s <command> [flags]\n\ncommands:\n", group)
	for _, c := range adminGroups[group] {
		fmt.Fprintf(&sb, "  %-11s %s\n", c.name, c.summary)
	}
	fmt.Fprintf(&sb, "\nRun \"bookmarksync %s <command> --help\" for flags. Every command accepts --data-dir (default ./data, env BOOKMARKSYNC_DATA_DIR).\n", group)
	return sb.String()
}

func cmdUsage(group string, c adminCmd) string {
	return fmt.Sprintf("usage: bookmarksync %s %s [flags] [--data-dir dir]\n\n%s\n\nflags:\n%s", group, c.name, c.summary, c.flags)
}

func admin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	group := args[0]
	if len(args) < 2 {
		fmt.Fprint(stderr, groupUsage(group))
		return 2
	}
	if args[1] == "--help" || args[1] == "-h" || args[1] == "help" {
		fmt.Fprint(stdout, groupUsage(group))
		return 0
	}
	var cmd *adminCmd
	for i := range adminGroups[group] {
		if adminGroups[group][i].name == args[1] {
			cmd = &adminGroups[group][i]
		}
	}
	if cmd == nil {
		fmt.Fprintf(stderr, "bookmarksync: unknown command %q\n%s", group+" "+args[1], groupUsage(group))
		return 2
	}
	o := &cmdOpts{dataDir: config.DefaultDataDir}
	if v := getenv(config.EnvDataDir); v != "" {
		o.dataDir = v
	}
	fs := flag.NewFlagSet(group+" "+cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.dataDir, "data-dir", o.dataDir, "")
	cmd.setup(fs, o)
	if err := fs.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, cmdUsage(group, *cmd))
			return 0
		}
		fmt.Fprintf(stderr, "bookmarksync: %v\n\n%s", err, cmdUsage(group, *cmd))
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "bookmarksync: unexpected argument (passwords and secrets are never accepted as arguments)\n\n%s", cmdUsage(group, *cmd))
		return 2
	}
	if group == "network" && (cmd.name == "validate-geo" || cmd.name == "import-geo") {
		e := &adminEnv{ctx: ctx, stdout: stdout, stderr: stderr, o: o}
		if err := cmd.run(e, fs); err != nil {
			var usage errUsage
			if errors.As(err, &usage) {
				fmt.Fprintf(stderr, "bookmarksync: %v\n\n%s", err, cmdUsage(group, *cmd))
				return 2
			}
			fmt.Fprintf(stderr, "bookmarksync: %v\n", err)
			return 1
		}
		return 0
	}
	db, err := database.Open(ctx, config.Config{DataDir: o.dataDir}.DatabasePath())
	if err != nil {
		fmt.Fprintf(stderr, "bookmarksync: %v\n", err)
		return 1
	}
	defer db.Close()
	e := &adminEnv{ctx: ctx, db: db, ids: identity.New(db.SQL()), svc: bookmarks.New(db.SQL()), stdin: stdin, stdout: stdout, stderr: stderr, o: o}
	if err := cmd.run(e, fs); err != nil {
		var u errUsage
		if errors.As(err, &u) {
			fmt.Fprintf(stderr, "bookmarksync: %v\n\n%s", err, cmdUsage(group, *cmd))
			return 2
		}
		fmt.Fprintf(stderr, "bookmarksync: %v\n", err)
		return 1
	}
	return 0
}

func (e *adminEnv) user(name string) (identity.User, error) {
	if name == "" {
		return identity.User{}, usageErr("a user name is required")
	}
	u, err := e.ids.GetUser(e.ctx, name)
	if errors.Is(err, identity.ErrNotFound) {
		return identity.User{}, fmt.Errorf("no such user %q", name)
	}
	return u, err
}

func parseMode(s string) (identity.Mode, error) {
	switch identity.Mode(s) {
	case identity.ModeView, identity.ModeEdit:
		return identity.Mode(s), nil
	}
	return "", usageErr("--mode must be \"view\" or \"edit\"")
}

func userCreate(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.username == "" {
		return usageErr("--username is required")
	}
	if !e.o.passwordStdin {
		return usageErr("the password must be supplied on standard input with --password-stdin")
	}
	line, err := bufio.NewReader(io.LimitReader(e.stdin, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("no password received on standard input")
	}
	u, err := e.ids.CreateUser(e.ctx, e.o.username, password, e.o.admin)
	if err != nil {
		return err
	}
	if err := e.svc.EnsureCollection(e.ctx, u.ID); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "created user %s (id %d, admin=%t)\n", u.Username, u.ID, u.IsAdmin)
	return nil
}

func networkPolicyStore(e *adminEnv) *network.PolicyStore {
	return network.NewPolicyStore(e.db.SQL(), func(ctx context.Context) (network.Policy, error) {
		settings, err := e.ids.SystemSettings(ctx)
		if err != nil {
			return network.Policy{}, err
		}
		return network.PolicyFromSettings(settings)
	})
}

func networkResetGeo(e *adminEnv, _ *flag.FlagSet) error {
	mode, countries := "allow", "IN,SA"
	// Keep the earlier settings consistent for older builds after a downgrade.
	if _, err := e.ids.UpdateSystemSettings(e.ctx, map[string]*string{
		network.SettingGeoMode: &mode, network.SettingGeoCountries: &countries,
	}); err != nil {
		return err
	}
	rev, err := networkPolicyStore(e).Reset(e.ctx)
	if err != nil {
		return err
	}
	if err := e.ids.RecordSystemActivity(e.ctx, "system_settings_updated", "system", 0); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "country access policy reset to allow IN,SA (revision %d); unknown locations denied, IP rules and temporary allowances cleared\n", rev.ID)
	return nil
}

func networkShowPolicy(e *adminEnv, _ *flag.FlagSet) error {
	store := networkPolicyStore(e)
	if _, err := store.ExpirePending(e.ctx); err != nil {
		return err
	}
	st, err := store.State(e.ctx)
	if err != nil {
		return err
	}
	print := func(label string, r network.Revision) {
		p := r.Policy
		countries := strings.Join(p.Countries, ",")
		if countries == "" {
			countries = "(none)"
		}
		fmt.Fprintf(e.stdout, "%s revision %d (%s, %s)\n", label, r.ID, r.Kind, r.CreatedAt.Format(time.RFC3339))
		fmt.Fprintf(e.stdout, "  geographic filtering: %t\n  country rule: %s %s\n  unknown locations: %s\n", p.GeoEnabled, p.Mode, countries, p.UnknownCountry)
		blocks, trusts := 0, 0
		for _, rule := range p.Rules {
			if rule.Action == network.RuleBlock {
				blocks++
			} else {
				trusts++
			}
		}
		fmt.Fprintf(e.stdout, "  IP rules: %d block, %d trust\n  temporary allowances: %d\n  display time zone: %s\n", blocks, trusts, len(p.Allowances), p.TimeZone)
	}
	print("confirmed", st.Confirmed)
	if st.Pending != nil {
		print("pending", *st.Pending)
		fmt.Fprintf(e.stdout, "  enforced now; rolled back at %s unless confirmed\n", st.Pending.ConfirmBy.Format(time.RFC3339))
	}
	return nil
}

func networkValidateGeo(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.geoFile == "" {
		return usageErr("--file is required")
	}
	db, err := network.OpenCountryDatabase(e.o.geoFile)
	if err != nil {
		return err
	}
	defer db.Close()
	fmt.Fprintf(e.stdout, "GeoIP country database valid; build time %s\n", db.BuildTime().UTC().Format(time.RFC3339))
	return nil
}

// networkImportGeo installs a validated database atomically, for example to seed a
// server-managed database (BOOKMARKSYNC_GEOIP_UPDATES=app) from an existing
// host-managed file before switching modes. The previous file is kept on failure.
func networkImportGeo(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.geoFile == "" {
		return usageErr("--file is required")
	}
	target := e.o.geoTarget
	if target == "" {
		target = config.Config{DataDir: e.o.dataDir, GeoIPUpdates: config.GeoIPUpdatesApp}.GeoIPDatabasePath()
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}
	src, err := os.Open(e.o.geoFile)
	if err != nil {
		return err
	}
	defer src.Close()
	inst, err := geoip.Install(src, target, "")
	if err != nil {
		return err
	}
	state := "installed"
	if !inst.Changed {
		state = "already installed"
	}
	fmt.Fprintf(e.stdout, "%s %s (build time %s) at %s; a running server picks it up within 30 seconds\n", inst.Edition, state, inst.BuildTime.Format(time.RFC3339), target)
	return nil
}

func userList(e *adminEnv, _ *flag.FlagSet) error {
	rows, err := e.db.SQL().QueryContext(e.ctx, `SELECT id, username, is_admin, active FROM users ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tUSERNAME\tADMIN\tACTIVE")
	for rows.Next() {
		var id int64
		var name string
		var admin, active int
		if err := rows.Scan(&id, &name, &admin, &active); err != nil {
			return err
		}
		fmt.Fprintf(tw, "%d\t%s\t%t\t%t\n", id, name, admin == 1, active == 1)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return tw.Flush()
}

func userSetActive(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.username == "" {
		return usageErr("--username is required")
	}
	if err := e.ids.SetActive(e.ctx, e.o.username, e.o.active); err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			return fmt.Errorf("no such user %q", e.o.username)
		}
		return err
	}
	fmt.Fprintf(e.stdout, "user %s active=%t\n", e.o.username, e.o.active)
	return nil
}

func credentialCreate(e *adminEnv, _ *flag.FlagSet) error {
	mode, err := parseMode(e.o.mode)
	if err != nil {
		return err
	}
	u, err := e.user(e.o.username)
	if err != nil {
		return err
	}
	nc := identity.NewCredential{UserID: u.ID, Label: e.o.label, Mode: mode}
	if e.o.shareOwner != "" || e.o.shareFolder != 0 {
		if e.o.shareOwner == "" || e.o.shareFolder == 0 {
			return usageErr("--share-owner and --share-folder must be given together")
		}
		owner, err := e.user(e.o.shareOwner)
		if err != nil {
			return err
		}
		sh, err := e.svc.FindShare(e.ctx, owner.ID, e.o.shareFolder, u.ID)
		if errors.Is(err, bookmarks.ErrNotFound) {
			return fmt.Errorf("%s has not shared folder %d with %s", owner.Username, e.o.shareFolder, u.Username)
		}
		if err != nil {
			return err
		}
		nc.Kind, nc.ShareID = identity.KindShare, sh.ID
	}
	c, secret, err := e.ids.CreateCredential(e.ctx, nc)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stderr, "Credential %d created for %s (%s, %s). The secret below will not be shown again; copy it now.\n", c.ID, u.Username, c.Kind, c.Mode)
	fmt.Fprintln(e.stdout, secret)
	return nil
}

func credentialList(e *adminEnv, _ *flag.FlagSet) error {
	u, err := e.user(e.o.username)
	if err != nil {
		return err
	}
	list, err := e.ids.ListCredentials(e.ctx, u.ID)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tLABEL\tKIND\tSHARE\tMODE\tCREATED\tLAST USED\tSTATE")
	for _, c := range list {
		last, state := "never", "active"
		if !c.LastUsedAt.IsZero() {
			last = c.LastUsedAt.Format("2006-01-02 15:04")
		}
		if c.Revoked {
			state = "revoked"
		}
		share := "-"
		if c.ShareID != 0 {
			share = fmt.Sprint(c.ShareID)
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, c.Label, c.Kind, share, c.Mode, c.CreatedAt.Format("2006-01-02 15:04"), last, state)
	}
	return tw.Flush()
}

func credentialRevoke(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.id <= 0 {
		return usageErr("--id is required")
	}
	if err := e.ids.RevokeCredential(e.ctx, e.o.id); err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			return fmt.Errorf("no credential with id %d", e.o.id)
		}
		return err
	}
	fmt.Fprintf(e.stdout, "credential %d revoked\n", e.o.id)
	return nil
}

func (e *adminEnv) shareParties() (owner, recipient identity.User, err error) {
	if e.o.folderID <= 0 {
		return owner, recipient, usageErr("--folder-id is required")
	}
	if owner, err = e.user(e.o.owner); err != nil {
		return
	}
	recipient, err = e.user(e.o.user)
	return
}

func shareGrant(e *adminEnv, _ *flag.FlagSet) error {
	mode, err := parseMode(e.o.mode)
	if err != nil {
		return err
	}
	owner, recipient, err := e.shareParties()
	if err != nil {
		return err
	}
	sh, err := e.svc.GrantShare(e.ctx, owner.ID, e.o.folderID, recipient.ID, mode)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "share %d: %s's folder %d is shared with %s (%s)\n", sh.ID, owner.Username, sh.FolderID, recipient.Username, sh.Mode)
	return nil
}

func shareRevoke(e *adminEnv, _ *flag.FlagSet) error {
	owner, recipient, err := e.shareParties()
	if err != nil {
		return err
	}
	if err := e.svc.RevokeShare(e.ctx, owner.ID, e.o.folderID, recipient.ID); err != nil {
		if errors.Is(err, bookmarks.ErrNotFound) {
			return fmt.Errorf("no such share")
		}
		return err
	}
	fmt.Fprintf(e.stdout, "revoked: folder %d is no longer shared with %s\n", e.o.folderID, recipient.Username)
	return nil
}

func shareList(e *adminEnv, _ *flag.FlagSet) error {
	owner, err := e.user(e.o.owner)
	if err != nil {
		return err
	}
	list, err := e.svc.ListShares(e.ctx, owner.ID)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFOLDER\tRECIPIENT\tMODE")
	for _, sh := range list {
		name := fmt.Sprint(sh.RecipientID)
		var n string
		if err := e.db.SQL().QueryRowContext(e.ctx, `SELECT username FROM users WHERE id = ?`, sh.RecipientID).Scan(&n); err == nil {
			name = n
		}
		fmt.Fprintf(tw, "%d\t%d\t%s\t%s\n", sh.ID, sh.FolderID, name, sh.Mode)
	}
	return tw.Flush()
}

func networkBlocks(e *adminEnv, _ *flag.FlagSet) error {
	svc, err := security.New(e.ctx, e.db.SQL(), security.Options{})
	if err != nil {
		return err
	}
	blocks, err := svc.ListBlocks(e.ctx, e.o.history, 500)
	if err != nil {
		return err
	}
	if len(blocks) == 0 {
		fmt.Fprintln(e.stdout, "no blocks")
		return nil
	}
	for _, b := range blocks {
		until := "until lifted"
		if b.ExpiresAt != nil {
			until = "until " + b.ExpiresAt.Format(time.RFC3339)
		}
		state := "active"
		if !b.Active {
			state = "inactive"
		}
		fmt.Fprintf(e.stdout, "%d\t%s\t%s\t%s\t%s\n", b.ID, b.Address, b.Reason, state, until)
	}
	return nil
}

func networkUnblock(e *adminEnv, _ *flag.FlagSet) error {
	if e.o.all == (e.o.id > 0) {
		return usageErr("give exactly one of --id or --all")
	}
	svc, err := security.New(e.ctx, e.db.SQL(), security.Options{})
	if err != nil {
		return err
	}
	if e.o.all {
		n, err := svc.UnblockAll(e.ctx, 0)
		if err != nil {
			return err
		}
		fmt.Fprintf(e.stdout, "lifted %d block(s)\n", n)
		return nil
	}
	b, err := svc.Unblock(e.ctx, 0, e.o.id)
	if errors.Is(err, security.ErrNotFound) {
		return fmt.Errorf("no active block with id %d", e.o.id)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "lifted block %d (%s)\n", b.ID, b.Address)
	return nil
}
