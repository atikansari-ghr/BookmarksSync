package geoip

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Mode says who owns the database file.
type Mode string

const (
	// ModeApp: BookmarksSync downloads, accepts uploads and schedules updates itself.
	ModeApp Mode = "app"
	// ModeHost: the host (Debian timer or Docker updater profile) owns credentials,
	// schedule and file; the admin UI shows status only.
	ModeHost Mode = "host"
)

const (
	DefaultTimeZone = "Asia/Riyadh"
	DefaultWeekday  = time.Wednesday
	DefaultMinute   = 3 * 60
	keyBinding      = "bookmarksync/geoip/license-key/v1"
	keptRuns        = 50
)

var (
	accountIDPattern  = regexp.MustCompile(`^[0-9]{1,12}$`)
	licenseKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]{16,128}$`)
	clockPattern      = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
)

// Sealer encrypts the license key (identity.SecretBox under the instance key).
type Sealer interface {
	Seal(plain []byte, binding string) ([]byte, error)
	Open(sealed []byte, binding string) ([]byte, error)
}

// Fetcher abstracts MaxMind downloads for tests.
type Fetcher interface {
	LatestBuild(ctx context.Context, creds Credentials, edition string) (time.Time, error)
	Fetch(ctx context.Context, creds Credentials, edition, stageDir string, dst io.Writer) error
}

type Options struct {
	DB           *sql.DB
	Mode         Mode
	DatabasePath string
	Sealer       Sealer
	Fetcher      Fetcher
	// Reload makes the running gate pick up a newly published file at once.
	Reload func() error
	// Loaded reports the edition and build time of the database the gate is using.
	Loaded func() (edition string, build time.Time, ok bool)
	// OnFinish is told about every finished run (for the audit log and alerts).
	OnFinish func(Run)
	Now      func() time.Time
	Logger   *slog.Logger
}

// Settings are the stored, non-secret configuration plus whether a key is saved.
type Settings struct {
	AccountID       string    `json:"accountId"`
	LicenseKeySaved bool      `json:"licenseKeySaved"`
	Edition         string    `json:"edition"`
	ScheduleEnabled bool      `json:"scheduleEnabled"`
	Weekday         int       `json:"weekday"`
	Time            string    `json:"time"`
	TimeZone        string    `json:"timeZone"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// SettingsUpdate changes only the fields that are set. LicenseKey: nil or "" keeps
// the saved key, a value replaces it; ClearLicenseKey removes it.
type SettingsUpdate struct {
	AccountID       *string `json:"accountId"`
	LicenseKey      *string `json:"licenseKey"`
	ClearLicenseKey bool    `json:"clearLicenseKey"`
	Edition         *string `json:"edition"`
	ScheduleEnabled *bool   `json:"scheduleEnabled"`
	Weekday         *int    `json:"weekday"`
	Time            *string `json:"time"`
	TimeZone        *string `json:"timeZone"`
}

