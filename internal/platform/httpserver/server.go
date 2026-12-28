package httpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/anmol/stationery-commerce/internal/platform/database"
)

type ReadinessChecker interface{ Ping(context.Context) error }

type Server struct {
	logger        *slog.Logger
	ready         ReadinessChecker
	db            *pgxpool.Pool
	templates     *template.Template
	secureCookies bool
	site          SiteConfig
	payments      Razorpay
	mailer        Mailer
	trustProxy    bool
	live          atomic.Pointer[SiteConfig]
	requestCount  atomic.Uint64
	startedAt     time.Time
	authLimiter   attemptLimiter
}

type SiteConfig struct {
	Name              string
	Tagline           string
	Description       string
	SupportEmail      string
	SupportHours      string
	BusinessName      string
	BusinessAddress   string
	StoreURL          string
	FreeShippingMinor int64
	ShippingFlatMinor int64
	PaymentMode       string
	LegalLastUpdated  string
	UnpaidHold        time.Duration
	Headline          string
	Instagram         string
	Facebook          string
	Main, Soft, Pop   string
	Font              string
	LogoMedia         int64
	HeroMedia         int64
	SellerGSTIN       string
}

// HoldText describes the unpaid-order hold time for customers.
func (c SiteConfig) HoldText() string {
	if hours := int(c.UnpaidHold.Hours()); hours > 1 && c.UnpaidHold%time.Hour == 0 {
		return fmt.Sprintf("%d hours", hours)
	}
	return fmt.Sprintf("%d minutes", int(c.UnpaidHold.Minutes()))
}

func DefaultSiteConfig() SiteConfig {
	return SiteConfig{
		Name:              "Paperless",
		Tagline:           "Diaries, 3D pouches and kits, personalised with your child’s name.",
		Description:       "Pouches, diaries and stationery kits for children.",
		SupportEmail:      "support@paperless.example",
		SupportHours:      "Mon–Sat, 9:00–18:00 IST",
		BusinessName:      "Paperless Demo Store",
		BusinessAddress:   "Replace with the client’s registered business address before launch.",
		StoreURL:          "http://127.0.0.1:8080",
		FreeShippingMinor: 99900,
		ShippingFlatMinor: 7900,
		PaymentMode:       "manual",
		LegalLastUpdated:  "30 August 2026",
		UnpaidHold:        24 * time.Hour,
		Headline:          "Stationery that makes school fun",
		Main:              "#5b2a9d",
		Soft:              "#ffd3e6",
		Pop:               "#ffd23f",
		Font:              "round",
	}
}

type User struct {
	ID                               int64
	Email, FullName, Role, CSRFToken string
	CompanyID                        *int64
	Business                         bool // An approved business account.
	Guest                            bool // Shopping without an account.
}
type contextKey string

const userKey contextKey = "user"

func New(logger *slog.Logger, db *pgxpool.Pool, secureCookies bool) *Server {
	return NewWithSiteConfig(logger, db, secureCookies, DefaultSiteConfig())
}

func NewWithSiteConfig(logger *slog.Logger, db *pgxpool.Pool, secureCookies bool, site SiteConfig) *Server {
	defaults := DefaultSiteConfig()
	if site.Name == "" {
		site.Name = defaults.Name
	}
	if site.Tagline == "" {
		site.Tagline = defaults.Tagline
	}
	if site.Description == "" {
		site.Description = defaults.Description
	}
	if site.SupportEmail == "" {
		site.SupportEmail = defaults.SupportEmail
	}
	if site.SupportHours == "" {
		site.SupportHours = defaults.SupportHours
	}
	if site.BusinessName == "" {
		site.BusinessName = defaults.BusinessName
	}
	if site.BusinessAddress == "" {
		site.BusinessAddress = defaults.BusinessAddress
	}
	if site.StoreURL == "" {
		site.StoreURL = defaults.StoreURL
	}
	if site.PaymentMode == "" {
		site.PaymentMode = defaults.PaymentMode
	}
	if site.UnpaidHold <= 0 {
		site.UnpaidHold = defaults.UnpaidHold
	}
	if site.LegalLastUpdated == "" {
		site.LegalLastUpdated = defaults.LegalLastUpdated
	}
	site.Headline, site.Font = defaults.Headline, defaults.Font
	site.Main, site.Soft, site.Pop = defaults.Main, defaults.Soft, defaults.Pop
	return &Server{logger: logger, ready: db, db: db, secureCookies: secureCookies,
		site:      site,
		startedAt: time.Now(),
		templates: loadTemplates("web/templates/*.html")}
}

