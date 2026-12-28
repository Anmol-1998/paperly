package config

import "testing"

func setMinimumEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://stationery:password@localhost/stationery")
	t.Setenv("APP_ENV", "staging")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("SHUTDOWN_TIMEOUT", "10s")
	t.Setenv("ADMIN_EMAIL", "")
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("PAYMENT_MODE", "manual")
}

func TestLoadReadsStoreAndShippingConfiguration(t *testing.T) {
	setMinimumEnvironment(t)
	t.Setenv("STORE_NAME", "Acme Stationery")
	t.Setenv("SUPPORT_EMAIL", "help@acme.example")
	t.Setenv("FREE_SHIPPING_THRESHOLD_MINOR", "150000")
	t.Setenv("SHIPPING_FLAT_RATE_MINOR", "9900")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.StoreName != "Acme Stationery" || cfg.SupportEmail != "help@acme.example" {
		t.Fatalf("store config = %#v", cfg)
	}
	if cfg.FreeShippingMinor != 150000 || cfg.ShippingFlatMinor != 9900 {
		t.Fatalf("shipping config = %d/%d", cfg.FreeShippingMinor, cfg.ShippingFlatMinor)
	}
}

func TestLoadRejectsInvalidEnvironmentAndShippingValues(t *testing.T) {
	setMinimumEnvironment(t)
	t.Setenv("APP_ENV", "prod")
	if _, err := Load(); err == nil {
		t.Fatal("Load() accepted invalid APP_ENV")
	}

	setMinimumEnvironment(t)
	t.Setenv("FREE_SHIPPING_THRESHOLD_MINOR", "not-a-number")
	if _, err := Load(); err == nil {
		t.Fatal("Load() accepted invalid shipping threshold")
	}

	t.Setenv("FREE_SHIPPING_THRESHOLD_MINOR", "")
	setMinimumEnvironment(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("SEED_DEMO_DATA", "true")
	if _, err := Load(); err == nil {
		t.Fatal("Load() accepted demo fixtures in production")
	}

	setMinimumEnvironment(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("SEED_DEMO_DATA", "false")
	if _, err := Load(); err == nil {
		t.Fatal("Load() accepted manual payments in production")
	}

	if _, err := LoadForMigration(); err != nil {
		t.Fatalf("LoadForMigration() rejected a production migration config: %v", err)
	}
}
