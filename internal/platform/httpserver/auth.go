package httpserver

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

type pageData struct {
	Title, Description, Error, Success string
	User                               *User
	Site                               SiteConfig
	Data                               any
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	if u := currentUser(r); u != nil && !u.Guest {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, "auth.html", pageData{Title: "Create account — " + s.cfg().Name, Description: "Create your " + s.cfg().Name + " account", Data: map[string]any{"Mode": "register", "Next": safeNext(r.URL.Query().Get("next"))}})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r, "register", 5) {
		return
	}
	name := strings.TrimSpace(r.FormValue("full_name"))
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	password := r.FormValue("password")
	errMsg := validateRegistration(name, email, password)
	if errMsg != "" {
		s.render(w, "auth.html", pageData{Title: "Create account — " + s.cfg().Name, Error: errMsg, Data: map[string]any{"Mode": "register", "FullName": name, "Email": email, "Next": safeNext(r.FormValue("next"))}})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Unable to create account", 500)
		return
	}
	var userID int64
	err = s.db.QueryRow(r.Context(), `INSERT INTO users(email,password_hash,full_name) VALUES($1,$2,$3) RETURNING id`, email, string(hash), name).Scan(&userID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			s.render(w, "auth.html", pageData{Title: "Create account — " + s.cfg().Name, Error: "An account with that email already exists.", Data: map[string]any{"Mode": "register", "FullName": name, "Email": email}})
			return
		}
		s.logger.Error("register account", "error", err)
		http.Error(w, "Unable to create account", http.StatusInternalServerError)
		return
	}
	if err := s.bringGuest(r, userID); err != nil {
		s.logger.Error("move guest cart", "error", err)
		http.Error(w, "Your account is ready, but your cart could not be moved. Please sign in.", http.StatusInternalServerError)
		return
	}
	if err := s.createSession(w, r, userID); err != nil {
		s.logger.Error("create session", "error", err)
		http.Error(w, "Unable to sign in", 500)
		return
	}
	next := safeNext(r.FormValue("next"))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if u := currentUser(r); u != nil && !u.Guest {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	success := ""
	if r.URL.Query().Get("reset") != "" {
		success = "Your password is changed. Sign in with the new one."
	}
	s.render(w, "auth.html", pageData{Success: success, Title: "Welcome back — " + s.cfg().Name, Description: "Sign in to your " + s.cfg().Name + " account", Data: map[string]any{"Mode": "login", "Next": safeNext(r.URL.Query().Get("next"))}})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r, "login", 10) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	password := r.FormValue("password")
	var id int64
	var hash string
	var active bool
	err := s.db.QueryRow(r.Context(), `SELECT id,password_hash,is_active FROM users WHERE email=$1`, email).Scan(&id, &hash, &active)
	if err != nil || !active || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		time.Sleep(250 * time.Millisecond)
		s.render(w, "auth.html", pageData{Title: "Welcome back — " + s.cfg().Name, Error: "Email or password is incorrect.", Data: map[string]any{"Mode": "login", "Email": email, "Next": safeNext(r.FormValue("next"))}})
		return
	}
	if err := s.bringGuest(r, id); err != nil {
		s.logger.Error("move guest cart", "error", err)
		http.Error(w, "Unable to sign in", http.StatusInternalServerError)
		return
	}
	if err := s.createSession(w, r, id); err != nil {
		http.Error(w, "Unable to sign in", 500)
		return
	}
	http.Redirect(w, r, safeNext(r.FormValue("next")), http.StatusSeeOther)
}

// bringGuest keeps what someone did as a guest when they get a real account.
func (s *Server) bringGuest(r *http.Request, accountID int64) error {
	if u := currentUser(r); u != nil && u.Guest {
		return s.joinGuest(r.Context(), u.ID, accountID)
	}
	return nil
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token := randomHex(32)
	csrf := randomHex(32)
	if token == "" || csrf == "" {
		return errors.New("secure random source unavailable")
	}
	expires := time.Now().Add(7 * 24 * time.Hour)
	h := sha256.Sum256([]byte(token))
	_, err := s.db.Exec(r.Context(), `INSERT INTO user_sessions(user_id,token_hash,csrf_token,expires_at,user_agent,ip_address) VALUES($1,$2,$3,$4,$5,$6)`, userID, h[:], csrf, expires, r.UserAgent(), s.clientIP(r))
	if err == nil {
		s.setSessionCookie(w, token, expires)
	}
	return err
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("session"); err == nil {
		h := sha256.Sum256([]byte(c.Value))
		_, _ = s.db.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash=$1`, h[:])
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func validateRegistration(name, email, password string) string {
	if len(name) < 2 || len(name) > 100 {
		return "Enter your full name (2–100 characters)."
	}
	if !validEmail(email) {
		return "Enter a valid email address."
	}
	if len(password) < 12 {
		return "Use at least 12 characters for your password."
	}
	if len(password) > 72 {
		return "Password must be 72 characters or fewer."
	}
	return ""
}
