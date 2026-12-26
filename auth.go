package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"golang.org/x/crypto/scrypt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

type user struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}
type credentials struct{ Email, Password string }

var emailPattern = regexp.MustCompile("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$")

func valid(s string, max int) bool { return s != "" && utf8.RuneCountInString(s) <= max }

func (c *credentials) normalize() bool {
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	return valid(c.Email, 254) && emailPattern.MatchString(c.Email) && valid(c.Password, 128) && utf8.RuneCountInString(c.Password) >= 12
}

func random(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

// Match the original Python scrypt parameters and salt:hash format.
var hashSlots = make(chan struct{}, 2)

func derive(password, salt string) string {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	b, _ := hex.DecodeString(salt)
	key, err := scrypt.Key([]byte(password), b, 32768, 8, 3, 64)
	if err != nil {
		panic(err)
	}
	return salt + ":" + hex.EncodeToString(key)
}

func matches(password, encoded string) bool {
	salt, _, ok := strings.Cut(encoded, ":")
	if !ok {
		salt = strings.Repeat("0", 32)
	}
	return subtle.ConstantTimeCompare([]byte(derive(password, salt)), []byte(encoded)) == 1
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func tokenID(r *http.Request) string {
	return digest(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func (a *app) origin(r *http.Request, role string) error {
	if o := r.Header.Get("Origin"); o != "" && o != a.origins[role] {
		return problem{403, "Use the correct sign-in site"}
	}
	return nil
}

var unauthorized = problem{401, "Please sign in again"}

func (a *app) current(r *http.Request) (user, error) {
	var u user
	err := a.db.QueryRow("SELECT id,name,email,role FROM sessions JOIN users ON user_id=id WHERE token=? AND expires>? AND active=1", tokenID(r), a.now()).Scan(&u.ID, &u.Name, &u.Email, &u.Role)
	if err != nil {
		return u, missing(err, unauthorized)
	}
	return u, a.origin(r, u.Role)
}

func (a *app) create(name string, c credentials, role string) (int64, error) {
	name = strings.TrimSpace(name)
	if !valid(name, 80) || !c.normalize() {
		return 0, problem{422, "Check name, email and password (12–128 characters)"}
	}
	res, err := a.db.Exec("INSERT INTO users(name,email,password,role) VALUES(?,?,?,?) ON CONFLICT(email) DO NOTHING", name, c.Email, derive(c.Password, random(16)), role)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, problem{409, "Email already registered"}
	}
	return res.LastInsertId()
}

func (a *app) session(id int64, encoded string) (any, error) {
	token := random(32)
	if _, err := a.db.Exec("DELETE FROM sessions WHERE expires<=?", a.now()); err != nil {
		return nil, err
	}
	res, err := a.db.Exec(`INSERT INTO sessions SELECT ?,id,? FROM users WHERE id=? AND active=1 AND (password=? OR ?='')`, digest(token), a.now()+86400, id, encoded, encoded)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, unauthorized
	}
	return object{"token": token}, nil
}

func (a *app) register(r *http.Request, _ user) (any, error) {
	if err := a.origin(r, "student"); err != nil {
		return nil, err
	}
	var d struct {
		Name string
		credentials
	}
	if decode(r, &d) != nil {
		return nil, invalid
	}
	id, err := a.create(d.Name, d.credentials, "student")
	if err != nil {
		return nil, err
	}
	return a.session(id, "")
}

func (a *app) login(r *http.Request, _ user) (any, error) {
	var c credentials
	if decode(r, &c) != nil || !c.normalize() {
		return nil, invalid
	}
	var id int64
	var encoded, role string
	err := a.db.QueryRow("SELECT id,password,role FROM users WHERE email=? AND active=1", c.Email).Scan(&id, &encoded, &role)
	if !matches(c.Password, encoded) || err != nil {
		return nil, problem{401, "Check your email and password or contact your administrator"}
	}
	if err = a.origin(r, role); err != nil {
		return nil, err
	}
	return a.session(id, encoded)
}

func (a *app) logout(r *http.Request, _ user) (any, error) {
	_, err := a.db.Exec("DELETE FROM sessions WHERE token=?", tokenID(r))
	return nil, err
}

func (a *app) changePassword(r *http.Request, u user) (any, error) {
	var d struct{ Current, Password string }
	if decode(r, &d) != nil || !valid(d.Current, 128) || !valid(d.Password, 128) || utf8.RuneCountInString(d.Password) < 12 {
		return nil, invalid
	}
	var old string
	if err := a.db.QueryRow("SELECT password FROM users WHERE id=?", u.ID).Scan(&old); err != nil {
		return nil, err
	}
	if !matches(d.Current, old) {
		return nil, problem{403, "Current password is incorrect"}
	}
	updated := derive(d.Password, random(16))
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET password=? WHERE id=? AND password=?", updated, u.ID, old)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, problem{409, "Password changed elsewhere"}
	}
	if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=?", u.ID); err != nil {
		return nil, err
	}
	return nil, tx.Commit()
}

func (a *app) students(_ *http.Request, _ user) (any, error) {
	rows, err := a.db.Query("SELECT id,name,email,active FROM users WHERE role='student' ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []object{}
	for rows.Next() {
		var id, active int64
		var name, email string
		if err = rows.Scan(&id, &name, &email, &active); err != nil {
			return nil, err
		}
		list = append(list, object{"id": id, "name": name, "email": email, "active": active})
	}
	return list, rows.Err()
}

func (a *app) access(r *http.Request, _ user) (any, error) {
	id, err := positive(r.PathValue("id"))
	active := r.URL.Query().Get("active")
	if err != nil || (active != "true" && active != "false") {
		return nil, invalid
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET active=? WHERE id=? AND role='student'", active == "true", id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, problem{404, "Student not found"}
	}
	if active == "false" {
		if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=?", id); err != nil {
			return nil, err
		}
	}
	return nil, tx.Commit()
}
