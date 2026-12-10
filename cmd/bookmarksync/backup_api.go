package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/backup"
)

type backupAPI struct{ manager *backup.Manager }

func (b backupAPI) Snapshot(ctx context.Context) (api.BackupSnapshot, error) {
	snapshot, err := b.manager.Snapshot(ctx)
	if err != nil {
		return api.BackupSnapshot{}, err
	}
	out := api.BackupSnapshot{Schedule: apiSchedule(snapshot.Schedule), Destinations: make([]api.BackupDestination, 0, len(snapshot.Destinations)), Runs: make([]api.BackupRun, 0, len(snapshot.Runs)), Running: snapshot.Running,
		ShareHelper: b.manager.ShareHelperAvailable(), NFSOptions: backup.NFSOptionChoices()}
	for _, value := range snapshot.Destinations {
		dest := apiDestination(value)
		if value.Kind == backup.DestinationNFSShare {
			if status, err := b.manager.ShareStatus(ctx, value.ID); err == nil {
				dest.Mount = apiShareStatus(status)
			}
		}
		out.Destinations = append(out.Destinations, dest)
	}
	for _, value := range snapshot.Runs {
		out.Runs = append(out.Runs, apiRun(value))
	}
	return out, nil
}

func (b backupAPI) UpdateSchedule(ctx context.Context, value api.BackupSchedule) error {
	err := b.manager.UpdateSchedule(ctx, backup.Schedule{WeeklyEnabled: value.WeeklyEnabled, MonthlyEnabled: value.MonthlyEnabled,
		Timezone: value.Timezone, WeeklyDay: time.Weekday(value.WeeklyDay), WeeklyHour: value.WeeklyHour, WeeklyMinute: value.WeeklyMinute,
		MonthlyDay: value.MonthlyDay, MonthlyHour: value.MonthlyHour, MonthlyMinute: value.MonthlyMinute,
		WeeklyRetention: value.WeeklyRetention, MonthlyRetention: value.MonthlyRetention})
	if errors.Is(err, backup.ErrInvalidSchedule) {
		return api.ErrBackupInvalidSchedule
	}
	return err
}

func (b backupAPI) SaveDestination(ctx context.Context, value api.BackupDestination) (api.BackupDestination, error) {
	saved, err := b.manager.SaveDestination(ctx, backupDestination(value))
	if err != nil {
		return api.BackupDestination{}, mapBackupDestinationError(err)
	}
	return apiDestination(saved), nil
}

func (b backupAPI) DeleteDestination(ctx context.Context, id string) error {
	err := b.manager.DeleteDestination(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ErrBackupDestinationNotFound
	}
	return err
}

func (b backupAPI) ExportDestinationRecoveryKey(ctx context.Context, id string) (string, error) {
	key, err := b.manager.ExportDestinationRecoveryKey(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", api.ErrBackupDestinationNotFound
	}
	return key, err
}

func mapBackupDestinationError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return api.ErrBackupDestinationNotFound
	case errors.Is(err, backup.ErrInvalidDestination):
		return api.ErrBackupInvalidDestination
	case errors.Is(err, backup.ErrDestinationConflict):
		return api.ErrBackupDestinationConflict
	default:
		return err
	}
}

func (b backupAPI) TestDestination(ctx context.Context, value api.BackupDestination) error {
	err := b.manager.TestDestination(ctx, backupDestination(value))
	if errors.Is(err, backup.ErrShareHelperUnavailable) {
		return api.ErrBackupShareHelperMissing
	}
	return err
}

func (b backupAPI) ShareStatus(ctx context.Context, id string) (api.BackupShareStatus, error) {
	status, err := b.manager.ShareStatus(ctx, id)
	return derefShareStatus(status), mapShareError(err)
}

func (b backupAPI) MountShare(ctx context.Context, id string) (api.BackupShareStatus, error) {
	status, err := b.manager.MountShare(ctx, id)
	return derefShareStatus(status), mapShareError(err)
}

