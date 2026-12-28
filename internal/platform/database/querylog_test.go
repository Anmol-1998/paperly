package database

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestQueryLogNamesTheFailingLineWithoutValues(t *testing.T) {
	run := func(all bool, err error) string {
		var out bytes.Buffer
		l := QueryLog{Logger: slog.New(slog.NewJSONHandler(&out, nil)), All: all}
		ctx := l.TraceQueryStart(WithRequestID(context.Background(), "abc"), nil,
			pgx.TraceQueryStartData{SQL: "SELECT id\n\tFROM users WHERE email=$1", Args: []any{"asha@example.com"}})
		l.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: err})
		return out.String()
	}
	failed := run(false, errors.New("relation does not exist"))
	for _, want := range []string{`"request_id":"abc"`, `"at":"querylog_test.go:`, `"sql":"SELECT id FROM users WHERE email=$1"`, "relation does not exist"} {
		if !strings.Contains(failed, want) {
			t.Errorf("log %q lacks %q", failed, want)
		}
	}
	if strings.Contains(failed, "asha") {
		t.Errorf("log holds a customer's details: %q", failed)
	}
	if got := run(false, nil) + run(false, context.Canceled); got != "" {
		t.Errorf("logged a query that did not fail: %q", got)
	}
	if !strings.Contains(run(true, nil), "database query") {
		t.Error("All did not log a query that worked")
	}
}
