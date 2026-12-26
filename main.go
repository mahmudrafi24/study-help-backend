package main

import (
	"bufio"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/term"
)

//go:embed README.md
var guide []byte

//go:embed schema.sql
var schema string

//go:embed examples.json
var examples []byte

type app struct {
	db      *sql.DB
	origins map[string]string
	now     func() int64
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func openApp(path string) (*app, error) {
	origins := map[string]string{"student": env("STUDENT_ORIGIN", "http://localhost:5173"), "admin": env("ADMIN_ORIGIN", "http://localhost:5174")}
	for _, s := range origins {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || s != u.Scheme+"://"+u.Host || strings.Contains(s, "*") || origins["student"] == origins["admin"] {
			return nil, errors.New("set distinct HTTP(S) website origins without paths")
		}
	}
	db, err := sql.Open("sqlite3", path+"?_foreign_keys=on&_busy_timeout=10000&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &app{db, origins, func() int64 { return time.Now().Unix() }}, nil
}

type object map[string]any
type problem struct {
	code    int
	message string
}

func (p problem) Error() string { return p.message }

var invalid = problem{422, "Invalid request fields"}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}

func positive(s string) (int64, error) {
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n < 1 {
		return 0, invalid
	}
	return n, nil
}

type endpoint func(*http.Request, user) (any, error)

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /docs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(guide)
	})
	route := func(pattern, role string, status int, f endpoint) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
			var u user
			var err error
			if role != "" {
				u, err = a.current(r)
				if err == nil && role != "any" && u.Role != role {
					err = problem{403, "Account role not permitted"}
				}
			}
			var result any
			if err == nil {
				result, err = f(r, u)
			}
			if err != nil {
				p, ok := err.(problem)
				if !ok {
					log.Print(err)
					p = problem{500, "Internal server error"}
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(p.code)
				json.NewEncoder(w).Encode(object{"detail": p.message})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(result)
		})
	}
	route("GET /health", "", 200, func(r *http.Request, _ user) (any, error) {
		return object{"status": "ok"}, a.db.PingContext(r.Context())
	})
	route("POST /register", "", 201, a.register)
	route("POST /login", "", 200, a.login)
	route("POST /logout", "", 200, a.logout)
	route("GET /me", "any", 200, func(_ *http.Request, u user) (any, error) { return u, nil })
	route("PUT /password", "any", 200, a.changePassword)
	route("GET /exams", "", 200, a.exams)
	route("GET /admin/exams", "admin", 200, a.exams)
	route("POST /admin/exams", "admin", 201, a.writeExam)
	route("PUT /admin/exams/{id}", "admin", 200, a.writeExam)
	route("DELETE /admin/exams/{id}", "admin", 200, a.writeExam)
	route("GET /admin/students", "admin", 200, a.students)
	route("PUT /admin/students/{id}", "admin", 200, a.access)
	route("POST /exams/{id}/start", "student", 200, a.attempt)
	route("GET /attempts/{id}", "student", 200, a.attempt)
	route("PUT /attempts/{id}", "student", 200, a.attempt)
	route("GET /attempts", "student", 200, a.history)
	route("GET /admin/attempts", "admin", 200, a.history)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Add("Vary", "Origin")
		if o := r.Header.Get("Origin"); o == a.origins["student"] || o == a.origins["admin"] {
			h.Set("Access-Control-Allow-Origin", o)
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
			if r.Method == "OPTIONS" {
				w.WriteHeader(204)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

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
		_, err = a.create(name, credentials{email, string(pw)}, "admin")
		if err == nil {
			fmt.Println("Administrator created.")
		}
		return err
	case "seed":
		return a.seed()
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
	server := http.Server{Addr: env("STUDY_ADDR", "127.0.0.1:8000"), Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("StudyHelp API listening on %s", server.Addr)
	return server.ListenAndServe()
}

func main() {
	a, err := openApp(env("STUDY_DB", "study.db"))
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
