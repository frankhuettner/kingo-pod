package psql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// conn is the way to the server; the tests have their own.
type conn interface {
	// exec sends sql as one simple query, as psql does, and returns a
	// result for each statement; a failed statement's error is the last
	// result's.
	exec(ctx context.Context, sql string) []result
	// lost reports whether the connection went away.
	lost() bool
	info() connInfo
	close()
}

type connInfo struct{ db, user, host, port string }

// result is one statement's answer: columns and rows for a query, a tag
// such as "CREATE TABLE" for a command, or an error.
type result struct {
	cols  []column
	query bool        // rows came back (a SELECT), not only a tag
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

// dial connects as psql would: PG* variables (pgconn reads them), then the
// flags and arguments.
var dial = func(ctx context.Context, o options, errw io.Writer) (conn, error) {
	cs := ""
	if strings.Contains(o.db, "=") || strings.HasPrefix(o.db, "postgres://") || strings.HasPrefix(o.db, "postgresql://") {
		cs, o.db = o.db, ""
	}
	cfg, err := pgconn.ParseConfig(cs)
	if err != nil {
		return nil, err
	}
	if o.host != "" || o.port != "" {
		cfg.Fallbacks = nil
	}
	if o.host != "" {
		cfg.Host = o.host
	}
	if o.port != "" {
		p, err := strconv.ParseUint(o.port, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid port %q", o.port)
		}
		cfg.Port = uint16(p)
	}
	if o.user != "" {
		cfg.User = o.user
	}
	if o.db != "" {
		cfg.Database = o.db
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["application_name"] = "psql (kingo-pod)"
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		fmt.Fprintf(errw, "%s:  %s\n", n.Severity, n.Message)
	}
	pc, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &pgConn{pc: pc, cfg: cfg}, nil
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

type pgConn struct {
	pc  *pgconn.PgConn
	cfg *pgconn.Config
}

func (c *pgConn) exec(ctx context.Context, sql string) []result {
	mrr := c.pc.Exec(ctx, sql)
	var out []result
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
		out = append(out, r)
	}
	if err := mrr.Close(); err != nil && (len(out) == 0 || out[len(out)-1].err == nil) {
		out = append(out, result{err: err})
	}
	return out
}

func (c *pgConn) lost() bool { return c.pc.IsClosed() }

func (c *pgConn) info() connInfo {
	return connInfo{db: c.cfg.Database, user: c.cfg.User, host: c.cfg.Host, port: strconv.Itoa(int(c.cfg.Port))}
}

func (c *pgConn) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.pc.Close(ctx)
}
