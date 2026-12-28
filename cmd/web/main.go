package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/anmol/stationery-commerce/internal/platform/config"
	"github.com/anmol/stationery-commerce/internal/platform/database"
	"github.com/anmol/stationery-commerce/internal/platform/httpserver"
)

func main() {
	// Orders, invoices and emails all use Indian time.
	time.Local = time.FixedZone("IST", 5*3600+1800)
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, cfg.DatabaseURL, database.QueryLog{Logger: logger, All: cfg.LogSQL})
	if err != nil {
		logger.Error("connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	if cfg.AdminEmail != "" {
		if err := database.EnsureAdmin(ctx, pool, cfg.AdminEmail, cfg.AdminPassword, cfg.AdminName); err != nil {
			logger.Error("bootstrap administrator", "error", err)
			os.Exit(1)
		}
	}

	app := httpserver.NewWithSiteConfig(logger, pool, cfg.SecureCookies, httpserver.SiteConfig{
		Name:              cfg.StoreName,
		Tagline:           cfg.StoreTagline,
		Description:       cfg.StoreDescription,
		SupportEmail:      cfg.SupportEmail,
		SupportHours:      cfg.SupportHours,
		BusinessName:      cfg.BusinessName,
		BusinessAddress:   cfg.BusinessAddress,
		StoreURL:          cfg.StoreURL,
		LegalLastUpdated:  cfg.LegalLastUpdated,
		FreeShippingMinor: cfg.FreeShippingMinor,
		ShippingFlatMinor: cfg.ShippingFlatMinor,
		PaymentMode:       cfg.PaymentMode,
		UnpaidHold:        cfg.UnpaidHold,
	})
	if cfg.PaymentMode == "razorpay" {
		app.UsePayments(httpserver.Razorpay{KeyID: cfg.RazorpayKeyID, KeySecret: cfg.RazorpaySecret, WebhookSecret: cfg.RazorpayWebhook, BaseURL: cfg.RazorpayAPIURL})
	}
	if cfg.SMTPHost != "" {
		app.UseMailer(httpserver.Mailer{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom})
	}
	if cfg.TrustProxy {
		app.TrustProxy()
	}
	if err := app.ReloadSettings(ctx); err != nil {
		logger.Error("load shop settings", "error", err)
		os.Exit(1)
	}
	go app.RunBackgroundJobs(ctx)

	server := &http.Server{
		Addr:              cfg.HTTPAddress,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown", "error", err)
		}
	}()

	logger.Info("web server starting", "address", cfg.HTTPAddress, "environment", cfg.Environment)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("serve HTTP", "error", err)
		os.Exit(1)
	}
}
