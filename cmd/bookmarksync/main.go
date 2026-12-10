// Command bookmarksync is the BookmarksSync server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/atikansari-ghr/BookmarksSync/internal/alerts"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/auth"
	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/config"
	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/floccus"
	"github.com/atikansari-ghr/BookmarksSync/internal/geoip"
	"github.com/atikansari-ghr/BookmarksSync/internal/health"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/linkcheck"
	"github.com/atikansari-ghr/BookmarksSync/internal/network"
	"github.com/atikansari-ghr/BookmarksSync/internal/notifications"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
	"github.com/atikansari-ghr/BookmarksSync/internal/sharehelper"
	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
	"github.com/atikansari-ghr/BookmarksSync/internal/updates"
	"github.com/atikansari-ghr/BookmarksSync/internal/version"
	"github.com/atikansari-ghr/BookmarksSync/internal/webui"
)

const usage = `usage:
  bookmarksync --version
  bookmarksync --help
  bookmarksync serve [--listen host:port] [--data-dir dir] [--public-url URL]
  bookmarksync healthcheck [--url http://127.0.0.1:8080/readyz]
  bookmarksync share-helper [--queue dir] [--mount-root dir] [--check]   (root host helper for NFS shares)
  bookmarksync backup create --data-dir dir --output archive.zip
  bookmarksync backup verify --file archive.zip
  bookmarksync backup restore --file archive.zip --target-dir new-data-dir
  bookmarksync backup restore-user --file archive.zip --username NAME --data-dir live-data-dir

administration (all take --data-dir dir; run "<command> --help" for details):
  bookmarksync user create --username NAME --password-stdin [--admin]
  bookmarksync user list
  bookmarksync user set-active --username NAME --active=true|false
  bookmarksync credential create --username NAME --mode view|edit [--label TEXT]
                                 [--share-owner OWNER --share-folder FOLDER_ID]
  bookmarksync credential list --username NAME
  bookmarksync credential revoke --id ID
  bookmarksync share grant --owner NAME --folder-id ID --user NAME --mode view|edit
  bookmarksync share revoke --owner NAME --folder-id ID --user NAME
  bookmarksync share list --owner NAME
  bookmarksync network reset-geo
  bookmarksync network validate-geo --file PATH

Passwords are only ever read from standard input (--password-stdin), never from
arguments. A credential's secret is printed once on standard output and cannot be
shown again.
`

