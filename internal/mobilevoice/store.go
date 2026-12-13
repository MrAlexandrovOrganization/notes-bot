// Package mobilevoice manages durable audio submissions from Notes clients.
package mobilevoice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	notespb "notes-bot/proto/notes"
)

//go:embed sql/*.sql migrations/*.sql
var sqlFiles embed.FS

const MaxAudioBytes = 16 << 20

const (
	Queued       = "queued"
	Transcribing = "transcribing"
	Saved        = "saved"
	Failed       = "failed"
)

var (
	ErrNotFound     = errors.New("mobile voice job not found")
	ErrConflict     = errors.New("mobile voice job does not match upload")
	ErrQueueFull    = errors.New("mobile voice queue is full")
	ErrAudioMissing = errors.New("voice recording is unavailable for retry")
	errLeaseLost    = errors.New("mobile voice lease lost")
)

type Status struct {
	ID    string `json:"id"`
	State string `json:"status"`
	Error string `json:"error,omitempty"`
}

type Upload struct {
	ID    string
	Date  string
	Path  string
	Audio []byte
}

type Job struct {
	Status
	UploadDate      string
	UploadPath      string
	Audio           []byte
	RemoteID        string
	Transcript      string
	ResultReady     bool
	RecordedAt      time.Time
	Archived        bool
	RetryGeneration int64
	Lease           string
	web             bool
}

type Store struct {
	Pool *pgxpool.Pool
	web  bool
}

// NewWebStore uses a separate queue so legacy mobile workers cannot claim
// browser recordings. Both queues deliver through the same Worker.
func NewWebStore(pool *pgxpool.Pool) *Store {
	return &Store{Pool: pool, web: true}
}

func sql(name string) string {
	b, err := sqlFiles.ReadFile(name + ".sql")
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (s *Store) jobSQL(name string) string {
	table := "mobile_voice_jobs"
	if s.web {
		table = "web_voice_jobs"
	}
	return strings.ReplaceAll(sql("sql/"+name), "{{jobs}}", pgx.Identifier{table}.Sanitize())
}

func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, sql("sql/migration_lock")); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, sql("sql/migrate")); err != nil {
		return err
	}
	var version int
	if err := tx.QueryRow(ctx, sql("sql/migration_version")).Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if _, err := tx.Exec(ctx, sql("migrations/001")); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sql("sql/migration_record")); err != nil {
			return err
		}
	case 1:
	default:
		return errors.New("unsupported mobile voice schema version")
	}
	// Keep the version used by older mobile binaries at 1; they check it
	// exactly, including on restart during a rolling deployment.
	var webVersion int
	if err := tx.QueryRow(ctx, sql("sql/web_migration_version")).Scan(&webVersion); err != nil {
		return err
	}
	switch webVersion {
	case 0:
		if _, err := tx.Exec(ctx, sql("migrations/002")); err != nil {
			return err
		}
	case 2:
	default:
		return errors.New("unsupported web voice schema version")
	}
	var orderVersion int
	if err := tx.QueryRow(ctx, sql("sql/order_migration_version")).Scan(&orderVersion); err != nil {
		return err
	}
	switch orderVersion {
	case 0:
		if _, err := tx.Exec(ctx, sql("migrations/003")); err != nil {
			return err
		}
	case 3:
	default:
		return errors.New("unsupported voice delivery order schema version")
	}
	// Keep the order version separate so older workers can still start
	// against this additive migration during rollout or rollback.
	var archiveVersion int
	if err := tx.QueryRow(ctx, sql("sql/archive_migration_version")).Scan(&archiveVersion); err != nil {
		return err
	}
	switch archiveVersion {
	case 0:
		if _, err := tx.Exec(ctx, sql("migrations/004")); err != nil {
			return err
		}
	case 4:
	default:
		return errors.New("unsupported voice archive schema version")
	}
	var retryVersion int
	if err := tx.QueryRow(ctx, sql("sql/retry_migration_version")).Scan(&retryVersion); err != nil {
		return err
	}
	switch retryVersion {
	case 0:
		if _, err := tx.Exec(ctx, sql("migrations/005")); err != nil {
			return err
		}
	case 5:
	default:
		return errors.New("unsupported voice retry schema version")
	}
	return tx.Commit(ctx)
}

func (s *Store) CheckSchema(ctx context.Context) error {
	var retryVersion int
	if s.Pool.QueryRow(ctx, sql("sql/retry_migration_version")).Scan(&retryVersion) != nil || retryVersion != 5 {
		return errors.New("voice retry schema unavailable; run make migrate-voice")
	}
	var orderVersion int
	if s.Pool.QueryRow(ctx, sql("sql/order_migration_version")).Scan(&orderVersion) != nil || orderVersion != 3 {
		return errors.New("voice delivery order schema unavailable; run make migrate-voice")
	}
	var archiveVersion int
	if s.Pool.QueryRow(ctx, sql("sql/archive_migration_version")).Scan(&archiveVersion) != nil || archiveVersion != 4 {
		return errors.New("voice archive schema unavailable; run make migrate-voice")
	}
	if s.web {
		var version int
		if s.Pool.QueryRow(ctx, sql("sql/web_migration_version")).Scan(&version) != nil || version != 2 {
			return errors.New("web voice schema unavailable; run make migrate-voice")
		}
		return nil
	}
	var version int
	if s.Pool.QueryRow(ctx, sql("sql/migration_version")).Scan(&version) != nil || version != 1 {
		return errors.New("mobile voice schema unavailable; run make migrate-voice")
	}
	return nil
}

