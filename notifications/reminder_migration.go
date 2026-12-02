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

const reminderSchedulesVersion = 1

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
		var applied bool
		if err := tx.QueryRow(ctx, reminderScheduleMigrationApplied, reminderSchedulesVersion).Scan(&applied); err != nil || applied {
			return err
		}
		if _, err := tx.Exec(ctx, createTableSQL); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, migrateSQL); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, reminderSchedulesMigration); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO reminder_schedule_schema (version) VALUES ($1)`, reminderSchedulesVersion)
		return err
	})
}

func CheckReminderSchedules(ctx context.Context, pool *pgxpool.Pool) error {
	var applied bool
	if err := pool.QueryRow(ctx, reminderScheduleMigrationApplied, reminderSchedulesVersion).Scan(&applied); err != nil || !applied {
		return fmt.Errorf("run make migrate-reminder-schedules before starting notifications")
	}
	return nil
}
