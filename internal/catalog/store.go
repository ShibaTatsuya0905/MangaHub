package catalog

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
)

var (
	ErrNotFound      = errors.New("manga not found")
	ErrInvalidFilter = errors.New("invalid query parameter")
)

type Manga struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Status        string   `json:"status"`
	TotalChapters int      `json:"total_chapters"`
	Genres        []string `json:"genres"`
}

type Store struct {
	mu    sync.RWMutex
	items map[string]Manga
	order []string
}

func NewStore() *Store {
	return &Store{
		items: make(map[string]Manga),
		order: make([]string, 0),
	}
}

func LoadFromFile(path string) (*Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var list []Manga
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	s := NewStore()
	for _, m := range list {
		s.Upsert(m)
	}
	return s, nil
}

func (s *Store) Upsert(m Manga) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if m.Genres == nil {
		m.Genres = []string{}
	}
	if _, exists := s.items[m.ID]; !exists {
		s.order = append(s.order, m.ID)
	}
	s.items[m.ID] = m
}

func (s *Store) Get(id string) (Manga, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	m, ok := s.items[id]
	if !ok {
		return Manga{}, ErrNotFound
	}
	return m, nil
}

func (s *Store) List(query, genre, status string, limit, offset int) ([]Manga, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(query))
	g := strings.ToLower(strings.TrimSpace(genre))
	st := strings.ToLower(strings.TrimSpace(status))

	matched := make([]Manga, 0)
	for _, id := range s.order {
		m := s.items[id]
		if q != "" && !strings.Contains(strings.ToLower(m.Title), q) && !strings.Contains(strings.ToLower(m.Author), q) {
			continue
		}
		if st != "" && strings.ToLower(m.Status) != st {
			continue
		}
		if g != "" && !hasGenre(m.Genres, g) {
			continue
		}
		matched = append(matched, m)
	}

	total := len(matched)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []Manga{}, total
	}
	if limit <= 0 || offset+limit > total {
		return matched[offset:], total
	}
	return matched[offset : offset+limit], total
}

func hasGenre(genres []string, target string) bool {
	for _, item := range genres {
		if strings.ToLower(item) == target {
			return true
		}
	}
	return false
}
