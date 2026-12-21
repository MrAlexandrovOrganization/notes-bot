package notifications

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_reminder_schedules.sql
var reminderSchedulesMigration string

//go:embed migrations/002_calendar.sql
var calendarMigration string

//go:embed migrations/003_calendar_activity.sql
var calendarActivityMigration string

//go:embed migrations/004_calendar_scheduled_at.sql
var calendarScheduledAtMigration string

const reminderSchedulesVersion = 4

const reminderScheduleMigrationApplied = `
SELECT EXISTS (SELECT FROM reminder_schedule_schema WHERE version = $1)
`

// MigrateReminderSchedules installs the schema for idempotent scheduling.
func MigrateReminderSchedules(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('notes-bot:reminder-schedules'))`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS reminder_schedule_schema (
			version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
			return err
		}
		for i, migration := range []string{reminderSchedulesMigration, calendarMigration, calendarActivityMigration, calendarScheduledAtMigration} {
			version := i + 1
			var applied bool
			if err := tx.QueryRow(ctx, reminderScheduleMigrationApplied, version).Scan(&applied); err != nil {
				return err
			}
			if applied {
				continue
			}
			if version == 1 {
				if _, err := tx.Exec(ctx, createTableSQL); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, migrateSQL); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, migration); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO reminder_schedule_schema (version) VALUES ($1)`, version); err != nil {
				return err
			}
		}
		return nil
	})
}

func CheckReminderSchedules(ctx context.Context, pool *pgxpool.Pool) error {
	var applied bool
	if err := pool.QueryRow(ctx, reminderScheduleMigrationApplied, reminderSchedulesVersion).Scan(&applied); err != nil || !applied {
		return fmt.Errorf("run make migrate-reminder-schedules before starting notifications")
	}
	return nil
}