// Run is one update attempt.
type Run struct {
	ID         int64      `json:"id"`
	Trigger    string     `json:"trigger"`
	State      string     `json:"state"`
	ErrorCode  string     `json:"errorCode,omitempty"`
	Edition    string     `json:"edition,omitempty"`
	BuildTime  *time.Time `json:"buildTime,omitempty"`
	ActorID    int64      `json:"actorId,omitempty"`
	QueuedAt   time.Time  `json:"queuedAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Status is everything the admin page shows.
type Status struct {
	Mode          Mode       `json:"mode"`
	Writable      bool       `json:"writable"`
	CanStoreKey   bool       `json:"canStoreKey"`
	Settings      Settings   `json:"settings"`
	Active        *Run       `json:"active"`
	LastSuccess   *Run       `json:"lastSuccess"`
	Runs          []Run      `json:"runs"`
	NextScheduled *time.Time `json:"nextScheduled"`
}

type Service struct {
	o      Options
	runMu  sync.Mutex // serializes downloads and uploads
	wake   chan struct{}
	stored storedSettings
}

type storedSettings struct {
	Settings
	sealed      []byte
	minute      int
	remoteBuild time.Time
}

// New opens the service and marks attempts left queued or running by a previous
// process as interrupted.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.DB == nil || o.DatabasePath == "" {
		return nil, errors.New("geoip: database and file path are required")
	}
	if o.Mode != ModeApp && o.Mode != ModeHost {
		return nil, errors.New("geoip: mode must be app or host")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Fetcher == nil {
		o.Fetcher = NewDownloader()
	}
	s := &Service{o: o, wake: make(chan struct{}, 1)}
	if _, err := o.DB.ExecContext(ctx, `UPDATE geoip_update_runs SET state='failed', error_code=?, finished_at=? WHERE state IN ('queued','running')`, ErrInterrupted.Code, s.ms()); err != nil {
		return nil, fmt.Errorf("geoip: recover runs: %w", err)
	}
	return s, nil
}

func (s *Service) ms() int64 { return s.o.Now().UnixMilli() }

func (s *Service) Mode() Mode { return s.o.Mode }

func (s *Service) load(ctx context.Context) (storedSettings, error) {
	var st storedSettings
	var enabled int
	var remote sql.NullInt64
	var updated int64
	err := s.o.DB.QueryRowContext(ctx, `SELECT account_id,license_key,edition,schedule_enabled,schedule_weekday,schedule_minute,time_zone,remote_build,updated_at FROM geoip_settings WHERE id=1`).
		Scan(&st.AccountID, &st.sealed, &st.Edition, &enabled, &st.Weekday, &st.minute, &st.TimeZone, &remote, &updated)
	if err != nil {
		return st, err
	}
	st.LicenseKeySaved = len(st.sealed) > 0
	st.ScheduleEnabled = enabled == 1
	st.Time = fmt.Sprintf("%02d:%02d", st.minute/60, st.minute%60)
	if remote.Valid {
		st.remoteBuild = time.UnixMilli(remote.Int64).UTC()
	}
	if updated > 0 {
		st.UpdatedAt = time.UnixMilli(updated).UTC()
	}
	return st, nil
}

// Settings returns the stored settings without the key.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st, err := s.load(ctx)
	return st.Settings, err
}

func invalid(msg string) error { return &Error{Code: ErrInvalidSettings.Code, Message: msg} }

// UpdateSettings validates and saves a change. The license key is encrypted before
// it is stored and is never returned.
func (s *Service) UpdateSettings(ctx context.Context, actor int64, in SettingsUpdate) (Settings, error) {
	if s.o.Mode != ModeApp {
		return Settings{}, ErrHostManaged
	}
	st, err := s.load(ctx)
	if err != nil {
		return Settings{}, err
	}
	if in.AccountID != nil {
		v := strings.TrimSpace(*in.AccountID)
		if v != "" && !accountIDPattern.MatchString(v) {
			return Settings{}, invalid("the account ID must be the number shown in your MaxMind account")
		}
		st.AccountID = v
	}
	sealed := st.sealed
	if in.ClearLicenseKey {
		if in.LicenseKey != nil && *in.LicenseKey != "" {
			return Settings{}, invalid("either replace or clear the license key, not both")
		}
		sealed = nil
	} else if in.LicenseKey != nil && *in.LicenseKey != "" {
		key := *in.LicenseKey
		if !licenseKeyPattern.MatchString(key) {
			return Settings{}, invalid("the license key must be 16 to 128 letters, digits or underscores")
		}
		if s.o.Sealer == nil {
			return Settings{}, ErrNoEncryption
		}
		if sealed, err = s.o.Sealer.Seal([]byte(key), keyBinding); err != nil {
			return Settings{}, ErrNoEncryption
		}
	}
	remote := sql.NullInt64{Int64: st.remoteBuild.UnixMilli(), Valid: !st.remoteBuild.IsZero()}
	if in.Edition != nil {
		if !validEdition(*in.Edition) {
			return Settings{}, invalid("edition must be GeoLite2-Country or GeoIP2-Country")
		}
		if *in.Edition != st.Edition {
			remote = sql.NullInt64{}
		}
		st.Edition = *in.Edition
	}
	if in.ScheduleEnabled != nil {
		st.ScheduleEnabled = *in.ScheduleEnabled
	}
	if in.Weekday != nil {
		if *in.Weekday < 0 || *in.Weekday > 6 {
			return Settings{}, invalid("weekday must be 0 (Sunday) to 6 (Saturday)")
		}
		st.Weekday = *in.Weekday
	}
	if in.Time != nil {
		m := clockPattern.FindStringSubmatch(strings.TrimSpace(*in.Time))
		if m == nil {
			return Settings{}, invalid("time must look like 03:00")
		}
		st.minute = (int(m[1][0]-'0')*10+int(m[1][1]-'0'))*60 + int(m[2][0]-'0')*10 + int(m[2][1]-'0')
	}
	if in.TimeZone != nil {
		tz := strings.TrimSpace(*in.TimeZone)
		if tz == "" || len(tz) > 64 {
			return Settings{}, invalid("unknown time zone")
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return Settings{}, invalid("unknown time zone")
		}
		st.TimeZone = tz
	}
	enabled := 0
	if st.ScheduleEnabled {
		enabled = 1
	}
	var by any
	if actor > 0 {
		by = actor
	}
	if _, err := s.o.DB.ExecContext(ctx, `UPDATE geoip_settings SET account_id=?,license_key=?,edition=?,schedule_enabled=?,schedule_weekday=?,schedule_minute=?,time_zone=?,remote_build=?,updated_at=?,updated_by=? WHERE id=1`,
		st.AccountID, sealed, st.Edition, enabled, st.Weekday, st.minute, st.TimeZone, remote, s.ms(), by); err != nil {
		return Settings{}, err
	}
	s.signal()
	return s.Settings(ctx)
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) credentials(st storedSettings) (Credentials, error) {
	if st.AccountID == "" || len(st.sealed) == 0 {
		return Credentials{}, ErrCredentialsMissing
	}
	if s.o.Sealer == nil {
		return Credentials{}, ErrNoEncryption
	}
	key, err := s.o.Sealer.Open(st.sealed, keyBinding)
	if err != nil {
		return Credentials{}, ErrNoEncryption
	}
	return Credentials{AccountID: st.AccountID, LicenseKey: string(key)}, nil
}

// NextRun is the next scheduled time strictly after now, or zero when the schedule
// is off.
func NextRun(st Settings, now time.Time) time.Time {
	if !st.ScheduleEnabled {
		return time.Time{}
	}
	loc, err := time.LoadLocation(st.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	var h, m int
	if _, err := fmt.Sscanf(st.Time, "%d:%d", &h, &m); err != nil {
		return time.Time{}
	}
	local := now.In(loc)
	for i := 0; i <= 7; i++ {
		d := local.AddDate(0, 0, i)
		at := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc)
		if int(at.Weekday()) == st.Weekday && at.After(now) {
			return at.UTC()
		}
	}
	return time.Time{}
}

// Status reports the configuration, active and recent runs and the next schedule.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	out := Status{Mode: s.o.Mode, Settings: st.Settings, CanStoreKey: s.o.Sealer != nil, Runs: []Run{}}
	if s.o.Mode == ModeApp {
		out.Writable = DirectoryWritable(s.o.DatabasePath)
		if next := NextRun(st.Settings, s.o.Now()); !next.IsZero() && st.LicenseKeySaved && st.AccountID != "" {
			out.NextScheduled = &next
		}
	}
	runs, err := s.runs(ctx, `ORDER BY id DESC LIMIT 10`)
	if err != nil {
		return Status{}, err
	}
	out.Runs = runs
	for i := range runs {
		if runs[i].State == "queued" || runs[i].State == "running" {
			out.Active = &runs[i]
			break
		}
	}
	if last, err := s.runs(ctx, `WHERE state IN ('succeeded','unchanged') ORDER BY id DESC LIMIT 1`); err == nil && len(last) == 1 {
		out.LastSuccess = &last[0]
	}
	return out, nil
}

func (s *Service) runs(ctx context.Context, tail string) ([]Run, error) {
	rows, err := s.o.DB.QueryContext(ctx, `SELECT id,trigger,state,error_code,edition,build_time,COALESCE(actor_id,0),queued_at,started_at,finished_at FROM geoip_update_runs `+tail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var build, started, finished sql.NullInt64
		var queued int64
		if err := rows.Scan(&r.ID, &r.Trigger, &r.State, &r.ErrorCode, &r.Edition, &build, &r.ActorID, &queued, &started, &finished); err != nil {
			return nil, err
		}
		r.QueuedAt = time.UnixMilli(queued).UTC()
		r.BuildTime, r.StartedAt, r.FinishedAt = msPtr(build), msPtr(started), msPtr(finished)
		out = append(out, r)
	}
	return out, rows.Err()
}

func msPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func (s *Service) insertRun(ctx context.Context, trigger, state string, actor int64) (int64, error) {
	var by any
	if actor > 0 {
		by = actor
	}
	now := s.ms()
	var started any
	if state == "running" {
		started = now
	}
	res, err := s.o.DB.ExecContext(ctx, `INSERT INTO geoip_update_runs(trigger,state,actor_id,queued_at,started_at) VALUES (?,?,?,?,?)`, trigger, state, by, now, started)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrBusy
		}
		return 0, err
	}
	return res.LastInsertId()
}

// RequestUpdate queues a manual download. The worker started by Run performs it.
func (s *Service) RequestUpdate(ctx context.Context, actor int64) (Run, error) {
	if s.o.Mode != ModeApp {
		return Run{}, ErrHostManaged
	}
	st, err := s.load(ctx)
	if err != nil {
		return Run{}, err
	}
	if _, err := s.credentials(st); err != nil {
		return Run{}, err
	}
	id, err := s.insertRun(ctx, "manual", "queued", actor)
	if err != nil {
		return Run{}, err
	}
	s.signal()
	return s.run(ctx, id)
}

func (s *Service) run(ctx context.Context, id int64) (Run, error) {
	r, err := s.runs(ctx, `WHERE id=`+fmt.Sprint(id))
	if err != nil || len(r) != 1 {
		return Run{}, errors.Join(err, errors.New("geoip: run not found"))
	}
	return r[0], nil
}

// Upload validates and installs an administrator-supplied MMDB file synchronously.
func (s *Service) Upload(ctx context.Context, actor int64, src io.Reader) (Run, error) {
	if s.o.Mode != ModeApp {
		return Run{}, ErrHostManaged
	}
	if !s.runMu.TryLock() {
		return Run{}, ErrBusy
	}
	defer s.runMu.Unlock()
	st, err := s.load(ctx)
	if err != nil {
		return Run{}, err
	}
	id, err := s.insertRun(ctx, "upload", "running", actor)
	if err != nil {
		return Run{}, err
	}
	inst, err := Install(src, s.o.DatabasePath, "")
	if err == nil && inst.Edition != st.Edition {
		// An upload may switch between GeoLite2 and GeoIP2; future downloads follow it.
		if _, uerr := s.o.DB.ExecContext(ctx, `UPDATE geoip_settings SET edition=?, remote_build=NULL WHERE id=1`, inst.Edition); uerr != nil {
			s.o.Logger.Warn("geoip edition update failed", "error", uerr.Error())
		}
	}
	s.finish(ctx, id, inst, err)
	return s.run(ctx, id)
}

// finish records the outcome, reloads the gate's reader and notifies OnFinish.
func (s *Service) finish(ctx context.Context, id int64, inst Installed, runErr error) {
	ctx = context.WithoutCancel(ctx)
	state, code := "succeeded", ""
	switch {
	case runErr != nil:
		state, code = "failed", Code(runErr)
	case !inst.Changed:
		state = "unchanged"
	}
	if runErr == nil && inst.Changed && s.o.Reload != nil {
		if err := s.o.Reload(); err != nil {
			s.o.Logger.Warn("geoip reload after install failed", "error", err.Error())
		}
	}
	var build any
	if !inst.BuildTime.IsZero() {
		build = inst.BuildTime.UnixMilli()
	}
	if _, err := s.o.DB.ExecContext(ctx, `UPDATE geoip_update_runs SET state=?, error_code=?, edition=?, build_time=?, finished_at=? WHERE id=?`, state, code, inst.Edition, build, s.ms(), id); err != nil {
		s.o.Logger.Error("geoip run record failed", "error", err.Error())
	}
	_, _ = s.o.DB.ExecContext(ctx, `DELETE FROM geoip_update_runs WHERE id <= (SELECT id FROM geoip_update_runs ORDER BY id DESC LIMIT 1 OFFSET ?) AND state NOT IN ('queued','running')`, keptRuns)
	if runErr != nil {
		s.o.Logger.Warn("GeoIP database update failed; the previous database is still in use", "code", code)
	} else {
		s.o.Logger.Info("GeoIP database update finished", "state", state, "edition", inst.Edition, "build_time", inst.BuildTime.Format(time.RFC3339))
	}
	if s.o.OnFinish != nil {
		if r, err := s.run(ctx, id); err == nil {
			s.o.OnFinish(r)
		}
	}
}

// Run is the worker and weekly scheduler. It returns when ctx ends. In host mode it
// does nothing, so a host timer and this scheduler never both run.
func (s *Service) Run(ctx context.Context) {
	if s.o.Mode != ModeApp {
		return
	}
	for {
		s.drainQueue(ctx)
		wait := time.Hour
		next := time.Time{}
		if st, err := s.load(ctx); err == nil {
			next = NextRun(st.Settings, s.o.Now())
			if !next.IsZero() {
				wait = min(next.Sub(s.o.Now()), time.Hour)
			}
		}
		timer := time.NewTimer(max(wait, time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
			if !next.IsZero() && !s.o.Now().Before(next) {
				s.scheduled(ctx)
			}
		}
	}
}

func (s *Service) scheduled(ctx context.Context) {
	st, err := s.load(ctx)
	if err != nil || !st.ScheduleEnabled {
		return
	}
	if _, err := s.credentials(st); err != nil {
		return // nothing configured yet: a schedule without credentials is idle
	}
	if _, err := s.insertRun(ctx, "scheduled", "queued", 0); err != nil {
		if !errors.Is(err, ErrBusy) {
			s.o.Logger.Warn("geoip scheduled run not queued", "error", err.Error())
		}
		return
	}
	s.drainQueue(ctx)
}

func (s *Service) drainQueue(ctx context.Context) {
	for ctx.Err() == nil {
		queued, err := s.runs(ctx, `WHERE state='queued' ORDER BY id LIMIT 1`)
		if err != nil || len(queued) == 0 {
			return
		}
		s.execute(ctx, queued[0].ID)
	}
}

func (s *Service) execute(ctx context.Context, id int64) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if _, err := s.o.DB.ExecContext(ctx, `UPDATE geoip_update_runs SET state='running', started_at=? WHERE id=? AND state='queued'`, s.ms(), id); err != nil {
		return
	}
	inst, err := s.download(ctx)
	s.finish(ctx, id, inst, err)
}

func (s *Service) download(ctx context.Context) (Installed, error) {
	st, err := s.load(ctx)
	if err != nil {
		return Installed{}, ErrInstallFailed
	}
	creds, err := s.credentials(st)
	if err != nil {
		return Installed{}, err
	}
	if !DirectoryWritable(s.o.DatabasePath) {
		return Installed{}, ErrNotWritable
	}
	// Skip the download (and MaxMind's daily limit) when the remote build is the one
	// already installed and loaded.
	latest, err := s.o.Fetcher.LatestBuild(ctx, creds, st.Edition)
	if err != nil {
		return Installed{}, err
	}
	if s.o.Loaded != nil && !latest.IsZero() && latest.Equal(st.remoteBuild) {
		if edition, build, ok := s.o.Loaded(); ok && edition == st.Edition {
			return Installed{Edition: edition, BuildTime: build}, nil
		}
	}
	dir := filepath.Dir(s.o.DatabasePath)
	extracted, err := os.CreateTemp(dir, ".extract-*.mmdb")
	if err != nil {
		return Installed{}, ErrNotWritable
	}
	defer func() { _ = extracted.Close(); _ = os.Remove(extracted.Name()) }()
	if err := s.o.Fetcher.Fetch(ctx, creds, st.Edition, dir, extracted); err != nil {
		return Installed{}, err
	}
	if _, err := extracted.Seek(0, io.SeekStart); err != nil {
		return Installed{}, ErrInstallFailed
	}
	inst, err := Install(extracted, s.o.DatabasePath, st.Edition)
	if err != nil {
		return Installed{}, err
	}
	if !latest.IsZero() {
		_, _ = s.o.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE geoip_settings SET remote_build=? WHERE id=1`, latest.UnixMilli())
	}
	return inst, nil
}
