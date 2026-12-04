// Package store хранит в SQLite решения по аккаунтам и доказательства:
// сообщения, пути к сохранённым медиа и журнал событий.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Status — решение по аккаунту.
type Status string

const (
	StatusBlocked    Status = "blocked"
	StatusQuarantine Status = "quarantine"
	StatusAllowed    Status = "allowed"
)

// Account — аккаунт, по которому принято решение.
type Account struct {
	UserID     int64
	AccessHash int64
	FirstName  string
	LastName   string
	Username   string
	Phone      string
	HasPhoto   bool
	Status     Status
	Score      int
	Reasons    string
	FirstSeen  time.Time
	UpdatedAt  time.Time
}

// Message — сохранённое сообщение.
type Message struct {
	UserID    int64
	MsgID     int
	Out       bool
	Date      time.Time
	Text      string
	MediaType string
	MediaPath string
}

// Avatar — фото профиля и его перцептивный хэш.
type Avatar struct {
	UserID  int64
	PhotoID int64
	Hash    uint64
	Path    string
}

// Stats — сводка для команды /stats.
type Stats struct {
	Blocked, Quarantine, Allowed, Messages, BlockedAvatars int
}

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	user_id     INTEGER PRIMARY KEY,
	access_hash INTEGER NOT NULL,
	first_name  TEXT NOT NULL DEFAULT '',
	last_name   TEXT NOT NULL DEFAULT '',
	username    TEXT NOT NULL DEFAULT '',
	phone       TEXT NOT NULL DEFAULT '',
	has_photo   INTEGER NOT NULL DEFAULT 0,
	status      TEXT NOT NULL,
	score       INTEGER NOT NULL DEFAULT 0,
	reasons     TEXT NOT NULL DEFAULT '',
	first_seen  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS messages (
	user_id    INTEGER NOT NULL,
	msg_id     INTEGER NOT NULL,
	out        INTEGER NOT NULL DEFAULT 0,
	date       TEXT NOT NULL,
	text       TEXT NOT NULL DEFAULT '',
	media_type TEXT NOT NULL DEFAULT '',
	media_path TEXT NOT NULL DEFAULT '',
	saved_at   TEXT NOT NULL,
	PRIMARY KEY (user_id, msg_id)
);
CREATE TABLE IF NOT EXISTS events (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	at      TEXT NOT NULL,
	kind    TEXT NOT NULL,
	details TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_user ON events(user_id);
CREATE TABLE IF NOT EXISTS avatars (
	user_id  INTEGER NOT NULL,
	photo_id INTEGER NOT NULL,
	hash     INTEGER NOT NULL, -- dHash (uint64, хранится как int64)
	path     TEXT NOT NULL DEFAULT '',
	saved_at TEXT NOT NULL,
	PRIMARY KEY (user_id, photo_id)
);
`

// Store — обёртка над базой.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open открывает (и при необходимости создаёт) базу.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("создание схемы: %w", err)
	}
	return &Store{db: db, now: time.Now}, nil
}

// Close закрывает базу.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) ts() string { return s.now().UTC().Format(time.RFC3339) }

// GetAccount возвращает аккаунт или nil, если решения по нему ещё нет.
func (s *Store) GetAccount(ctx context.Context, userID int64) (*Account, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT user_id, access_hash, first_name, last_name, username, phone, has_photo,
		       status, score, reasons, first_seen, updated_at
		FROM accounts WHERE user_id = ?`, userID)
	a, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// SaveAccount создаёт или обновляет аккаунт. first_seen не перезаписывается.
func (s *Store) SaveAccount(ctx context.Context, a Account) error {
	now := s.ts()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO accounts (user_id, access_hash, first_name, last_name, username, phone,
		                      has_photo, status, score, reasons, first_seen, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			access_hash = excluded.access_hash,
			first_name  = excluded.first_name,
			last_name   = excluded.last_name,
			username    = excluded.username,
			phone       = excluded.phone,
			has_photo   = excluded.has_photo,
			status      = excluded.status,
			score       = excluded.score,
			reasons     = excluded.reasons,
			updated_at  = excluded.updated_at`,
		a.UserID, a.AccessHash, a.FirstName, a.LastName, a.Username, a.Phone,
		a.HasPhoto, string(a.Status), a.Score, a.Reasons, now, now)
	return err
}

// SetStatus меняет только статус аккаунта.
func (s *Store) SetStatus(ctx context.Context, userID int64, status Status) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE accounts SET status = ?, updated_at = ? WHERE user_id = ?`,
		string(status), s.ts(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("аккаунт %d не найден", userID)
	}
	return nil
}

// DeleteAccount забывает решение по аккаунту. Сообщения и фото остаются.
func (s *Store) DeleteAccount(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM accounts WHERE user_id = ?`, userID)
	return err
}

// HasMessage сообщает, сохранено ли уже сообщение.
func (s *Store) HasMessage(ctx context.Context, userID int64, msgID int) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE user_id = ? AND msg_id = ?`, userID, msgID).Scan(&n)
	return n > 0, err
}

