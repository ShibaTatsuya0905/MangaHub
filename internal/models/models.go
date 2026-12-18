package models

import "time"

const (
	StatusPlanToRead = "plan-to-read"
	StatusReading    = "reading"
	StatusCompleted  = "completed"
)

type User struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

type Manga struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Genres        []string `json:"genres"`
	Status        string   `json:"status"`
	TotalChapters int      `json:"total_chapters"`
	Description   string   `json:"description"`
}

type LibraryEntry struct {
	UserID         string    `json:"user_id"`
	MangaID        string    `json:"manga_id"`
	Title          string    `json:"title,omitempty"`
	Status         string    `json:"status"`
	CurrentChapter int       `json:"current_chapter"`
	TotalChapters  int       `json:"total_chapters,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
	Version        int       `json:"version"`
}

type AuthRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type AuthResponse struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type AddLibraryRequest struct {
	MangaID        string `json:"manga_id"`
	Status         string `json:"status"`
	CurrentChapter int    `json:"current_chapter"`
}

type UpdateProgressRequest struct {
	CurrentChapter int    `json:"current_chapter"`
	Status         string `json:"status,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
}

type ReleaseChapterRequest struct {
	TotalChapters int `json:"total_chapters,omitempty"`
}

type TCPEvent struct {
	Type      string `json:"type"`
	Token     string `json:"token,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	UserID    string `json:"user_id,omitempty"`
	MangaID   string `json:"manga_id,omitempty"`
	Chapter   int    `json:"chapter,omitempty"`
	Status    string `json:"status,omitempty"`
	Version   int    `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

type UDPEvent struct {
	Type    string `json:"type"`
	Token   string `json:"token,omitempty"`
	MangaID string `json:"manga_id,omitempty"`
	Chapter int    `json:"chapter,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

type WSMessage struct {
	Type      string   `json:"type"`
	Room      string   `json:"room,omitempty"`
	Username  string   `json:"username,omitempty"`
	Text      string   `json:"text,omitempty"`
	Users     []string `json:"users,omitempty"`
	Timestamp string   `json:"timestamp,omitempty"`
	Error     string   `json:"error,omitempty"`
}
