package user

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
	"golang.org/x/crypto/scrypt"
)

type credentials struct{ Email, Password string }

var emailPattern = regexp.MustCompile("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$")

func (c *credentials) normalize() bool {
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	return platform.Valid(c.Email, 254) && emailPattern.MatchString(c.Email) && platform.Valid(c.Password, 128) && utf8.RuneCountInString(c.Password) >= 12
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

func (a *Service) origin(r *http.Request, role string) error {
	if o := r.Header.Get("Origin"); o != "" && o != a.Origins[role] {
		return platform.Error(403, "Use the correct sign-in site")
	}
	return nil
}

var unauthorized = platform.Error(401, "Please sign in again")

func (a *Service) current(r *http.Request) (platform.Principal, error) {
	var u platform.Principal
	err := a.DB.QueryRow("SELECT id,name,email,role FROM sessions JOIN users ON user_id=id WHERE token=? AND expires>? AND active=1", tokenID(r), a.Now()).Scan(&u.ID, &u.Name, &u.Email, &u.Role)
	if err != nil {
		return u, platform.Missing(err, unauthorized)
	}
	return u, a.origin(r, u.Role)
}

func (a *Service) create(name string, c credentials, role string) (int64, error) {
	name = strings.TrimSpace(name)
	if !platform.Valid(name, 80) || !c.normalize() {
		return 0, platform.Error(422, "Check name, email and password (12–128 characters)")
	}
	res, err := a.DB.Exec("INSERT INTO users(name,email,password,role) VALUES(?,?,?,?) ON CONFLICT(email) DO NOTHING", name, c.Email, derive(c.Password, random(16)), role)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, platform.Error(409, "Email already registered")
	}
	return res.LastInsertId()
}

func (a *Service) session(id int64, encoded string) (any, error) {
	token := random(32)
	if err := DeleteExpiredSessions(context.Background(), a.DB, a.Now()); err != nil {
		return nil, err
	}
	res, err := a.DB.Exec(`INSERT INTO sessions SELECT ?,id,? FROM users WHERE id=? AND active=1 AND (password=? OR ?='')`, digest(token), a.Now()+86400, id, encoded, encoded)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, unauthorized
	}
	return platform.Object{"token": token}, nil
}

func (a *Service) Register(r *http.Request, _ platform.Principal) (any, error) {
	if err := a.origin(r, "student"); err != nil {
		return nil, err
	}
	var d struct {
		Name string
		credentials
	}
	if platform.Decode(r, &d) != nil {
		return nil, platform.Invalid
	}
	id, err := a.create(d.Name, d.credentials, "student")
	if err != nil {
		return nil, err
	}
	return a.session(id, "")
}

func (a *Service) Login(r *http.Request, _ platform.Principal) (any, error) {
	var c credentials
	if platform.Decode(r, &c) != nil || !c.normalize() {
		return nil, platform.Invalid
	}
	var id int64
	var encoded, role string
	err := a.DB.QueryRow("SELECT id,password,role FROM users WHERE email=? AND active=1", c.Email).Scan(&id, &encoded, &role)
	if !matches(c.Password, encoded) || err != nil {
		return nil, platform.Error(401, "Check your email and password or contact your administrator")
	}
	if err = a.origin(r, role); err != nil {
		return nil, err
	}
	return a.session(id, encoded)
}

func (a *Service) Logout(r *http.Request, _ platform.Principal) (any, error) {
	_, err := a.DB.Exec("DELETE FROM sessions WHERE token=?", tokenID(r))
	return nil, err
}

func (a *Service) ChangePassword(r *http.Request, u platform.Principal) (any, error) {
	var d struct{ Current, Password string }
	if platform.Decode(r, &d) != nil || !platform.Valid(d.Current, 128) || !platform.Valid(d.Password, 128) || utf8.RuneCountInString(d.Password) < 12 {
		return nil, platform.Invalid
	}
	var old string
	if err := a.DB.QueryRow("SELECT password FROM users WHERE id=?", u.ID).Scan(&old); err != nil {
		return nil, err
	}
	if !matches(d.Current, old) {
		return nil, platform.Error(403, "Current password is incorrect")
	}
	updated := derive(d.Password, random(16))
	tx, err := a.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET password=? WHERE id=? AND password=?", updated, u.ID, old)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, platform.Error(409, "Password changed elsewhere")
	}
	if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=?", u.ID); err != nil {
		return nil, err
	}
	return nil, tx.Commit()
}

func (a *Service) Students(_ *http.Request, _ platform.Principal) (any, error) {
	rows, err := a.DB.Query("SELECT id,name,email,active FROM users WHERE role='student' ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []platform.Object{}
	for rows.Next() {
		var id, active int64
		var name, email string
		if err = rows.Scan(&id, &name, &email, &active); err != nil {
			return nil, err
		}
		list = append(list, platform.Object{"id": id, "name": name, "email": email, "active": active})
	}
	return list, rows.Err()
}

func (a *Service) Access(r *http.Request, _ platform.Principal) (any, error) {
	id, err := platform.Positive(r.PathValue("id"))
	active := r.URL.Query().Get("active")
	if err != nil || (active != "true" && active != "false") {
		return nil, platform.Invalid
	}
	tx, err := a.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET active=? WHERE id=? AND role='student'", active == "true", id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, platform.Error(404, "Student not found")
	}
	if active == "false" {
		if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=?", id); err != nil {
			return nil, err
		}
	}
	return nil, tx.Commit()
}

type Service struct {
	DB      *sql.DB
	Origins map[string]string
	Now     func() int64
}

func (a *Service) CreateAdmin(name, email, password string) error {
	_, err := a.create(name, credentials{email, password}, "admin")
	return err
}

func DeleteExpiredSessions(ctx context.Context, db *sql.DB, now int64) error {
	_, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires<=?", now)
	return err
}

func (a *Service) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := a.current(r)
		if err != nil {
			platform.WriteError(w, err)
			return
		}
		next.ServeHTTP(w, platform.WithPrincipal(r, u))
	})
}