// SaveMessage сохраняет сообщение; повторное сохранение игнорируется.
func (s *Store) SaveMessage(ctx context.Context, m Message) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO messages (user_id, msg_id, out, date, text, media_type, media_path, saved_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.UserID, m.MsgID, m.Out, m.Date.UTC().Format(time.RFC3339), m.Text, m.MediaType, m.MediaPath, s.ts())
	return err
}

// AddEvent пишет событие в журнал.
func (s *Store) AddEvent(ctx context.Context, userID int64, kind, details string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO events (user_id, at, kind, details) VALUES (?, ?, ?, ?)`,
		userID, s.ts(), kind, details)
	return err
}

// SaveAvatar сохраняет фото профиля; повторное сохранение игнорируется.
func (s *Store) SaveAvatar(ctx context.Context, a Avatar) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO avatars (user_id, photo_id, hash, path, saved_at)
		VALUES (?, ?, ?, ?, ?)`,
		a.UserID, a.PhotoID, int64(a.Hash), a.Path, s.ts())
	return err
}

// AvatarsOf — сохранённые фото аккаунта.
func (s *Store) AvatarsOf(ctx context.Context, userID int64) ([]Avatar, error) {
	return s.avatars(ctx, `SELECT user_id, photo_id, hash, path FROM avatars WHERE user_id = ?`, userID)
}

// BlockedAvatars — фото всех заблокированных аккаунтов. Когда аккаунт
// разблокируют через /allow, его фото перестают считаться «его».
func (s *Store) BlockedAvatars(ctx context.Context) ([]Avatar, error) {
	return s.avatars(ctx, `
		SELECT v.user_id, v.photo_id, v.hash, v.path
		FROM avatars v JOIN accounts a ON a.user_id = v.user_id
		WHERE a.status = 'blocked'`)
}

func (s *Store) avatars(ctx context.Context, query string, args ...any) ([]Avatar, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Avatar
	for rows.Next() {
		var a Avatar
		var hash int64
		if err := rows.Scan(&a.UserID, &a.PhotoID, &hash, &a.Path); err != nil {
			return nil, err
		}
		a.Hash = uint64(hash)
		out = append(out, a)
	}
	return out, rows.Err()
}

// MinBlockedID — наименьший ID среди заблокированных (0, если их нет).
func (s *Store) MinBlockedID(ctx context.Context) (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MIN(user_id) FROM accounts WHERE status = 'blocked'`).Scan(&id)
	return id.Int64, err
}

// Stats — количество аккаунтов по статусам, сообщений и известных фото.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM accounts WHERE status = 'blocked'),
			(SELECT COUNT(*) FROM accounts WHERE status = 'quarantine'),
			(SELECT COUNT(*) FROM accounts WHERE status = 'allowed'),
			(SELECT COUNT(*) FROM messages),
			(SELECT COUNT(*) FROM avatars v JOIN accounts a ON a.user_id = v.user_id
			 WHERE a.status = 'blocked')`).
		Scan(&st.Blocked, &st.Quarantine, &st.Allowed, &st.Messages, &st.BlockedAvatars)
	return st, err
}

// Recent — последние аккаунты с указанным статусом.
func (s *Store) Recent(ctx context.Context, status Status, limit int) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, access_hash, first_name, last_name, username, phone, has_photo,
		       status, score, reasons, first_seen, updated_at
		FROM accounts WHERE status = ? ORDER BY updated_at DESC LIMIT ?`, string(status), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(dest ...any) error }

func scanAccount(row scanner) (*Account, error) {
	var a Account
	var status, firstSeen, updatedAt string
	err := row.Scan(&a.UserID, &a.AccessHash, &a.FirstName, &a.LastName, &a.Username, &a.Phone,
		&a.HasPhoto, &status, &a.Score, &a.Reasons, &firstSeen, &updatedAt)
	if err != nil {
		return nil, err
	}
	a.Status = Status(status)
	a.FirstSeen, _ = time.Parse(time.RFC3339, firstSeen)
	a.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
	return &a, nil
}
