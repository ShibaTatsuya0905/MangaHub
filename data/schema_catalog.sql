CREATE TABLE IF NOT EXISTS manga (
    id             TEXT PRIMARY KEY,
    title          TEXT NOT NULL,
    author         TEXT NOT NULL,
    genres         TEXT NOT NULL,
    status         TEXT NOT NULL,
    total_chapters INTEGER NOT NULL CHECK (total_chapters >= 0),
    description    TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_manga_title ON manga(title);