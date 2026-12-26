package platform

import (
	"database/sql"
	"os"

	"github.com/mahmudrafi24/study-help-backend/migrations"
	_ "github.com/mattn/go-sqlite3"
)

func Env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func OpenDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path+"?_foreign_keys=on&_busy_timeout=10000&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err = db.Exec(migrations.Initial + "\n" + migrations.Signup); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
