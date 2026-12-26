package main

import (
	"bufio"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
	"github.com/mahmudrafi24/study-help-backend/internal/quiz"
	"github.com/mahmudrafi24/study-help-backend/internal/user"
	"golang.org/x/term"
)

type app struct {
	db       *sql.DB
	origins  map[string]string
	now      func() int64
	sendCode func(string, string) error
}

func openApp(path string) (*app, error) {
	origins := map[string]string{"student": platform.Env("STUDENT_ORIGIN", "http://localhost:5173"), "admin": platform.Env("ADMIN_ORIGIN", "http://localhost:5174")}
	for _, s := range origins {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || s != u.Scheme+"://"+u.Host || strings.Contains(s, "*") || origins["student"] == origins["admin"] {
			return nil, errors.New("set distinct HTTP(S) website origins without paths")
		}
	}
	db, err := platform.OpenDB(path)
	if err != nil {
		return nil, err
	}
	return &app{db, origins, func() int64 { return time.Now().Unix() }, platform.SendCode}, nil
}

func (a *app) users() *user.Service {
	return &user.Service{DB: a.db, Origins: a.origins, Now: a.now, SendCode: a.sendCode}
}
func (a *app) quizzes() *quiz.Service { return &quiz.Service{DB: a.db, Now: a.now} }
func (a *app) run(command string) error {
	switch command {
	case "admin":
		in := bufio.NewReader(os.Stdin)
		fmt.Print("Name: ")
		name, err := in.ReadString('\n')
		if err != nil {
			return err
		}
		fmt.Print("Email: ")
		email, err := in.ReadString('\n')
		if err != nil {
			return err
		}
		fmt.Print("Password (12–128 characters): ")
		pw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		err = a.users().CreateAdmin(name, email, string(pw))
		if err == nil {
			fmt.Println("Administrator created.")
		}
		return err
	case "seed":
		return a.quizzes().Seed()
	case "dev":
		for dir, port := range map[string]string{"../study-help": "5173", "../study-help-admin": "5174"} {
			if _, err := os.Stat(dir + "/index.html"); err != nil {
				return err
			}
			go func() { log.Fatal(http.ListenAndServe("127.0.0.1:"+port, http.FileServer(http.Dir(dir)))) }()
		}
	case "serve":
	default:
		return errors.New("usage: study-help-backend [serve|dev|admin|seed]")
	}
	server := http.Server{Addr: platform.Env("STUDY_ADDR", "127.0.0.1:8000"), Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("StudyHelp API listening on %s", server.Addr)
	return server.ListenAndServe()
}

func main() {
	a, err := openApp(platform.Env("STUDY_DB", "study.db"))
	if err != nil {
		log.Fatal(err)
	}
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	err = a.run(command)
	a.db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
