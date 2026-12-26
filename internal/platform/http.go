package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"unicode/utf8"
)

type Principal struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

func Valid(s string, max int) bool { return s != "" && utf8.RuneCountInString(s) <= max }

func Missing(err error, p error) error {
	if err == sql.ErrNoRows {
		return p
	}
	return err
}

type Object map[string]any
type problem struct {
	code    int
	message string
}

func (p problem) Error() string { return p.message }

func Error(code int, message string) error { return problem{code, message} }

var Invalid = problem{422, "Invalid request fields"}

func Decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return Invalid
	}
	return nil
}

func Positive(s string) (int64, error) {
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n < 1 {
		return 0, Invalid
	}
	return n, nil
}

type principalKey struct{}

func WithPrincipal(r *http.Request, u Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, u))
}

func WriteError(w http.ResponseWriter, err error) {
	p, ok := err.(problem)
	if !ok {
		log.Print(err)
		p = problem{500, "Internal server error"}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(p.code)
	json.NewEncoder(w).Encode(Object{"detail": p.message})

}

func JSON(status int, f func(*http.Request, Principal) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := r.Context().Value(principalKey{}).(Principal)
		result, err := f(r, u)
		if err != nil {
			WriteError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(result)
	}
}

func RequireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, ok := r.Context().Value(principalKey{}).(Principal)
			if !ok || u.Role != role {
				WriteError(w, Error(403, "Account role not permitted"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
