package httpserver

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

func (s *Server) renderReset(w http.ResponseWriter, r *http.Request, mode, message string) {
	// Keeps the secret link out of the Referer header.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "password_reset.html", pageData{Title: "Reset your password — " + s.cfg().Name, User: currentUser(r), Error: message, Data: map[string]any{"Mode": mode, "Token": r.FormValue("token"), "CanEmail": s.mailer.enabled()}})
}

func (s *Server) forgotPasswordPage(w http.ResponseWriter, r *http.Request) {
	s.renderReset(w, r, "ask", "")
}

func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r, "forgot", 5) {
		return
	}
	if !s.mailer.enabled() {
		s.renderReset(w, r, "ask", "")
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	token := randomHex(32)
	hash := sha256.Sum256([]byte(token))
	var userID int64
	err := s.db.QueryRow(r.Context(), `SELECT id FROM users WHERE email=$1 AND is_active AND NOT is_guest AND (SELECT count(*) FROM password_resets WHERE user_id=users.id AND created_at>now()-interval '1 hour')<3`, email).Scan(&userID)
	if err == nil && token != "" {
		if _, err = s.db.Exec(r.Context(), `INSERT INTO password_resets(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, hash[:], userID); err == nil {
			err = s.queueEmail(r.Context(), s.db, email, "Reset your password", "Use this link within one hour to choose a new password:\n\n"+s.cfg().StoreURL+"/reset-password?token="+token+"\n\nIf you did not ask for this, you can ignore this email.")
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.logger.Error("start password reset", "error", err)
	}
	// The answer is the same whether or not the account exists.
	s.renderReset(w, r, "sent", "")
}

func (s *Server) resetPasswordPage(w http.ResponseWriter, r *http.Request) {
	s.renderReset(w, r, "choose", "")
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r, "reset", 10) {
		return
	}
	password := r.FormValue("password")
	if len(password) < 12 || len(password) > 72 {
		s.renderReset(w, r, "choose", "Use 12 to 72 characters for your password.")
		return
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Unable to change password", http.StatusInternalServerError)
		return
	}
	ctx, token := r.Context(), sha256.Sum256([]byte(r.FormValue("token")))
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var userID int64
		var email string
		if err := tx.QueryRow(ctx, `DELETE FROM password_resets p USING users u WHERE p.token_hash=$1 AND p.expires_at>now() AND u.id=p.user_id AND u.is_active RETURNING u.id,u.email::text`, token[:]).Scan(&userID, &email); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2,updated_at=now() WHERE id=$1`, userID, string(hashed)); err != nil {
			return err
		}
		// Sign out everywhere and cancel any other reset links.
		if _, err := tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id=$1`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id=$1`, userID); err != nil {
			return err
		}
		return s.queueEmail(ctx, tx, email, "Your password was changed", "Your password was just changed and you were signed out everywhere. If this was not you, reset it again and contact "+s.cfg().SupportEmail+".")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.renderReset(w, r, "expired", "")
		return
	}
	if err != nil {
		s.logger.Error("reset password", "error", err)
		http.Error(w, "Unable to change password", http.StatusInternalServerError)
		return
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login?reset=1", http.StatusSeeOther)
}
