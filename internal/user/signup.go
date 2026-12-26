package user

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
)

const signupLifetime = 600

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
	d.Name = strings.TrimSpace(d.Name)
	if !platform.Valid(d.Name, 80) || !d.normalize() {
		return nil, platform.Error(422, "Check name, email and password (12–128 characters)")
	}
	addr, err := mail.ParseAddress(d.Email)
	if err != nil || addr.Address != d.Email {
		return nil, platform.Invalid
	}
	ctx := r.Context()
	now := a.Now()
	if _, err = a.DB.ExecContext(ctx, "DELETE FROM pending_signups WHERE sent_at<=?", now-signupLifetime); err != nil {
		return nil, err
	}
	var exists, recent bool
	err = a.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email=?),
 EXISTS(SELECT 1 FROM pending_signups WHERE email=? AND sent_at>?)`, d.Email, d.Email, now-60).Scan(&exists, &recent)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, platform.Error(409, "Email already registered")
	}
	wait := platform.Error(429, "Wait one minute before requesting another code.")
	if recent {
		return nil, wait
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return nil, err
	}
	code := fmt.Sprintf("%06d", n)
	// Bind each code to the browser's challenge, keeping both secrets out of SQLite.
	challenge := random(32)
	res, err := a.DB.ExecContext(ctx, `INSERT INTO pending_signups(email,name,password_hash,challenge_hash,code_hash,sent_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT(email) DO UPDATE SET
 name=excluded.name,password_hash=excluded.password_hash,challenge_hash=excluded.challenge_hash,
 code_hash=excluded.code_hash,sent_at=excluded.sent_at,remaining=5
 WHERE sent_at<=?`, d.Email, d.Name, derive(d.Password, random(16)), digest(challenge), digest(challenge+code), now, now-60)
	if err != nil {
		return nil, err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return nil, wait
	}
	if err = a.SendCode(d.Email, code); err != nil {
		_, cleanupErr := a.DB.Exec("DELETE FROM pending_signups WHERE challenge_hash=?", digest(challenge))
		if cleanupErr != nil {
			return nil, cleanupErr
		}
		return nil, platform.Error(503, "Could not send a verification email. Please try again later.")
	}
	return platform.Object{"challenge": challenge}, nil
}

func (a *Service) Verify(r *http.Request, _ platform.Principal) (any, error) {
	if err := a.origin(r, "student"); err != nil {
		return nil, err
	}
	var d struct{ Challenge, Code string }
	if platform.Decode(r, &d) != nil || len(d.Challenge) != 64 || len(d.Code) != 6 {
		return nil, platform.Invalid
	}
	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	invalid := platform.Error(422, "Invalid or expired code. Check the code or request a new one.")
	key := digest(d.Challenge)
	var expected string
	err = tx.QueryRow("SELECT code_hash FROM pending_signups WHERE challenge_hash=? AND sent_at>? AND remaining>0", key, a.Now()-signupLifetime).Scan(&expected)
	if err != nil {
		return nil, platform.Missing(err, invalid)
	}
	if subtle.ConstantTimeCompare([]byte(expected), []byte(digest(d.Challenge+d.Code))) != 1 {
		if _, err = tx.Exec("UPDATE pending_signups SET remaining=remaining-1 WHERE challenge_hash=?", key); err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, invalid
	}
	res, err := tx.Exec(`INSERT INTO users(name,email,password,role)
 SELECT name,email,password_hash,'student' FROM pending_signups WHERE challenge_hash=?
 ON CONFLICT(email) DO NOTHING`, key)
	if err != nil {
		return nil, err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return nil, platform.Error(409, "Email already registered")
	}
	if _, err = tx.Exec("DELETE FROM pending_signups WHERE challenge_hash=?", key); err != nil {
		return nil, err
	}
	return platform.Object{"verified": true}, tx.Commit()
}