func (b backupAPI) UnmountShare(ctx context.Context, id string) (api.BackupShareStatus, error) {
	status, err := b.manager.UnmountShare(ctx, id)
	return derefShareStatus(status), mapShareError(err)
}

func mapShareError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return api.ErrBackupDestinationNotFound
	case errors.Is(err, backup.ErrInvalidDestination):
		return api.ErrBackupNotShare
	case errors.Is(err, backup.ErrShareHelperUnavailable):
		return api.ErrBackupShareHelperMissing
	case errors.Is(err, backup.ErrAlreadyRunning):
		return api.ErrBackupAlreadyRunning
	default:
		return err
	}
}

func derefShareStatus(status backup.ShareStatus) api.BackupShareStatus {
	return *apiShareStatus(status)
}

func apiShareStatus(status backup.ShareStatus) *api.BackupShareStatus {
	return &api.BackupShareStatus{State: string(status.State), Error: status.Error, UpdatedAt: status.UpdatedAt}
}

func backupDestination(value api.BackupDestination) backup.Destination {
	out := backup.Destination{ID: value.ID, Label: value.Label, Kind: backup.DestinationKind(value.Kind), Reference: value.Reference, Enabled: value.Enabled, Encrypted: value.Encrypted}
	if value.Share != nil {
		s := value.Share
		out.Share = &backup.ShareSettings{Host: s.Host, Port: s.Port, Share: s.Share, Export: s.Export, Folder: s.Folder, Username: s.Username,
			Domain: s.Domain, Password: s.Password, NFSVersion: s.NFSVersion, Options: append([]string(nil), s.Options...)}
	}
	return out
}

func (b backupAPI) StartManual() (string, error) {
	batch, err := b.manager.StartManual()
	switch {
	case errors.Is(err, backup.ErrAlreadyRunning):
		return "", api.ErrBackupAlreadyRunning
	case errors.Is(err, backup.ErrNoDestinations):
		return "", api.ErrBackupNoDestinations
	default:
		return batch, err
	}
}

func apiSchedule(value backup.Schedule) api.BackupSchedule {
	return api.BackupSchedule{WeeklyEnabled: value.WeeklyEnabled, MonthlyEnabled: value.MonthlyEnabled, Timezone: value.Timezone,
		WeeklyDay: int(value.WeeklyDay), WeeklyHour: value.WeeklyHour, WeeklyMinute: value.WeeklyMinute, MonthlyDay: value.MonthlyDay,
		MonthlyHour: value.MonthlyHour, MonthlyMinute: value.MonthlyMinute, WeeklyRetention: value.WeeklyRetention, MonthlyRetention: value.MonthlyRetention}
}

func apiDestination(value backup.Destination) api.BackupDestination {
	value = value.Public()
	out := api.BackupDestination{ID: value.ID, Label: value.Label, Kind: string(value.Kind), Reference: value.Reference, Enabled: value.Enabled,
		Encrypted: value.Encrypted, RecoveryKeyAvailable: value.RecoveryKeyAvailable}
	if s := value.Share; s != nil {
		out.Share = &api.BackupShare{Host: s.Host, Port: s.Port, Share: s.Share, Export: s.Export, Folder: s.Folder, Username: s.Username,
			Domain: s.Domain, HasPassword: s.HasPassword, NFSVersion: s.NFSVersion, Options: append([]string(nil), s.Options...)}
	}
	return out
}

func apiRun(value backup.Run) api.BackupRun {
	return api.BackupRun{ID: value.ID, BatchID: value.BatchID, Trigger: string(value.Trigger), DestinationID: value.DestinationID,
		DestinationLabel: value.DestinationLabel, ArchiveName: value.ArchiveName, State: string(value.State), SizeBytes: value.SizeBytes,
		ErrorCode: value.ErrorCode, StartedAt: value.StartedAt, FinishedAt: value.FinishedAt}
}
