package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/mahmudrafi24/study-help-backend"
	"github.com/mahmudrafi24/study-help-backend/internal/platform"
)

func (a *app) routes() http.Handler {
	r := chi.NewRouter()
	r.Use(a.browserHeaders, func(next http.Handler) http.Handler { return http.MaxBytesHandler(next, 16<<20) })
	users, quizzes := a.users(), a.quizzes()
	get(r, "/docs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte(studyhelp.Guide))
	})
	get(r, "/health", platform.JSON(200, func(r *http.Request, _ platform.Principal) (any, error) {
		return platform.Object{"status": "ok"}, a.db.PingContext(r.Context())
	}))
	r.Post("/register", platform.JSON(202, users.Register))
	r.Post("/register/verify", platform.JSON(201, users.Verify))
	r.Post("/login", platform.JSON(200, users.Login))
	r.Post("/logout", platform.JSON(200, users.Logout))
	get(r, "/exams", platform.JSON(200, quizzes.Exams))
	r.Group(func(r chi.Router) {
		r.Use(users.Authenticate)
		get(r, "/me", platform.JSON(200, func(_ *http.Request, u platform.Principal) (any, error) { return u, nil }))
		r.Put("/password", platform.JSON(200, users.ChangePassword))
		r.Group(func(r chi.Router) {
			r.Use(platform.RequireRole("student"))
			r.Post("/exams/{id}/start", platform.JSON(200, quizzes.Attempt))
			get(r, "/attempts", platform.JSON(200, quizzes.History))
			get(r, "/attempts/{id}", platform.JSON(200, quizzes.Attempt))
			r.Put("/attempts/{id}", platform.JSON(200, quizzes.Attempt))
		})
		r.Route("/admin", func(r chi.Router) {
			r.Use(platform.RequireRole("admin"))
			get(r, "/exams", platform.JSON(200, quizzes.Exams))
			r.Post("/exams", platform.JSON(201, quizzes.WriteExam))
			r.Put("/exams/{id}", platform.JSON(200, quizzes.WriteExam))
			r.Delete("/exams/{id}", platform.JSON(200, quizzes.WriteExam))
			get(r, "/students", platform.JSON(200, users.Students))
			r.Put("/students/{id}", platform.JSON(200, users.Access))
			get(r, "/attempts", platform.JSON(200, quizzes.History))
		})
	})
	return r
}
func (a *app) browserHeaders(next http.Handler) http.Handler {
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
		next.ServeHTTP(w, r)
	})
}

// Preserve the original API's HEAD support for GET routes.
func get(r chi.Router, path string, h http.HandlerFunc) {
	r.Get(path, h)
	r.Head(path, h)
}
