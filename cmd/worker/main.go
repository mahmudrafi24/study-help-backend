package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
	"github.com/mahmudrafi24/study-help-backend/internal/user"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := platform.OpenDB(platform.Env("STUDY_DB", "study.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := user.DeleteExpiredSessions(ctx, db, time.Now().Unix()); err != nil && ctx.Err() == nil {
			log.Printf("session cleanup: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
