package backend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mangahub/internal/models"

	_ "github.com/mattn/go-sqlite3"
)

var (
	ErrUserExists      = errors.New("username already exists")
	ErrUserNotFound    = errors.New("user not found")
	ErrLibraryExists   = errors.New("manga already exists in library")
	ErrLibraryNotFound = errors.New("manga not found in library")
	ErrInvalidStatus   = errors.New("status must be plan-to-read, reading, or completed")
)

type Store struct {
	db *sql.DB
}

func NewStore(dbPath string) (*Store, error) {
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create backend db dir: %w", err)
		}
	}

	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open backend sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping backend sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) initSchema() error {
	const schema = `
	PRAGMA foreign_keys = ON;

	CREATE TABLE IF NOT EXISTS users (
		id            TEXT PRIMARY KEY,
		username      TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS user_library (
		user_id         TEXT NOT NULL,
		manga_id        TEXT NOT NULL,
		status          TEXT NOT NULL CHECK (status IN ('plan-to-read', 'reading', 'completed')),
		current_chapter INTEGER NOT NULL DEFAULT 0 CHECK (current_chapter >= 0),
		updated_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		version         INTEGER NOT NULL DEFAULT 1,
		PRIMARY KEY (user_id, manga_id),
		FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	);`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) CreateUser(ctx context.Context, id, username, passwordHash string) (models.User, error) {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, password_hash, created_at)
		VALUES (?, ?, ?, ?)
	`, id, username, passwordHash, now)
	if err != nil {
		if isUniqueViolation(err) {
			return models.User{}, ErrUserExists
		}
		return models.User{}, err
	}
	return models.User{ID: id, Username: username, CreatedAt: now}, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (models.User, string, error) {
	var u models.User
	var passwordHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash, created_at
		FROM users
		WHERE username = ?
	`, username).Scan(&u.ID, &u.Username, &passwordHash, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, "", ErrUserNotFound
	}
	return u, passwordHash, err
}

func (s *Store) ListLibrary(ctx context.Context, userID string) ([]models.LibraryEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, manga_id, status, current_chapter, updated_at, version
		FROM user_library
		WHERE user_id = ?
		ORDER BY updated_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := make([]models.LibraryEntry, 0)
	for rows.Next() {
		var e models.LibraryEntry
		if err := rows.Scan(&e.UserID, &e.MangaID, &e.Status, &e.CurrentChapter, &e.UpdatedAt, &e.Version); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (s *Store) AddToLibrary(ctx context.Context, userID, mangaID, status string, currentChapter int) (models.LibraryEntry, error) {
	if !IsValidStatus(status) {
		return models.LibraryEntry{}, ErrInvalidStatus
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_library (user_id, manga_id, status, current_chapter, updated_at, version)
		VALUES (?, ?, ?, ?, ?, 1)
	`, userID, mangaID, status, currentChapter, now)
	if err != nil {
		if isUniqueViolation(err) {
			return models.LibraryEntry{}, ErrLibraryExists
		}
		return models.LibraryEntry{}, err
	}
	return models.LibraryEntry{
		UserID:         userID,
		MangaID:        mangaID,
		Status:         status,
		CurrentChapter: currentChapter,
		UpdatedAt:      now,
		Version:        1,
	}, nil
}

func (s *Store) UpdateProgress(ctx context.Context, userID, mangaID string, currentChapter int, status string) (models.LibraryEntry, error) {
	if status != "" && !IsValidStatus(status) {
		return models.LibraryEntry{}, ErrInvalidStatus
	}

	now := time.Now().UTC()
	var res sql.Result
	var err error

	if status != "" {
		res, err = s.db.ExecContext(ctx, `
			UPDATE user_library
			SET current_chapter = ?, status = ?, updated_at = ?, version = version + 1
			WHERE user_id = ? AND manga_id = ?
		`, currentChapter, status, now, userID, mangaID)
	} else {
		res, err = s.db.ExecContext(ctx, `
			UPDATE user_library
			SET current_chapter = ?, updated_at = ?, version = version + 1
			WHERE user_id = ? AND manga_id = ?
		`, currentChapter, now, userID, mangaID)
	}
	if err != nil {
		return models.LibraryEntry{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return models.LibraryEntry{}, err
	}
	if affected == 0 {
		return models.LibraryEntry{}, ErrLibraryNotFound
	}

	var e models.LibraryEntry
	err = s.db.QueryRowContext(ctx, `
		SELECT user_id, manga_id, status, current_chapter, updated_at, version
		FROM user_library
		WHERE user_id = ? AND manga_id = ?
	`, userID, mangaID).Scan(&e.UserID, &e.MangaID, &e.Status, &e.CurrentChapter, &e.UpdatedAt, &e.Version)
	return e, err
}

func (s *Store) DeleteLibraryEntry(ctx context.Context, userID, mangaID string) error {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM user_library
		WHERE user_id = ? AND manga_id = ?
	`, userID, mangaID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrLibraryNotFound
	}
	return nil
}

func IsValidStatus(status string) bool {
	return status == models.StatusPlanToRead ||
		status == models.StatusReading ||
		status == models.StatusCompleted
}

func isUniqueViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "primary key")
}
