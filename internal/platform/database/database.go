package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func Open(ctx context.Context, databaseURL string, log QueryLog) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database configuration: %w", err)
	}
	config.ConnConfig.Tracer = log

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// RemoveDevelopmentFixtures prevents the intentionally broad development
// catalogue from reaching a production database. It refuses to delete fixture
// products once orders exist, making a misconfigured release fail closed.
func RemoveDevelopmentFixtures(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin fixture cleanup: %w", err)
	}
	defer tx.Rollback()
	var ordersExist bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM orders o JOIN order_items oi ON oi.order_id=o.id JOIN skus s ON s.id=oi.sku_id JOIN products p ON p.id=s.product_id WHERE p.slug LIKE 'demo-%' OR p.slug IN ('flair-v2-gel-pen','flair-writo-meter-jumbo','cello-butterflow-ball-pen','pilot-v7-hi-tecpoint','parker-vector-fountain-pen','apsara-platinum-pencil','nataraj-621-pencil','doms-zoom-ultimate-dark-pencil','camlin-grip-pro-mechanical-pencil','camlin-whiteboard-marker','luxor-highlighter','faber-castell-textliner-48','classmate-pulse-notebook','classmate-longbook','camlin-premio-optipaper-notebook','parker-quinkflow-refill','camlin-fountain-pen-ink','camlin-all-clear-eraser','nataraj-dust-free-eraser','apsara-long-point-sharpener','camlin-sharpz-sharpener','doms-colour-pencils','faber-castell-connector-pens','pidilite-fevistik-glue-stick','kangaro-hd-10d-stapler','post-it-notes-654'))`).Scan(&ordersExist); err != nil {
		return fmt.Errorf("check fixture orders: %w", err)
	}
	if ordersExist {
		return fmt.Errorf("development fixtures are referenced by orders")
	}
	const fixtureProducts = `('flair-v2-gel-pen','flair-writo-meter-jumbo','cello-butterflow-ball-pen','pilot-v7-hi-tecpoint','parker-vector-fountain-pen','apsara-platinum-pencil','nataraj-621-pencil','doms-zoom-ultimate-dark-pencil','camlin-grip-pro-mechanical-pencil','camlin-whiteboard-marker','luxor-highlighter','faber-castell-textliner-48','classmate-pulse-notebook','classmate-longbook','camlin-premio-optipaper-notebook','parker-quinkflow-refill','camlin-fountain-pen-ink','camlin-all-clear-eraser','nataraj-dust-free-eraser','apsara-long-point-sharpener','camlin-sharpz-sharpener','doms-colour-pencils','faber-castell-connector-pens','pidilite-fevistik-glue-stick','kangaro-hd-10d-stapler','post-it-notes-654')`
	if _, err := tx.ExecContext(ctx, `DELETE FROM products WHERE slug LIKE 'demo-%' OR slug IN `+fixtureProducts); err != nil {
		return fmt.Errorf("delete development products: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM brands WHERE slug='stationery-commerce-demo' OR slug LIKE 'development-brand-%'`); err != nil {
		return fmt.Errorf("delete development brands: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fixture cleanup: %w", err)
	}
	return nil
}

func EnsureAdmin(ctx context.Context, pool *pgxpool.Pool, email, password, name string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash administrator password: %w", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO users(email,password_hash,full_name,role) VALUES($1,$2,$3,'admin') ON CONFLICT(email) DO UPDATE SET role='admin',is_active=true`, strings.ToLower(strings.TrimSpace(email)), string(hash), strings.TrimSpace(name))
	if err != nil {
		return fmt.Errorf("ensure administrator: %w", err)
	}
	return nil
}
