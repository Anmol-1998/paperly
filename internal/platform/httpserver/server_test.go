package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type readinessStub struct{ err error }

func (s readinessStub) Ping(context.Context) error { return s.err }

func TestHealth(t *testing.T) {
	server := newTestServer(readinessStub{})
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if response.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected X-Request-ID response header")
	}
}

func TestMetrics(t *testing.T) {
	server := newTestServer(readinessStub{})
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(response.Body.String(), "paperly_http_requests_total 1") {
		t.Fatalf("metrics body = %q", response.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	server := newTestServer(readinessStub{})
	server.secureCookies = true
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	for header := range map[string]bool{
		"Content-Security-Policy":   true,
		"Referrer-Policy":           true,
		"X-Content-Type-Options":    true,
		"X-Frame-Options":           true,
		"Permissions-Policy":        true,
		"Strict-Transport-Security": true,
	} {
		if response.Header().Get(header) == "" {
			t.Errorf("missing %s header", header)
		}
	}
}

func TestAuthorizationAndCSRFGuards(t *testing.T) {
	server := newTestServer(readinessStub{})
	reached := false
	protected := func(http.ResponseWriter, *http.Request) { reached = true }

	customerRequest := httptest.NewRequest(http.MethodGet, "/admin", nil)
	customerRequest = customerRequest.WithContext(context.WithValue(customerRequest.Context(), userKey, &User{Role: "customer"}))
	customerResponse := httptest.NewRecorder()
	server.requireAdmin(protected)(customerResponse, customerRequest)
	if customerResponse.Code != http.StatusForbidden || reached {
		t.Fatalf("customer admin access: status=%d reached=%t", customerResponse.Code, reached)
	}

	csrfRequest := httptest.NewRequest(http.MethodPost, "/cart/items", strings.NewReader("csrf_token=wrong"))
	csrfRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	csrfRequest = csrfRequest.WithContext(context.WithValue(csrfRequest.Context(), userKey, &User{CSRFToken: "correct"}))
	csrfResponse := httptest.NewRecorder()
	server.verifyCSRF(protected)(csrfResponse, csrfRequest)
	if csrfResponse.Code != http.StatusForbidden || reached {
		t.Fatalf("invalid CSRF: status=%d reached=%t", csrfResponse.Code, reached)
	}
}

func TestReadinessWhenDatabaseUnavailable(t *testing.T) {
	server := newTestServer(readinessStub{err: errors.New("database unavailable")})
	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestSafeNextRejectsExternalRedirect(t *testing.T) {
	for _, value := range []string{"https://example.com", "//example.com", `/\\example.com`, "", "\x00/orders"} {
		if got := safeNext(value); got != "/" {
			t.Fatalf("safeNext(%q) = %q, want /", value, got)
		}
	}
	if got := safeNext("/orders?recent=1"); got != "/orders?recent=1" {
		t.Fatalf("safe local path = %q", got)
	}
}

func TestWithQueryValuePreservesExistingQuery(t *testing.T) {
	if got := withQueryValue("/admin/products/1?tab=inventory", "saved", "1"); got != "/admin/products/1?saved=1&tab=inventory" {
		t.Fatalf("withQueryValue() = %q", got)
	}
	if got := withQueryValue("https://example.com", "saved", "1"); got != "/?saved=1" {
		t.Fatalf("external destination = %q", got)
	}
}

func TestCataloguePagination(t *testing.T) {
	for raw, want := range map[string]int{"": 1, "1": 1, "42": 42, "10000": 10000} {
		got, err := cataloguePage(raw)
		if err != nil || got != want {
			t.Fatalf("cataloguePage(%q) = %d, %v; want %d, nil", raw, got, err, want)
		}
	}
	for _, raw := range []string{"0", "-1", "abc", "10001"} {
		if _, err := cataloguePage(raw); err == nil {
			t.Fatalf("cataloguePage(%q) accepted invalid page", raw)
		}
	}
	if got := cataloguePageURL("gel pen", "pens", 3); got != "/?category=pens&page=3&q=gel+pen" {
		t.Fatalf("cataloguePageURL() = %q", got)
	}
}

func TestFirstLetter(t *testing.T) {
	for input, want := range map[string]string{"Paperly": "P", "  Acme Store  ": "A", "": "P", "आर्ट": "आ"} {
		if got := firstLetter(input); got != want {
			t.Fatalf("firstLetter(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestShippingFor(t *testing.T) {
	server := &Server{site: SiteConfig{FreeShippingMinor: 99900, ShippingFlatMinor: 7900}}
	for subtotal, want := range map[int64]int64{0: 0, 50000: 7900, 99900: 0, 150000: 0} {
		if got := server.shippingFor(subtotal); got != want {
			t.Fatalf("shippingFor(%d) = %d, want %d", subtotal, got, want)
		}
	}
}

func TestValidOrderTransition(t *testing.T) {
	for _, test := range []struct {
		current, requested string
		valid              bool
	}{
		{current: "placed", requested: "processing", valid: true},
		{current: "placed", requested: "cancelled", valid: true},
		{current: "processing", requested: "shipped", valid: true},
		{current: "shipped", requested: "delivered", valid: true},
		{current: "delivered", requested: "cancelled", valid: false},
		{current: "cancelled", requested: "placed", valid: false},
	} {
		if got := validOrderTransition(test.current, test.requested); got != test.valid {
			t.Fatalf("validOrderTransition(%q, %q) = %v, want %v", test.current, test.requested, got, test.valid)
		}
	}
}

func TestRegistrationValidation(t *testing.T) {
	if got := validateRegistration("Anmol Example", "anmol@example.com", "long-enough-password"); got != "" {
		t.Fatalf("valid registration rejected: %s", got)
	}
	if got := validateRegistration("A", "bad", "short"); got == "" {
		t.Fatal("invalid registration accepted")
	}
}

func TestRegistrationRejectsDisplayNameEmail(t *testing.T) {
	if got := validateRegistration("Anmol Example", "Anmol <anmol@example.com>", "long-enough-password"); got == "" {
		t.Fatal("display-name email accepted")
	}
}

func newTestServer(checker ReadinessChecker) *Server {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Server{logger: logger, ready: checker, templates: nil}
}

func TestFailedRequestIsLoggedWithItsReason(t *testing.T) {
	server := newTestServer(readinessStub{})
	var out strings.Builder
	server.logger = slog.New(slog.NewJSONHandler(&out, nil))
	page := server.requestContext(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Unable to load order", http.StatusInternalServerError)
	}))
	response := httptest.NewRecorder()
	page.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/orders/1", nil))

	for _, want := range []string{`"level":"ERROR"`, `"status":500`, `"reason":"Unable to load order"`, response.Header().Get("X-Request-ID")} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log %q lacks %q", out.String(), want)
		}
	}
	out.Reset()
	server.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if !strings.Contains(out.String(), `"level":"INFO"`) || !strings.Contains(out.String(), `"status":200`) {
		t.Errorf("log %q does not say that the request worked", out.String())
	}
}