func loadTemplates(pattern string) *template.Template {
	funcs := template.FuncMap{
		"money":       formatMoney,
		"rupees":      rupees,
		"states":      stateOptions,
		"counter":     func(email string) bool { return email == counterEmail },
		"rate":        func(bp *int) string { return rupees(int64(*bp)) },
		"initials":    initials,
		"firstLetter": firstLetter,
		"split":       strings.Split,
		"stars":       stars,
	}
	return template.Must(template.New("").Funcs(funcs).ParseGlob(pattern))
}

// UseMailer switches on emails.
func (s *Server) UseMailer(m Mailer) { s.mailer = m }

// TrustProxy reads the visitor's address from the X-Forwarded-For header. Use it
// only when every request comes through a reverse proxy that sets the header.
func (s *Server) TrustProxy() { s.trustProxy = true }

// UsePayments switches on online payments.
func (s *Server) UsePayments(p Razorpay) { s.payments = p }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.readiness)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("web/static"))))
	mux.HandleFunc("GET /theme.css", s.themeCSS)
	mux.HandleFunc("GET /media/{id}", s.mediaFile)
	mux.HandleFunc("GET /feedback", s.feedbackPage)
	mux.HandleFunc("POST /feedback", s.feedbackSend)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /products/{slug}", s.productDetail)
	mux.HandleFunc("GET /privacy", s.privacy)
	mux.HandleFunc("GET /terms", s.terms)
	mux.HandleFunc("GET /shipping-returns", s.shippingReturns)
	mux.HandleFunc("GET /contact", s.contact)
	mux.HandleFunc("GET /register", s.registerPage)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /forgot-password", s.forgotPasswordPage)
	mux.HandleFunc("POST /forgot-password", s.forgotPassword)
	mux.HandleFunc("GET /reset-password", s.resetPasswordPage)
	mux.HandleFunc("POST /reset-password", s.resetPassword)
	mux.HandleFunc("POST /logout", s.requireUser(s.verifyCSRF(s.logout)))
	mux.HandleFunc("GET /cart", s.cartPage)
	mux.HandleFunc("POST /cart/items", s.allowGuest(s.addCartItem))
	mux.HandleFunc("POST /cart/coupon", s.requireUser(s.verifyCSRF(s.cartCoupon)))
	mux.HandleFunc("POST /products/{slug}/review", s.requireUser(s.verifyCSRF(s.reviewSend)))
	mux.HandleFunc("GET /orders/{number}/open", s.openGuestOrder)
	mux.HandleFunc("POST /cart/items/{skuID}", s.requireUser(s.verifyCSRF(s.updateCartItem)))
	mux.HandleFunc("GET /checkout", s.requireUser(s.checkoutPage))
	mux.HandleFunc("POST /checkout", s.requireUser(s.verifyCSRF(s.checkout)))
	mux.HandleFunc("GET /orders", s.requireUser(s.ordersPage))
	mux.HandleFunc("GET /orders/{number}", s.requireUser(s.orderDetail))
	mux.HandleFunc("POST /orders/{number}/cancel", s.requireUser(s.verifyCSRF(s.cancelOrder)))
	mux.HandleFunc("GET /orders/{number}/pay", s.requireUser(s.payPage))
	mux.HandleFunc("POST /orders/{number}/paid", s.requireUser(s.verifyCSRF(s.payReturn)))
	mux.HandleFunc("POST /webhooks/razorpay", s.paymentWebhook)
	mux.HandleFunc("POST /admin/orders/{number}/refund-online", s.requireAdmin(s.verifyCSRF(s.adminRefundOnline)))
	mux.HandleFunc("POST /orders/{number}/request-cod", s.requireUser(s.verifyCSRF(s.requestCOD)))
	mux.HandleFunc("GET /admin", s.requireAdmin(s.adminDashboard))
	mux.HandleFunc("GET /admin/products", s.requireAdmin(s.adminProducts))
	mux.HandleFunc("GET /admin/orders", s.requireAdmin(s.adminOrders))
	mux.HandleFunc("GET /admin/orders/{number}", s.requireAdmin(s.adminOrderDetail))
	mux.HandleFunc("POST /admin/orders/{number}", s.requireAdmin(s.verifyCSRF(s.adminOrderUpdate)))
	mux.HandleFunc("POST /admin/orders/{number}/{action}", s.requireAdmin(s.verifyCSRF(s.adminOrderAction)))
	mux.HandleFunc("GET /admin/products/new", s.requireAdmin(s.adminProductNew))
	mux.HandleFunc("POST /admin/products", s.requireAdmin(s.verifyCSRF(s.adminProductCreate)))
	mux.HandleFunc("GET /admin/products/{id}", s.requireAdmin(s.adminProductEdit))
	mux.HandleFunc("POST /admin/products/{id}", s.requireAdmin(s.verifyCSRF(s.adminProductUpdate)))
	mux.HandleFunc("POST /admin/products/{id}/delete", s.requireAdmin(s.verifyCSRF(s.adminProductDelete)))
	mux.HandleFunc("POST /admin/options/{skuID}", s.requireAdmin(s.verifyCSRF(s.adminOptionUpdate)))
	mux.HandleFunc("GET /admin/orders/new", s.requireAdmin(s.adminOrderNew))
	mux.HandleFunc("POST /admin/orders", s.requireAdmin(s.verifyCSRF(s.adminOrderCreate)))
	mux.HandleFunc("POST /admin/orders/{number}/delivery", s.requireAdmin(s.verifyCSRF(s.adminOrderDelivery)))
	mux.HandleFunc("POST /admin/products/{id}/image", s.requireAdmin(s.verifyCSRF(s.adminProductImage)))
	mux.HandleFunc("POST /admin/products/{id}/variants", s.requireAdmin(s.verifyCSRF(s.adminVariantCreate)))
	mux.HandleFunc("GET /business", s.requireAccount(s.businessPage))
	mux.HandleFunc("POST /business", s.requireAccount(s.verifyCSRF(s.businessApply)))
	mux.HandleFunc("GET /orders/{number}/invoice", s.requireUser(s.invoicePage))
	mux.HandleFunc("GET /orders/{number}/credit-note", s.requireUser(s.creditNotePage))
	mux.HandleFunc("POST /admin/orders/{number}/invoice", s.requireAdmin(s.verifyCSRF(s.adminInvoiceCreate)))
	mux.HandleFunc("POST /admin/orders/{number}/credit-note", s.requireAdmin(s.verifyCSRF(s.adminCreditNoteCreate)))
	mux.HandleFunc("GET /admin/coupons", s.requireAdmin(s.adminCoupons))
	mux.HandleFunc("POST /admin/coupons", s.requireAdmin(s.verifyCSRF(s.adminCouponCreate)))
	mux.HandleFunc("POST /admin/coupons/{id}", s.requireAdmin(s.verifyCSRF(s.adminCouponSwitch)))
	mux.HandleFunc("GET /admin/reviews", s.requireAdmin(s.adminReviews))
	mux.HandleFunc("POST /admin/reviews/{id}", s.requireAdmin(s.verifyCSRF(s.adminReviewDecide)))
	mux.HandleFunc("GET /admin/businesses", s.requireAdmin(s.adminBusinesses))
	mux.HandleFunc("POST /admin/businesses/{id}", s.requireAdmin(s.verifyCSRF(s.adminBusinessDecide)))
	mux.HandleFunc("GET /admin/settings", s.requireAdmin(s.adminSettingsPage))
	mux.HandleFunc("POST /admin/settings", s.requireAdmin(s.verifyCSRF(s.adminSettingsSave)))
	mux.HandleFunc("POST /admin/settings/{slot}/image", s.requireAdmin(s.verifyCSRF(s.adminSettingsImage)))
	mux.HandleFunc("GET /admin/lists", s.requireAdmin(s.adminLists))
	mux.HandleFunc("POST /admin/lists/{list}", s.requireAdmin(s.verifyCSRF(s.adminListSave)))
	mux.HandleFunc("GET /admin/customers", s.requireAdmin(s.adminCustomers))
	mux.HandleFunc("GET /admin/feedback", s.requireAdmin(s.adminFeedback))
	mux.HandleFunc("POST /admin/inventory/{skuID}", s.requireAdmin(s.verifyCSRF(s.adminInventoryUpdate)))
	return s.securityHeaders(s.requestContext(s.bodyLimit(s.loadUser(mux))))
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.ready.Ping(ctx); err != nil {
		s.logger.WarnContext(ctx, "readiness check failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	if p, ok := data.(pageData); ok {
		p.Site = s.cfg()
		data = p
	}
	var output bytes.Buffer
	if err := s.templates.ExecuteTemplate(&output, name, data); err != nil {
		s.logger.Error("render template", "template", name, "error", err)
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = output.WriteTo(w)
}
func currentUser(r *http.Request) *User { u, _ := r.Context().Value(userKey).(*User); return u }
func (s *Server) loadUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("session")
		if err == nil && c.Value != "" && s.db != nil {
			h := sha256.Sum256([]byte(c.Value))
			u := &User{}
			err = s.db.QueryRow(r.Context(), `SELECT u.id,u.email::text,u.full_name,u.role,ss.csrf_token,u.company_id,COALESCE(c.status='approved',false),u.is_guest FROM user_sessions ss JOIN users u ON u.id=ss.user_id LEFT JOIN companies c ON c.id=u.company_id WHERE ss.token_hash=$1 AND ss.expires_at>now() AND u.is_active`, h[:]).Scan(&u.ID, &u.Email, &u.FullName, &u.Role, &u.CSRFToken, &u.CompanyID, &u.Business, &u.Guest)
			if err == nil {
				r = r.WithContext(context.WithValue(r.Context(), userKey, u))
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) == nil {
			http.Redirect(w, r, "/login?next="+safeNext(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != "admin" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}
func (s *Server) verifyCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u == nil || r.FormValue("csrf_token") == "" || r.FormValue("csrf_token") != u.CSRFToken {
			http.Error(w, "Invalid security token. Refresh and try again.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if s.secureCookies {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			limit := int64(1 << 20)
			if strings.HasPrefix(r.URL.Path, "/admin/") && strings.HasSuffix(r.URL.Path, "/image") {
				limit = maxUploadBytes + 1<<20
				// A photo from a phone can take longer than an ordinary request.
				_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
			}
			r.Body = http.MaxBytesReader(withoutLog(w), r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) requestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" || len(requestID) > 128 || strings.ContainsAny(requestID, "\r\n") {
			requestID = randomHex(16)
		}
		w.Header().Set("X-Request-ID", requestID)
		s.requestCount.Add(1)
		started := time.Now()
		logged := &loggedResponse{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(logged, r.WithContext(database.WithRequestID(r.Context(), requestID)))
		fields := []any{"request_id", requestID, "method", r.Method, "path", r.URL.Path, "status", logged.status, "duration_ms", time.Since(started).Milliseconds()}
		if logged.status >= 500 {
			s.logger.ErrorContext(r.Context(), "http request", append(fields, "reason", logged.reason)...)
			return
		}
		s.logger.InfoContext(r.Context(), "http request", fields...)
	})
}
func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: "session", Value: token, Path: "/", HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: int(time.Until(expires).Seconds())})
}
func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "session", Path: "/", HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteLaxMode, Expires: time.Unix(1, 0), MaxAge: -1})
}
func (s *Server) clientIP(r *http.Request) net.IP {
	if s.trustProxy {
		// The proxy adds the address it saw at the end. Anything before that was
		// sent by the visitor and cannot be trusted.
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}
func safeNext(v string) string {
	if v == "" || strings.Contains(v, "\\") {
		return "/"
	}
	parsed, err := url.Parse(v)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") {
		return "/"
	}
	return parsed.RequestURI()
}
func withQueryValue(destination, key, value string) string {
	parsed, err := url.Parse(safeNext(destination))
	if err != nil {
		return "/"
	}
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	return parsed.RequestURI()
}
func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func initials(v string) string {
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return "?"
	}
	out := string([]rune(fields[0])[0])
	if len(fields) > 1 {
		out += string([]rune(fields[len(fields)-1])[0])
	}
	return strings.ToUpper(out)
}
func firstLetter(v string) string {
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return "P"
	}
	runes := []rune(fields[0])
	if len(runes) == 0 {
		return "P"
	}
	return strings.ToUpper(string(runes[0]))
}
func parseID(v string) (int64, error) {
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 1 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