const serveUsage = `usage: bookmarksync serve [--listen host:port] [--data-dir dir] [--public-url URL] [--env-file PATH]
              [--disable-public-url] [--disable-oidc-google] [--disable-oidc-authentik]

  --listen      address to listen on (default 127.0.0.1:8080, env BOOKMARKSYNC_LISTEN)
  --data-dir    directory for the database (default ./data, env BOOKMARKSYNC_DATA_DIR)
  --env-file    load protected BOOKMARKSYNC_* settings from a literal KEY=value file
  --public-url  browser origin users reach the server at, e.g. https://bookmarks.example.com
                (env BOOKMARKSYNC_PUBLIC_URL; https required except loopback). Enables
                browser sign-in under /api/v1/auth (password, TOTP, and passkeys when
                the host is a domain name) and the sign-in pages under /auth/;
                unset leaves both disabled.
  --disable-public-url       clear a saved public origin and saved OIDC settings
  --disable-oidc-google       remove the saved Google provider on startup
  --disable-oidc-authentik    remove the saved Authentik provider on startup

OpenID Connect sign-in (requires --public-url; environment variables only, so client
secrets never appear in process listings):
  Google:    BOOKMARKSYNC_OIDC_GOOGLE_CLIENT_ID, BOOKMARKSYNC_OIDC_GOOGLE_CLIENT_SECRET
  Authentik: BOOKMARKSYNC_OIDC_AUTHENTIK_ISSUER, BOOKMARKSYNC_OIDC_AUTHENTIK_CLIENT_ID,
             BOOKMARKSYNC_OIDC_AUTHENTIK_CLIENT_SECRET
Register the exact redirect URI <public-url>/api/v1/auth/oidc/<google|authentik>/callback
with the provider. Users link an identity from their account after reauthenticating;
accounts are never created or matched by email.

With --public-url set, a private instance key (instance.key) is created in the data
directory to encrypt TOTP seeds. Include it in every full backup; without it users
must re-enroll their authenticator apps. Startup fails if it is malformed or not private.

Serves the health endpoints and the floccus-compatible bookmarks API. Put a
TLS-terminating proxy in front of it for anything other than local testing.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "--version", "version":
		fmt.Fprintf(stdout, "bookmarksync %s\n", version.Current())
		return 0
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "serve":
		if err := serve(ctx, args[1:], stderr, getenv); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(stdout, serveUsage)
				return 0
			}
			fmt.Fprintf(stderr, "bookmarksync: %v\n", err)
			return 1
		}
		return 0
	case "user", "credential", "share", "network":
		return admin(ctx, args, stdin, stdout, stderr, getenv)
	case "backup":
		return backupCommand(ctx, args[1:], stdout, stderr)
	case "healthcheck":
		return healthcheckCommand(ctx, args[1:], stderr)
	case "share-helper":
		return shareHelperCommand(ctx, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "bookmarksync: unknown command %q\n%s", args[0], usage)
		return 2
	}
}

func serve(ctx context.Context, args []string, stderr io.Writer, getenv func(string) string) error {
	var envFile string
	args, envFile, err := extractServeEnvironmentFile(args)
	if err != nil {
		return err
	}
	if envFile != "" {
		getenv, err = config.ReadEnvironmentFile(envFile, getenv)
		if err != nil {
			return err
		}
	}
	cfg, err := config.Parse(args, getenv)
	if err != nil {
		return err
	}
	if err := config.SaveRuntime(config.RuntimePath(cfg.DataDir), config.RuntimeConfig{ListenAddr: cfg.ListenAddr, PublicOrigin: cfg.PublicOrigin, OIDCProviders: cfg.OIDCProviders, Notifications: cfg.Notifications}); err != nil {
		return fmt.Errorf("save runtime configuration: %w", err)
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	notificationService := notifications.NewService(config.RuntimePath(cfg.DataDir), cfg.Notifications)

	db, err := database.Open(ctx, cfg.DatabasePath())
	if err != nil {
		return err
	}
	defer db.Close()
	go func() { _ = notificationService.Run(ctx) }()
	// In-app alerts and their email/Telegram copies. Delivery runs after the change that
	// raised an alert is committed; provider outages never fail sign-in or sync.
	alertService, err := alerts.New(db.SQL(), alerts.Options{Logger: log, Sender: notificationService,
		ProviderUnavailable: func(err error) bool { return errors.Is(err, notifications.ErrProviderUnavailable) }})
	if err != nil {
		return err
	}
	alertCtx, stopAlerts := context.WithCancel(context.WithoutCancel(ctx))
	alertsDone := make(chan struct{})
	go func() { defer close(alertsDone); alertService.Run(alertCtx) }()
	defer func() { stopAlerts(); <-alertsDone }() // stops before the database closes
	backupCtx, cancelBackups := context.WithCancel(ctx)
	defer cancelBackups()
	assetMu := &sync.Mutex{}
	rclone := backup.RcloneDriver{BinaryPath: getenv("BOOKMARKSYNC_RCLONE_BINARY"), ConfigPath: getenv("BOOKMARKSYNC_RCLONE_CONFIG")}
	// SMB passwords are sealed with the instance key, which is loaded later;
	// the sealer starts empty and is filled in before the API serves requests.
	shareSealer := &deferredSealer{}
	var shareMounter backup.ShareMounter
	if client := sharehelper.NewClient(getenv("BOOKMARKSYNC_SHARE_HELPER_DIR"), getenv("BOOKMARKSYNC_SHARE_MOUNT_ROOT")); client != nil {
		shareMounter = client
	}
	backupManager, err := backup.NewManager(backup.ManagerOptions{DB: db, DataDir: cfg.DataDir, Build: version.Current(), SnapshotLock: assetMu,
		Sealer: shareSealer, Shares: shareMounter,
		OnRunComplete: func(trigger backup.Trigger, runErr error) {
			category, title, summary := notifications.AlertBackupSuccess, "Backup completed", fmt.Sprintf("A %s backup run completed successfully.", trigger)
			if runErr != nil {
				category, title, summary = notifications.AlertBackupFailure, "Backup failed", fmt.Sprintf("A %s backup run failed. Review the System backups page for details.", trigger)
			}
			notificationService.QueueAdminAlert(category, title, summary)
			alertType := alerts.TypeBackupSuccess
			if runErr != nil {
				alertType = alerts.TypeBackupFailure
			}
			alertTrigger := "scheduled"
			if trigger == backup.TriggerManual {
				alertTrigger = "manual"
			}
			alertService.Queue(alerts.Event{Type: alertType, Params: alerts.Params{Trigger: alertTrigger}})
		},
		Context: backupCtx, Drivers: map[backup.DestinationKind]backup.DestinationDriver{
			backup.DestinationLocal: backup.FilesystemDriver{}, backup.DestinationNFS: backup.FilesystemDriver{}, backup.DestinationRclone: rclone,
			backup.DestinationSMB: backup.SMBDriver{Rclone: rclone, Sealer: shareSealer}, backup.DestinationNFSShare: backup.NFSShareDriver{Mounter: shareMounter},
		}})
	if err != nil {
		return err
	}
	if recovered, err := backupManager.RecoverInterrupted(ctx); err != nil {
		return fmt.Errorf("recover interrupted backups: %w", err)
	} else if recovered > 0 {
		log.Warn("marked interrupted backups as failed", "count", recovered)
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	var idOpts []identity.Option
	var instanceKey []byte
	passkeysEnabled := false
	if cfg.PublicOrigin != "" {
		// The instance key encrypts TOTP seeds. It must be private and is never
		// replaced: a malformed or exposed key stops startup (fail closed). Full
		// backups must include it.
		key, err := identity.LoadOrCreateInstanceKey(cfg.DataDir)
		if err != nil {
			_ = ln.Close()
			return err
		}
		instanceKey = key
		idOpts = append(idOpts, identity.WithInstanceKey(key))
		if box, err := identity.NewSecretBox(key); err == nil {
			shareSealer.set(box)
		}
		if rp, err := identity.NewRelyingParty(cfg.PublicOrigin); err != nil {
			log.Warn("passkeys disabled", "reason", err.Error())
		} else {
			idOpts = append(idOpts, identity.WithRelyingParty(rp))
			passkeysEnabled = true
		}
	}
	ids := identity.New(db.SQL(), idOpts...)
	var geoDB *network.ReloadingCountryDatabase
	var countryLookup network.CountryLookup
	geoPath := cfg.GeoIPDatabasePath()
	if cfg.GeoIPUpdates == config.GeoIPUpdatesApp {
		// Server-managed database, by default in the data directory (not part of
		// backups: it is downloaded or uploaded again after a restore).
		if err := os.MkdirAll(filepath.Dir(geoPath), 0o750); err != nil {
			log.Warn("GeoIP database directory could not be created", "error", err.Error())
		}
	}
	if geoPath == "" {
		log.Warn("GeoIP country database is not configured; all clients outside configured management CIDRs will be denied")
	} else {
		var err error
		geoDB, err = network.NewReloadingCountryDatabase(geoPath)
		countryLookup = geoDB
		defer geoDB.Close()
		if err != nil {
			log.Warn("GeoIP country database unavailable; public traffic denied until a valid database is published", "error", err.Error())
		} else {
			log.Info("GeoIP country database loaded", "build_time", geoDB.BuildTime().UTC().Format(time.RFC3339))
		}
	}
	networkGate := &network.Gate{
		TrustedProxies: cfg.TrustedProxies, ManagementCIDRs: cfg.ManagementCIDRs, Lookup: countryLookup, Logger: log,
	}
	// Versioned administrator access policy. The first revision is seeded from the
	// earlier country settings so an upgrade keeps the effective access unchanged.
	policyStore := network.NewPolicyStore(db.SQL(), func(policyCtx context.Context) (network.Policy, error) {
		settings, err := ids.SystemSettings(policyCtx)
		if err != nil {
			return network.Policy{}, err
		}
		return network.PolicyFromSettings(settings)
	})
	networkGate.LoadAccessPolicy = policyStore.Effective
	// Abuse protection, security audit and traffic aggregates. Blocks apply to every
	// route, including management networks; CLI "network unblock" is the recovery path.
	protection, err := security.New(ctx, db.SQL(), security.Options{Logger: log, Lookup: countryLookup, TrustedProxies: cfg.TrustedProxies,
		OnTrafficFailure: func(error) { alertService.Queue(alerts.Event{Type: alerts.TypeAnalyticsFailure, DedupeKey: "traffic"}) }})
	if err != nil {
		_ = ln.Close()
		return err
	}
	protectionCtx, stopProtection := context.WithCancel(context.WithoutCancel(ctx))
	protectionDone := make(chan struct{})
	go func() { defer close(protectionDone); protection.Run(protectionCtx) }()
	defer func() { stopProtection(); <-protectionDone }() // final flush before the database closes
	policyExpiryDone := make(chan struct{})
	go func() {
		defer close(policyExpiryDone)
		policyStore.RunExpiry(protectionCtx, 5*time.Second, func(r network.Revision) {
			log.Warn("unconfirmed access policy change rolled back", "revision", r.ID)
			if err := protection.Record(protectionCtx, security.Event{Event: "network_policy_rolled_back", Outcome: security.OutcomeFailure, TargetType: "system"}); err != nil {
				log.Error("access policy rollback audit failed", "error", err.Error())
			}
		})
	}()
	defer func() { stopProtection(); <-policyExpiryDone }()
	// Temporary country allowances and expiring IP/CIDR rules: audit and announce each
	// end once. The gate stops applying them at their end time on its own.
	ruleExpiryDone := make(chan struct{})
	go func() {
		defer close(ruleExpiryDone)
		policyStore.RunExpiryChecks(protectionCtx, time.Minute, func(e network.Expiry) error {
			if err := alertService.Emit(protectionCtx, alerts.ExpiryEvent(e.Kind, e.Country, e.CIDR, e.At)); err != nil && !errors.Is(err, alerts.ErrInvalid) {
				return err // retried on the next check
			}
			if err := protection.Record(protectionCtx, security.Event{Event: "network_access_rule_expired", Outcome: security.OutcomeSuccess, TargetType: "system"}); err != nil {
				log.Warn("access rule expiry audit failed", "error", err.Error())
			}
			return nil
		}, func(err error) { log.Warn("access rule expiry check failed", "error", err.Error()) })
	}()
	defer func() { stopProtection(); <-ruleExpiryDone }()
	bm := bookmarks.New(db.SQL())
	adapter := floccus.New(ids, bm, log)
	adapter.SetFailureRecorder(protection)
	register := []func(server.Registrar){adapter.Register}
	if cfg.PublicOrigin != "" {
		userNotificationService := notifications.NewUserService(db.SQL(), notificationService, nil)
		go userNotificationService.Run(ctx)
		var providers []auth.OIDCProvider
		for _, p := range cfg.OIDCProviders {
			providers = append(providers, auth.OIDCProvider{ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: p.ClientSecret})
			log.Info("OpenID Connect provider enabled", "provider", p.ID, "callback", cfg.PublicOrigin+"/api/v1/auth/oidc/"+p.ID+"/callback")
		}
		authH, err := auth.New(auth.Options{Identity: ids, Factors: ids, PublicOrigin: cfg.PublicOrigin, Logger: log, OnSecurityChange: func(userID int64) { alertService.Queue(alerts.Event{Type: alerts.TypeAccountSecurity, UserID: userID}) },
			Logins: protection, OIDC: auth.OIDCOptions{Providers: providers, Store: ids}})
		if err != nil {
			_ = ln.Close()
			return err
		}
		// Link checks resolve stored URLs, so they run only with the browser API that can
		// submit them. Jobs interrupted by a restart are re-queued before the worker starts.
		lc := linkcheck.NewService(db.SQL(), bm, ids, linkcheck.NewChecker(linkcheck.Config{}), linkcheck.WithLogger(log))
		if err := lc.Resume(ctx); err != nil {
			_ = ln.Close()
			return err
		}
		go lc.Run(ctx)
		// Site icons: a separate, disposable cache database and a bounded background
		// queue. A cache that cannot be opened disables icons, never the server.
		var siteIcons api.SiteIcons
		if iconCache, err := siteicons.OpenCache(ctx, siteicons.CachePath(cfg.DataDir)); err != nil {
			log.Warn("site icons disabled: cache unavailable", "error", err.Error())
		} else {
			defer iconCache.Close()
			throttle := siteicons.NewHostThrottle(time.Second)
			iconSvc, err := siteicons.NewService(ctx, iconCache, db.SQL(), siteicons.NewFetcher(siteicons.FetchConfig{Throttle: throttle.Wait}), siteicons.WithLogger(log))
			if err != nil {
				log.Warn("site icons disabled", "error", err.Error())
			} else {
				go iconSvc.Run(ctx)
				siteIcons = iconSvc
			}
		}
		// MaxMind credentials, uploads and the weekly schedule (server-managed mode
		// only; a host-managed database shows status and is changed on the host).
		var geoUpdates api.GeoIPUpdates
		if geoPath != "" {
			var sealer geoip.Sealer
			if box, err := identity.NewSecretBox(instanceKey); err == nil {
				sealer = box
			}
			geoService, err := geoip.New(ctx, geoip.Options{DB: db.SQL(), Mode: geoip.Mode(cfg.GeoIPUpdates), DatabasePath: geoPath, Sealer: sealer, Logger: log,
				Reload: geoDB.Refresh,
				Loaded: func() (string, time.Time, bool) { return geoDB.DatabaseType(), geoDB.BuildTime(), geoDB.Available() },
				OnFinish: func(r geoip.Run) {
					outcome := security.OutcomeSuccess
					event := "geoip_update_succeeded"
					if r.State == "failed" {
						outcome, event = security.OutcomeFailure, "geoip_update_failed"
					}
					if err := protection.Record(context.WithoutCancel(ctx), security.Event{Event: event, Outcome: outcome, ActorID: r.ActorID, TargetType: "system"}); err != nil {
						log.Warn("geoip audit failed", "error", err.Error())
					}
				}})
			if err != nil {
				_ = ln.Close()
				return err
			}
			go geoService.Run(ctx)
			geoUpdates = geoService
		}
		updateCatalog := updates.NewCatalogService(updates.CatalogClient{})
		var updateApply func(context.Context, string) (string, error)
		if hostUpdater := updates.InstalledHostRunner(os.Getenv("BOOKMARKSYNC_UPDATE_SERVICE_USER")); hostUpdater != nil {
			updateApply = hostUpdater.Start
			log.Info("host update approvals enabled")
		}
		apiH, err := api.New(api.Options{Auth: authH, Identity: ids, Bookmarks: bm, LinkChecks: lc, SiteIcons: siteIcons, Backups: backupAPI{manager: backupManager}, Notifications: notificationService, NotificationUsers: userNotificationService, UpdateCatalog: updateCatalog.List, UpdateApply: updateApply, AssetMu: assetMu, Logger: log, Health: health.New(cfg.DataDir), Readiness: db, SyncErrors: adapter.SyncErrors, AssetDir: filepath.Join(cfg.DataDir, "branding"), ProfilePhotoDir: filepath.Join(cfg.DataDir, "profile-photos"), Security: protection, Alerts: alertService, NetworkPolicy: policyStore, NetworkGate: networkGate, GeoIP: geoUpdates,
			System: api.SystemInfo{Version: version.Current().Version, Commit: version.Current().Commit, PublicOrigin: cfg.PublicOrigin,
				PasskeysEnabled: passkeysEnabled, OIDCProviders: configuredOIDCNames(cfg.OIDCProviders),
				GeoIPAvailable: geoDB.Available(), GeoIPBuildTime: geoBuildTime(geoDB), GeoIPStatus: func() (bool, time.Time) { return geoDB.Available(), geoDB.BuildTime() }, GeoIPEdition: geoDB.DatabaseType, TrustedProxyCount: len(cfg.TrustedProxies)}})
		if err != nil {
			_ = ln.Close()
			return err
		}
		ui, err := webui.New(webui.Files())
		if err != nil {
			_ = ln.Close()
			return err
		}
		register = append(register, authH.Register, apiH.Register, ui.Register)
	} else {
		log.Warn("browser sign-in disabled: set " + config.EnvPublicURL + " to enable /api/v1/auth")
	}
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		scheduler := backup.Scheduler{Load: backupManager.LoadSchedule, RunBackup: func(runCtx context.Context, trigger backup.Trigger) error {
			if err := backupManager.Run(runCtx, trigger); err != nil {
				log.Warn("scheduled backup did not complete", "trigger", trigger, "error", err.Error())
				return err
			}
			return nil
		}, Changed: backupManager.ScheduleChanges()}
		if err := scheduler.Run(backupCtx); err != nil && !errors.Is(err, context.Canceled) {
			log.Error("backup scheduler stopped", "error", err.Error())
		}
	}()
	go purgeTrashLoop(ctx, bm, log)
	h := server.NewHandler(server.Options{
		Version:       version.Current(),
		Ready:         db,
		BodyLimit:     api.BodyLimit,
		NetworkAccess: networkGate,
		Protect:       protection.Enforce,
		Observe:       protection.Observe,
		Register: func(r server.Registrar) {
			for _, reg := range register {
				reg(r)
			}
		},
		Logger: log,
	})
	log.Info("listening", "addr", ln.Addr().String(), "version", version.Current().Version)
	serveErr := server.Serve(ctx, ln, h, 15*time.Second)
	cancelBackups()
	<-schedulerDone
	backupManager.Wait()
	if serveErr != nil {
		return serveErr
	}
	log.Info("shut down cleanly")
	return nil
}

func configuredOIDCNames(providers []config.OIDCProvider) []string {
	names := make([]string, 0, len(providers))
	for _, p := range providers {
		names = append(names, p.ID)
	}
	return names
}

func geoBuildTime(db *network.ReloadingCountryDatabase) time.Time {
	if db == nil {
		return time.Time{}
	}
	return db.BuildTime()
}

func purgeTrashLoop(ctx context.Context, bm *bookmarks.Service, log *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	purgeExpiredTrash(ctx, bm, log)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			purgeExpiredTrash(ctx, bm, log)
		}
	}
}

func purgeExpiredTrash(ctx context.Context, bm *bookmarks.Service, log *slog.Logger) {
	count, err := bm.PurgeExpiredTrash(ctx)
	if err != nil {
		log.Error("automatic trash cleanup failed", "error", err)
	} else if count > 0 {
		log.Info("expired trash purged", "owners", count)
	}
}
