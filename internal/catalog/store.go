package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mangahub/internal/models"

	_ "github.com/mattn/go-sqlite3"
)

var (
	ErrNotFound     = errors.New("manga not found")
	ErrInvalidInput = errors.New("invalid input")
)

type Store struct {
	db *sql.DB
}

func NewStore(dbPath string) (*Store, error) {
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create catalog db dir: %w", err)
		}
	}

	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open catalog sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping catalog sqlite: %w", err)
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

func (s *Store) initSchema() error {
	const schema = `
	CREATE TABLE IF NOT EXISTS manga (
		id             TEXT PRIMARY KEY,
		title          TEXT NOT NULL,
		author         TEXT NOT NULL,
		genres         TEXT NOT NULL,
		status         TEXT NOT NULL,
		total_chapters INTEGER NOT NULL CHECK (total_chapters >= 0),
		description    TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_manga_title ON manga(title);`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) SeedIfEmpty(ctx context.Context, seedPath string) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM manga`).Scan(&count); err != nil {
		return 0, err
	}
	if count > 0 {
		return 0, nil
	}

	raw, err := os.ReadFile(seedPath)
	if err != nil {
		return 0, fmt.Errorf("read seed file %q: %w", seedPath, err)
	}

	var items []models.Manga
	if err := json.Unmarshal(raw, &items); err != nil {
		return 0, fmt.Errorf("parse seed json: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO manga (id, title, author, genres, status, total_chapters, description)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for _, m := range items {
		genresJSON, err := json.Marshal(m.Genres)
		if err != nil {
			return 0, err
		}
		if _, err := stmt.ExecContext(ctx, m.ID, m.Title, m.Author, string(genresJSON), m.Status, m.TotalChapters, m.Description); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(items), nil
}

func (s *Store) SearchManga(ctx context.Context, query, genre, status string) ([]models.Manga, error) {
	var args []any
	sqlStr := `SELECT id, title, author, genres, status, total_chapters, description FROM manga WHERE 1=1`

	if q := strings.ToLower(strings.TrimSpace(query)); q != "" {
		like := "%" + q + "%"
		sqlStr += ` AND (LOWER(title) LIKE ? OR LOWER(author) LIKE ? OR LOWER(description) LIKE ?)`
		args = append(args, like, like, like)
	}
	if st := strings.ToLower(strings.TrimSpace(status)); st != "" {
		sqlStr += ` AND LOWER(status) = ?`
		args = append(args, st)
	}
	sqlStr += ` ORDER BY title ASC`

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targetGenre := strings.ToLower(strings.TrimSpace(genre))
	var results []models.Manga

	for rows.Next() {
		m, err := scanManga(rows)
		if err != nil {
			return nil, err
		}
		if targetGenre != "" && !hasGenre(m.Genres, targetGenre) {
			continue
		}
		results = append(results, m)
	}
	return results, rows.Err()
}

func (s *Store) GetManga(ctx context.Context, id string) (models.Manga, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return models.Manga{}, ErrInvalidInput
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, title, author, genres, status, total_chapters, description
		FROM manga WHERE id = ?
	`, id)

	m, err := scanManga(row)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Manga{}, ErrNotFound
	}
	return m, err
}

func (s *Store) UpdateChapters(ctx context.Context, id string, totalChapters int) (models.Manga, error) {
	id = strings.TrimSpace(id)
	if id == "" || totalChapters < 0 {
		return models.Manga{}, ErrInvalidInput
	}

	current, err := s.GetManga(ctx, id)
	if err != nil {
		return models.Manga{}, err
	}

	next := totalChapters
	if next == 0 {
		next = current.TotalChapters + 1
	} else if next < current.TotalChapters {
		return models.Manga{}, ErrInvalidInput
	}

	res, err := s.db.ExecContext(ctx, `UPDATE manga SET total_chapters = ? WHERE id = ?`, next, id)
	if err != nil {
		return models.Manga{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return models.Manga{}, err
	}
	if affected == 0 {
		return models.Manga{}, ErrNotFound
	}
	return s.GetManga(ctx, id)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanManga(sc scanner) (models.Manga, error) {
	var m models.Manga
	var genresRaw string
	err := sc.Scan(&m.ID, &m.Title, &m.Author, &genresRaw, &m.Status, &m.TotalChapters, &m.Description)
	if err != nil {
		return models.Manga{}, err
	}
	if err := json.Unmarshal([]byte(genresRaw), &m.Genres); err != nil {
		return models.Manga{}, err
	}
	return m, nil
}

func hasGenre(genres []string, targetLower string) bool {
	for _, g := range genres {
		if strings.ToLower(strings.TrimSpace(g)) == targetLower {
			return true
		}
	}
	return false
}
