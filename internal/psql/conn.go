package psql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

// conn is the way to the server; the tests have their own.
type conn interface {
	// exec sends sql as one simple query, as psql does, and hands each
	// statement's result to each as soon as it is complete; a failed
	// statement's error is the last result.
	exec(ctx context.Context, sql string, each func(result))
	// copyTo runs a COPY … TO STDOUT into w; copyFrom a COPY … FROM STDIN
	// from r. Both return the command's tag ("COPY 2").
	copyTo(ctx context.Context, w io.Writer, sql string) (string, error)
	copyFrom(ctx context.Context, r io.Reader, sql string) (string, error)
	// lost reports whether the connection went away.
	lost() bool
	close()
}

// result is one statement's answer: columns and rows for a query, a tag
// such as "CREATE TABLE", or an error.
type result struct {
	query bool // rows came back (a SELECT), not only a tag
	cols  []column
	rows  [][]*string // nil: NULL
	tag   string
	err   error
}

type column struct {
	name  string
	right bool // a number: psql aligns it right
}

// numeric are the types psql aligns right (print.c, column_type_alignment).
var numeric = map[uint32]bool{20: true, 21: true, 23: true, 26: true, 28: true, 29: true, 700: true, 701: true, 790: true, 1700: true, 5069: true}

// dial connects as psql does: the flags go where libpq reads its defaults,
// the PG* variables, so that a connection string in -d still wins, the
// password file is read for the right user, and pgconn tries TLS and then
// a plain connection, as sslmode=prefer says (the course's PostgreSQL has
// no TLS). A cancelled ctx sends the server a cancel request.
var dial = func(ctx context.Context, o options, notice func(*pgconn.PgError)) (conn, error) {
	cs := ""
	if strings.Contains(o.db, "=") || strings.HasPrefix(o.db, "postgres://") || strings.HasPrefix(o.db, "postgresql://") {
		cs, o.db = o.db, ""
	}
	for name, v := range map[string]string{"PGHOST": o.host, "PGPORT": o.port, "PGUSER": o.user, "PGDATABASE": o.db} {
		if v != "" {
			os.Setenv(name, v)
		}
	}
	cfg, err := pgconn.ParseConfig(cs)
	if err != nil {
		return nil, err
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	cfg.RuntimeParams["application_name"] = "psql (kingo-pod)"
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) { notice((*pgconn.PgError)(n)) }
	cfg.BuildContextWatcherHandler = func(pc *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: pc, DeadlineDelay: 5 * time.Second}
	}
	pc, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &pgConn{pc}, nil
}

// connError says a failed connection as psql does: "psql: error:
// connection to server at "127.0.0.1", port 7460 failed: FATAL:  …".
func connError(err error) string {
	var ce *pgconn.ConnectError
	var pe *pgconn.PgError
	var ne *net.OpError
	switch {
	case errors.As(err, &ce) && errors.As(err, &pe):
		return fmt.Sprintf("psql: error: connection to server at %q, port %d failed: %s:  %s", ce.Config.Host, ce.Config.Port, pe.Severity, pe.Message)
	case errors.As(err, &ce) && errors.As(err, &ne):
		// one line, though pgconn tried twice (with TLS and without)
		return fmt.Sprintf("psql: error: connection to server at %q, port %d failed: %v\n"+
			"\tIs the server running? The student starts the course's apps with: kp up", ce.Config.Host, ce.Config.Port, ne.Err)
	case errors.As(err, &ce):
		return fmt.Sprintf("psql: error: connection to server at %q, port %d failed: %v", ce.Config.Host, ce.Config.Port, errors.Unwrap(err))
	}
	return "psql: error: " + err.Error()
}

type pgConn struct{ pc *pgconn.PgConn }

func (c *pgConn) exec(ctx context.Context, sql string, each func(result)) {
	mrr := c.pc.Exec(ctx, sql)
	failed := false
	for mrr.NextResult() {
		rr := mrr.ResultReader()
		// the columns at once: pgconn reuses the slice
		r := result{query: rr.FieldDescriptions() != nil}
		for _, f := range rr.FieldDescriptions() {
			r.cols = append(r.cols, column{name: f.Name, right: numeric[f.DataTypeOID]})
		}
		for rr.NextRow() {
			row := make([]*string, len(rr.Values()))
			for i, v := range rr.Values() {
				if v != nil {
					s := string(v)
					row[i] = &s
				}
			}
			r.rows = append(r.rows, row)
		}
		tag, err := rr.Close()
		r.tag, r.err = tag.String(), err
		failed = err != nil
		each(r)
	}
	if err := mrr.Close(); err != nil && !failed {
		each(result{err: err})
	}
}

func (c *pgConn) copyTo(ctx context.Context, w io.Writer, sql string) (string, error) {
	tag, err := c.pc.CopyTo(ctx, w, sql)
	return tag.String(), err
}

func (c *pgConn) copyFrom(ctx context.Context, r io.Reader, sql string) (string, error) {
	tag, err := c.pc.CopyFrom(ctx, r, sql)
	return tag.String(), err
}

func (c *pgConn) lost() bool { return c.pc.IsClosed() }

func (c *pgConn) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.pc.Close(ctx)
}
