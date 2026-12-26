package httpserver

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMessageHeadersCannotBeInjected(t *testing.T) {
	raw := string(message("shop@example.com", "Shop\r\nBcc: x@example.com", "a@example.com", "Hi\r\nBcc: y@example.com ₹", strings.Repeat("नमस्ते ", 50), time.Now()))
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header.Get("Bcc") != "" || parsed.Header.Get("To") != "<a@example.com>" {
		t.Fatalf("headers = %v", parsed.Header)
	}
	for _, line := range strings.Split(raw, "\r\n") {
		if len(line) > 200 {
			t.Fatalf("line is too long: %d", len(line))
		}
	}
}

func TestVisitorAddressBehindProxy(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.2:5000"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.9")
	s := &Server{}
	if got := s.clientIP(r).String(); got != "10.0.0.2" {
		t.Fatalf("untrusted header was used: %s", got)
	}
	s.TrustProxy()
	if got := s.clientIP(r).String(); got != "203.0.113.9" {
		t.Fatalf("got %s", got)
	}
}

func TestPasswordResetWorksOnceAndSignsOut(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 1)
	server.templates = loadTemplates("../../../web/templates/*.html")
	ctx := context.Background()
	reset := func(token, password string) *httptest.ResponseRecorder {
		return serveAsUser(server.resetPassword, fixture.userID, http.MethodPost, "/", url.Values{"token": {token}, "password": {password}}, "")
	}
	for token, valid := range map[string]string{"good": "1 hour", "old": "-1 minute"} {
		hash := sha256.Sum256([]byte(token))
		if _, err := pool.Exec(ctx, `INSERT INTO password_resets(token_hash,user_id,expires_at) VALUES($1,$2,now()+$3::interval)`, hash[:], fixture.userID, valid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_sessions(user_id,token_hash,csrf_token,expires_at) VALUES($1,$2,'x',now()+interval '1 day')`, fixture.userID, []byte(itoa(fixture.userID))); err != nil {
		t.Fatal(err)
	}
	for _, attempt := range [][2]string{{"old", "long enough password"}, {"wrong", "long enough password"}, {"good", "short"}} {
		if got := reset(attempt[0], attempt[1]); got.Code != http.StatusOK {
			t.Fatalf("%v = %d", attempt, got.Code)
		}
	}
	if got := reset("good", "long enough password"); got.Code != done {
		t.Fatalf("reset = %d: %s", got.Code, got.Body)
	}
	if got := reset("good", "another long password"); got.Code != http.StatusOK {
		t.Fatalf("link worked twice: %d", got.Code)
	}
	var sessions int
	var hash string
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_sessions WHERE user_id=$1)::int,password_hash FROM users WHERE id=$1`, fixture.userID).Scan(&sessions, &hash); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || !strings.HasPrefix(hash, "$2a$") {
		t.Fatalf("sessions=%d hash=%.8s", sessions, hash)
	}
}