func (s *Store) Enqueue(ctx context.Context, upload Upload) (Status, bool, error) {
	digest := sha256.Sum256(upload.Audio)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Status{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// Serialize admissions across replicas so the pending row limit bounds the
	// amount of audio the database has to hold while Transcriber is unreachable.
	if _, err := tx.Exec(ctx, sql("sql/enqueue_lock")); err != nil {
		return Status{}, false, err
	}
	var result Status
	var date, path string
	var storedHash []byte
	err = tx.QueryRow(ctx, s.jobSQL("find"), upload.ID).
		Scan(&result.ID, &result.State, &result.Error, &date, &path, &storedHash)
	switch {
	case err == nil:
		if date != upload.Date || path != upload.Path || !bytes.Equal(storedHash, digest[:]) {
			return Status{}, false, ErrConflict
		}
		return result, false, tx.Commit(ctx)
	case !errors.Is(err, pgx.ErrNoRows):
		return Status{}, false, err
	}

	err = tx.QueryRow(ctx, s.jobSQL("enqueue"), upload.ID, upload.Date, upload.Path, digest[:], upload.Audio).
		Scan(&result.ID, &result.State, &result.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, false, ErrQueueFull
	}
	if err != nil {
		return Status{}, false, err
	}
	return result, true, tx.Commit(ctx)
}

func (s *Store) Get(ctx context.Context, id string) (Status, error) {
	var result Status
	err := s.Pool.QueryRow(ctx, s.jobSQL("get"), id).Scan(&result.ID, &result.State, &result.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return result, err
}

func (s *Store) RetryArchiveMetadata(ctx context.Context, id string) (*notespb.VoiceRecording, error) {
	var recordedAt time.Time
	var archived bool
	err := s.Pool.QueryRow(ctx, s.jobSQL("retry_archive_metadata"), id).Scan(&recordedAt, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !archived || s.web {
		return nil, ErrAudioMissing
	}
	return &notespb.VoiceRecording{Id: id, Source: "mobile", Format: "mp4", CapturedAt: timestamppb.New(recordedAt)}, nil
}

// Retry preserves the original destination and operation identity. Its caller
// must reuse retryID after a lost response; a durable ledger makes even late
// replays harmless after a later attempt has finished.
func (s *Store) Retry(ctx context.Context, id, retryID string, audio []byte) (Status, error) {
	if _, err := uuid.Parse(retryID); err != nil {
		return Status{}, ErrConflict
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Status{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err = tx.Exec(ctx, sql("sql/enqueue_lock")); err != nil {
		return Status{}, err
	}
	var result Status
	var expectedHash, storedAudio []byte
	var transcript, remoteID string
	var resultReady bool
	err = tx.QueryRow(ctx, s.jobSQL("retry_lock_job"), id).Scan(&result.ID, &result.State, &result.Error, &expectedHash, &storedAudio, &transcript, &resultReady, &remoteID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, ErrNotFound
	}
	if err != nil {
		return Status{}, err
	}
	var seen bool
	if err = tx.QueryRow(ctx, sql("sql/retry_request_exists"), s.web, id, retryID).Scan(&seen); err != nil {
		return Status{}, err
	}
	if seen {
		return result, tx.Commit(ctx)
	}
	if len(audio) > 0 {
		digest := sha256.Sum256(audio)
		if len(audio) > MaxAudioBytes || !bytes.Equal(expectedHash, digest[:]) {
			return Status{}, ErrConflict
		}
	}
	if result.State == Failed {
		var pending int
		if err = tx.QueryRow(ctx, s.jobSQL("retry_pending_count")).Scan(&pending); err != nil {
			return Status{}, err
		}
		if pending >= 16 {
			return Status{}, ErrQueueFull
		}
		deliver := resultReady && transcript != "" && remoteID != ""
		if len(storedAudio) == 0 && len(audio) > 0 {
			var total int64
			if err = tx.QueryRow(ctx, s.jobSQL("retry_audio_bytes")).Scan(&total); err != nil {
				return Status{}, err
			}
			if total+int64(len(audio)) > 256<<20 {
				return Status{}, ErrQueueFull
			}
			storedAudio = audio
		}
		if !deliver && len(storedAudio) == 0 {
			return Status{}, ErrAudioMissing
		}
		if _, err = tx.Exec(ctx, s.jobSQL("retry_job"), id, retryID, deliver, storedAudio); err != nil {
			return Status{}, err
		}
		result.State, result.Error = Queued, ""
		if deliver {
			result.State = Transcribing
		}
	}
	if _, err = tx.Exec(ctx, sql("sql/retry_request_insert"), s.web, id, retryID); err != nil {
		return Status{}, err
	}
	return result, tx.Commit(ctx)
}

func (s *Store) Claim(ctx context.Context) (*Job, error) {
	job := &Job{Lease: uuid.NewString(), web: s.web}
	err := s.Pool.QueryRow(ctx, s.jobSQL("claim"), job.Lease).Scan(
		&job.ID, &job.State, &job.Error, &job.UploadDate, &job.UploadPath,
		&job.Audio, &job.RemoteID, &job.Transcript, &job.ResultReady, &job.RecordedAt, &job.Archived, &job.RetryGeneration)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return job, err
}

func (s *Store) IsFront(ctx context.Context, job *Job) (bool, error) {
	var front bool
	err := s.Pool.QueryRow(ctx, s.jobSQL("is_front"), job.ID, job.Lease).Scan(&front)
	return front, err
}

func (s *Store) Release(ctx context.Context, job *Job, delay time.Duration) error {
	next := pgtype.Interval{Microseconds: delay.Microseconds(), Valid: true}
	tag, err := s.Pool.Exec(ctx, s.jobSQL("release"), job.ID, job.Lease,
		job.State, job.RemoteID, job.Transcript, job.Error, job.ResultReady, next, job.Archived)
	if err == nil && tag.RowsAffected() != 1 {
		return errLeaseLost
	}
	return err
}
