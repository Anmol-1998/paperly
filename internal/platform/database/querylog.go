package database

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// QueryLog writes every SQL statement that fails to the log, with the line of
// Go that ran it. With All it writes every statement. The values sent with a
// statement are never written, because they hold customers' details.
type QueryLog struct {
	Logger *slog.Logger
	All    bool
}

type requestIDKey struct{}
type queryKey struct{}
type query struct {
	sql     string
	started time.Time
	callers [24]uintptr
	depth   int
}

// WithRequestID connects the queries made with this context to one page view.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func (l QueryLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q := &query{sql: data.SQL, started: time.Now()}
	q.depth = runtime.Callers(2, q.callers[:])
	return context.WithValue(ctx, queryKey{}, q)
}

func (l QueryLog) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	q, ok := ctx.Value(queryKey{}).(*query)
	// A cancelled query only means that the visitor left the page.
	failed := data.Err != nil && !errors.Is(data.Err, context.Canceled)
	if !ok || !failed && !l.All {
		return
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	fields := []any{"request_id", id, "at", q.at(), "sql", strings.Join(strings.Fields(q.sql), " "), "duration_ms", time.Since(q.started).Milliseconds()}
	if failed {
		l.Logger.WarnContext(ctx, "database query failed", append(fields, "error", data.Err)...)
		return
	}
	l.Logger.InfoContext(ctx, "database query", append(fields, "rows", data.CommandTag.RowsAffected())...)
}

// at is the nearest line of this project's own code, such as "place_order.go:39".
func (q *query) at() string {
	frames := runtime.CallersFrames(q.callers[:q.depth])
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.Function, "stationery-commerce/") {
			return filepath.Base(frame.File) + ":" + strconv.Itoa(frame.Line)
		}
		if !more {
			return ""
		}
	}
}
