package backend

import (
	"database/sql"
	"fmt"
	"os"
	"time"
)

func OpenDB(dsn string) (*sql.DB, error) {
	if dsn == "" {
		dsn = BuildDSNFromEnv()
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func BuildDSNFromEnv() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	path := os.Getenv("DB_PATH")
	if path == "" {
		path = "data/mangahub.db"
	}
	return fmt.Sprintf("file:%s?_foreign_keys=on", path)
}

func ApplySchema(db *sql.DB, schemaSQL string) error {
	if db == nil {
		return fmt.Errorf("nil db")
	}
	_, err := db.Exec(schemaSQL)
	return err
}
