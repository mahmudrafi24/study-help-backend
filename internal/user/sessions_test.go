package user

import (
	"path/filepath"
	"testing"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
)

func TestDeleteExpiredSessions(t *testing.T) {
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO users(id,name,email,password,role) VALUES(1,'Test','test@example.org','unused','student');
 INSERT INTO sessions VALUES('old',1,99),('boundary',1,100),('active',1,101)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteExpiredSessions(t.Context(), db, 100); err != nil {
		t.Fatal(err)
	}
	var count int
	var token string
	if err := db.QueryRow("SELECT count(*),min(token) FROM sessions").Scan(&count, &token); err != nil {
		t.Fatal(err)
	}
	if count != 1 || token != "active" {
		t.Fatalf("expected only active session, got count=%d first=%q", count, token)
	}
}
