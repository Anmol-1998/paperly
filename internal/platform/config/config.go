package config

import (
	"errors"
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment       string
	HTTPAddress       string
	DatabaseURL       string
	ShutdownTimeout   time.Duration
	SecureCookies     bool
	AdminEmail        string
	AdminPassword     string
	AdminName         string
	StoreName         string
	StoreTagline      string
	StoreDescription  string
	SupportEmail      string
	SupportHours      string
	BusinessName      string
	BusinessAddress   string
	StoreURL          string
	LegalLastUpdated  string
	FreeShippingMinor int64
	ShippingFlatMinor int64
	SeedDemoData      bool
	PaymentMode       string
	UnpaidHold        time.Duration
	RazorpayKeyID     string
	RazorpaySecret    string
	RazorpayWebhook   string
	RazorpayAPIURL    string
	SMTPHost          string
	SMTPPort          string
	SMTPUsername      string
	SMTPPassword      string
	SMTPFrom          string
	TrustProxy        bool
	LogSQL            bool
}

func Load() (Config, error) {
	return load(true)
}

// LoadForMigration validates database and migration settings without applying
// web-runtime gates such as the payment-provider production gate.
func LoadForMigration() (Config, error) {
	return load(false)
}

func load(validateRuntime bool) (Config, error) {
	timeout, err := time.ParseDuration(envOrDefault("SHUTDOWN_TIMEOUT", "10s"))
	if err != nil {
		return Config{}, fmt.Errorf("parse SHUTDOWN_TIMEOUT: %w", err)
	}
	if timeout <= 0 {
		return Config{}, errors.New("SHUTDOWN_TIMEOUT must be positive")
	}
	secureCookies, err := strconv.ParseBool(envOrDefault("COOKIE_SECURE", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("parse COOKIE_SECURE: %w", err)
	}
	environment := strings.ToLower(envOrDefault("APP_ENV", "development"))
	seedDemoData, err := strconv.ParseBool(envOrDefault("SEED_DEMO_DATA", fmt.Sprintf("%t", environment != "production")))
	if err != nil {
		return Config{}, fmt.Errorf("parse SEED_DEMO_DATA: %w", err)
	}
	paymentMode := strings.ToLower(envOrDefault("PAYMENT_MODE", "manual"))
	if validateRuntime && paymentMode != "manual" && paymentMode != "razorpay" {
		return Config{}, errors.New("PAYMENT_MODE must be manual or razorpay")
	}
	if validateRuntime && paymentMode == "razorpay" {
		for _, key := range []string{"RAZORPAY_KEY_ID", "RAZORPAY_KEY_SECRET", "RAZORPAY_WEBHOOK_SECRET"} {
			if os.Getenv(key) == "" {
				return Config{}, fmt.Errorf("%s is required when PAYMENT_MODE=razorpay", key)
			}
		}
		if environment != "development" && os.Getenv("RAZORPAY_API_URL") != "" {
			return Config{}, errors.New("RAZORPAY_API_URL is only for development tests")
		}
	}
	freeShippingMinor, err := intEnvOrDefault("FREE_SHIPPING_THRESHOLD_MINOR", 99900)
	if err != nil || freeShippingMinor < 0 {
		return Config{}, errors.New("FREE_SHIPPING_THRESHOLD_MINOR must be a non-negative integer")
	}
	shippingFlatMinor, err := intEnvOrDefault("SHIPPING_FLAT_RATE_MINOR", 7900)
	if err != nil || shippingFlatMinor < 0 {
		return Config{}, errors.New("SHIPPING_FLAT_RATE_MINOR must be a non-negative integer")
	}

	trustProxy, err := strconv.ParseBool(envOrDefault("TRUST_PROXY", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("parse TRUST_PROXY: %w", err)
	}
	logSQL, err := strconv.ParseBool(envOrDefault("LOG_SQL", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("parse LOG_SQL: %w", err)
	}
	unpaidHold, err := time.ParseDuration(envOrDefault("UNPAID_ORDER_HOLD", "24h"))
	if err != nil || unpaidHold <= 0 {
		return Config{}, errors.New("UNPAID_ORDER_HOLD must be a positive duration such as 24h")
	}

	cfg := Config{
		Environment:       environment,
		HTTPAddress:       envOrDefault("HTTP_ADDR", ":8080"),
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		ShutdownTimeout:   timeout,
		SecureCookies:     secureCookies,
		AdminEmail:        os.Getenv("ADMIN_EMAIL"),
		AdminPassword:     os.Getenv("ADMIN_PASSWORD"),
		AdminName:         envOrDefault("ADMIN_NAME", "Store Administrator"),
		StoreName:         envOrDefault("STORE_NAME", "Paperless"),
		StoreTagline:      envOrDefault("STORE_TAGLINE", "Diaries, 3D pouches and kits, personalised with your child’s name."),
		StoreDescription:  envOrDefault("STORE_DESCRIPTION", "Pouches, diaries and stationery kits for children."),
		SupportEmail:      envOrDefault("SUPPORT_EMAIL", "support@paperless.example"),
		SupportHours:      envOrDefault("SUPPORT_HOURS", "Mon–Sat, 9:00–18:00 IST"),
		BusinessName:      envOrDefault("BUSINESS_NAME", "Paperless Demo Store"),
		BusinessAddress:   envOrDefault("BUSINESS_ADDRESS", "Replace with the client’s registered business address before launch."),
		StoreURL:          envOrDefault("STORE_URL", "http://127.0.0.1:8080"),
		LegalLastUpdated:  envOrDefault("LEGAL_LAST_UPDATED", "30 August 2026"),
		FreeShippingMinor: freeShippingMinor,
		ShippingFlatMinor: shippingFlatMinor,
		SeedDemoData:      seedDemoData,
		PaymentMode:       paymentMode,
		UnpaidHold:        unpaidHold,
		RazorpayKeyID:     os.Getenv("RAZORPAY_KEY_ID"),
		RazorpaySecret:    os.Getenv("RAZORPAY_KEY_SECRET"),
		RazorpayWebhook:   os.Getenv("RAZORPAY_WEBHOOK_SECRET"),
		RazorpayAPIURL:    os.Getenv("RAZORPAY_API_URL"),
		SMTPHost:          os.Getenv("SMTP_HOST"),
		SMTPPort:          envOrDefault("SMTP_PORT", "587"),
		SMTPUsername:      os.Getenv("SMTP_USERNAME"),
		SMTPPassword:      os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:          os.Getenv("SMTP_FROM"),
		TrustProxy:        trustProxy,
		LogSQL:            logSQL,
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if cfg.Environment != "development" && cfg.Environment != "staging" && cfg.Environment != "production" {
		return Config{}, errors.New("APP_ENV must be development, staging, or production")
	}
	if strings.TrimSpace(cfg.StoreName) == "" || strings.TrimSpace(cfg.SupportEmail) == "" {
		return Config{}, errors.New("STORE_NAME and SUPPORT_EMAIL must not be blank")
	}
	if validateRuntime && cfg.Environment == "production" && !cfg.SecureCookies {
		return Config{}, errors.New("COOKIE_SECURE must be true in production")
	}
	if cfg.Environment == "production" && cfg.SeedDemoData {
		return Config{}, errors.New("SEED_DEMO_DATA must be false in production")
	}
	if validateRuntime && cfg.Environment == "production" && cfg.PaymentMode == "manual" {
		return Config{}, errors.New("PAYMENT_MODE=manual is not allowed in production; configure a verified payment integration first")
	}
	if validateRuntime && cfg.SMTPHost != "" {
		if parsed, err := mail.ParseAddress(cfg.SMTPFrom); err != nil || parsed.Address != cfg.SMTPFrom {
			return Config{}, errors.New("SMTP_FROM must be an email address when SMTP_HOST is set")
		}
	}
	if (cfg.AdminEmail == "") != (cfg.AdminPassword == "") {
		return Config{}, errors.New("ADMIN_EMAIL and ADMIN_PASSWORD must be set together")
	}
	if cfg.AdminPassword != "" && len(cfg.AdminPassword) < 12 {
		return Config{}, errors.New("ADMIN_PASSWORD must be at least 12 characters")
	}
	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func intEnvOrDefault(key string, fallback int64) (int64, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	return strconv.ParseInt(value, 10, 64)
}
