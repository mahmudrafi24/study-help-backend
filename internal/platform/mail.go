package platform

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"time"
)

// SendCode requires authenticated SMTP over STARTTLS unless explicitly testing locally.
func SendCode(to, code string) error {
	if os.Getenv("STUDY_OTP_CONSOLE") == "1" {
		log.Printf("Local signup code for %s: %s", to, code)
		return nil
	}
	host, user, password := os.Getenv("SMTP_HOST"), os.Getenv("SMTP_USER"), os.Getenv("SMTP_PASSWORD")
	from := Env("SMTP_FROM", user)
	addr, err := mail.ParseAddress(from)
	if host == "" || user == "" || password == "" || err != nil || addr.Address != from {
		log.Print("Configure SMTP_HOST, SMTP_USER, SMTP_PASSWORD and a valid SMTP_FROM for signup")
		return errors.New("SMTP not configured")
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, Env("SMTP_PORT", "587")), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if err = client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		return err
	}
	if err = client.Auth(smtp.PlainAuth("", user, password, host)); err != nil {
		return err
	}
	if err = client.Mail(from); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "From: StudyHelp <%s>\r\nTo: %s\r\nSubject: Verify your StudyHelp email\r\n\r\nYour StudyHelp verification code is %s. It expires in 10 minutes.\r\nIf you did not sign up, ignore this email.\r\n", from, to, code); err != nil {
		return err
	}
	return w.Close()
}
