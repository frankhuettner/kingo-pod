package apps

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The course's data for classroom (Skizze, "Kurs machen": course-data/):
// .sql files that kingo runs, then .csv files it loads into the table of
// their name, each in the order of their names. kingo loads it when
// classroom is made, at the first start of the apps and when the student
// starts the course data anew; a new version waits for kingo update.

// CSVTable is the table a .csv file of course-data/ goes into: mails.csv
// into public.mails, mail.inbox.csv into mail.inbox. ok is false for a
// name that is no such table: names of a to z, 0 to 9 and _, at most 63
// characters each, as PostgreSQL takes them without quotes.
func CSVTable(file string) (schema, table string, ok bool) {
	base, found := strings.CutSuffix(file, ".csv")
	if !found {
		return "", "", false
	}
	schema, table, two := strings.Cut(base, ".")
	if !two {
		schema, table = "public", base
	}
	return schema, table, identifier(schema) && identifier(table)
}

// identifier says whether s is a name PostgreSQL takes as it is.
func identifier(s string) bool {
	if s == "" || len(s) > 63 || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// DataFiles are the files of the course data in dir (course-data/ of a
// course as kingo keeps it), in the order kingo loads them: the .sql files
// by name, then the .csv files by name. None when dir is "" or missing.
func DataFiles(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sql, csv []string
	for _, e := range entries {
		switch name := e.Name(); {
		case !e.Type().IsRegular():
		case strings.HasSuffix(name, ".sql"):
			sql = append(sql, name)
		case strings.HasSuffix(name, ".csv"):
			csv = append(csv, name)
		}
	}
	slices.Sort(sql)
	slices.Sort(csv)
	return append(sql, csv...), nil
}

// DataSum is the sum of the course data in dir: two versions of a course
// with the same bring the same tables. "" when it has none.
func DataSum(dir string) (string, error) {
	files, err := DataFiles(dir)
	if err != nil || len(files) == 0 {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	h := sha256.New()
	for _, f := range files {
		sum, _, err := fsx.HashIn(root, f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %s\n", f, sum)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// psql runs psql as kingo in PostgreSQL's container, in the database db,
// with what in gives as its input; it stops at the first error.
func (m *Manager) psql(ctx context.Context, c Course, db string, in io.Reader, args ...string) ([]byte, error) {
	return output(ctx, m.Podman, in, slices.Concat([]string{"exec", "-i", c.Container("postgres"), "psql", "-U", "kingo", "-d", db, "-v", "ON_ERROR_STOP=1", "-q"}, args)...)
}

// hasDatabase reports whether PostgreSQL has the database db.
func (m *Manager) hasDatabase(ctx context.Context, c Course, db string) (bool, error) {
	out, err := m.psql(ctx, c, "postgres", nil, "-At", "-c", "SELECT 1 FROM pg_database WHERE datname = "+quoteLiteral(db))
	return strings.TrimSpace(string(out)) == "1", err
}

// loadingMark is the comment on a database while kingo loads the course
// data into it. One that still has it was cut off (Ctrl-C, a kingo that
// stopped): the next start loads it anew (code review of step 4).
const loadingMark = "kingo-pod: loading the course data"

// loadCourseData loads the course data into the database db, which is
// new: classroom, or the one that takes its place. If a file fails, db
// goes again: a new start loads it anew rather than into half of it.
func (m *Manager) loadCourseData(ctx context.Context, c Course, db string) error {
	files, err := DataFiles(c.Data)
	if err != nil || len(files) == 0 {
		return err
	}
	if err := m.markDatabase(ctx, c, db, quoteLiteral(loadingMark)); err != nil {
		return err
	}
	m.say("kingo-pod is loading the course data into the database classroom …")
	for _, f := range files {
		if err := m.loadOne(ctx, c, db, f); err != nil {
			m.dropDatabase(ctx, c, db)
			return fmt.Errorf("the file %s/%s did not load: %w", filepath.Base(c.Data), f, err)
		}
	}
	return m.markDatabase(ctx, c, db, "NULL")
}

// markDatabase sets the comment on the database db to the SQL value v.
func (m *Manager) markDatabase(ctx context.Context, c Course, db, v string) error {
	_, err := m.psql(ctx, c, "postgres", nil, "-c", "COMMENT ON DATABASE "+quoteIdent(db)+" IS "+v)
	return err
}

// cutOff reports whether a load of the course data into db was cut off:
// its mark is still on it.
func (m *Manager) cutOff(ctx context.Context, c Course, db string) (bool, error) {
	out, err := m.psql(ctx, c, "postgres", nil, "-At", "-c",
		"SELECT 1 FROM pg_database WHERE shobj_description(oid, 'pg_database') = "+quoteLiteral(loadingMark)+" AND datname = "+quoteLiteral(db))
	return strings.TrimSpace(string(out)) == "1", err
}

// PsqlCommand is the first line of the SQL in r that starts with a
// backslash: psql runs it as a command of its own (\c n8n, \! …), not as
// SQL; 0 for none. Course data runs SQL only (Frank, 2 Dec, on the code
// review of 4g); a backslash later in a line is not checked.
func PsqlCommand(r io.Reader) (int, error) {
	s := bufio.NewScanner(r)
	s.Buffer(nil, 64<<20)
	for n := 1; s.Scan(); n++ {
		if strings.HasPrefix(strings.TrimLeft(s.Text(), " \t"), `\`) {
			return n, nil
		}
	}
	return 0, s.Err()
}

// loadOne runs the .sql file name of the course data in the database db,
// or loads the .csv file into its table, with the columns its first line
// names.
func (m *Manager) loadOne(ctx context.Context, c Course, db, name string) error {
	f, err := os.Open(filepath.Join(c.Data, name))
	if err != nil {
		return err
	}
	defer f.Close()
	var args []string
	if strings.HasSuffix(name, ".sql") {
		n, err := PsqlCommand(f)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("line %d starts with \\. That makes it a command of psql, but course data runs only SQL", n)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if strings.HasSuffix(name, ".csv") {
		schema, table, ok := CSVTable(name)
		if !ok {
			return errors.New("its name does not say which table it goes into")
		}
		r := bufio.NewReader(f)
		if bom, _ := r.Peek(3); string(bom) == "\xef\xbb\xbf" { // Excel's
			r.Discard(3)
		}
		head, err := csv.NewReader(r).Read()
		if err != nil {
			return fmt.Errorf("kingo-pod cannot read its first line: %w", err)
		}
		cols := make([]string, len(head))
		for i, h := range head {
			if h = strings.TrimSpace(h); h == "" {
				return fmt.Errorf("column %d of its first line has no name", i+1)
			}
			// in lower case, as PostgreSQL takes names without quotes: a
			// header of Excel's ("Name") fits CREATE TABLE … (name …)
			cols[i] = quoteIdent(strings.ToLower(h))
		}
		args = []string{"-c", fmt.Sprintf("COPY %s.%s (%s) FROM STDIN WITH (FORMAT csv, HEADER true, ENCODING 'UTF8')",
			quoteIdent(schema), quoteIdent(table), strings.Join(cols, ", "))}
		if _, err := f.Seek(0, io.SeekStart); err != nil { // psql reads the first line too
			return err
		}
	}
	_, err = m.psql(ctx, c, db, f, args...)
	var perr *PodmanError
	if errors.As(err, &perr) && perr.Said != "" {
		return errors.New(perr.Said)
	}
	return err
}

// quoteIdent puts a name in double quotes for SQL.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// quoteLiteral puts a string in single quotes for SQL.
func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// dropSQL deletes the database db, also while something is connected.
func dropSQL(db string) string { return "DROP DATABASE IF EXISTS " + quoteIdent(db) + " WITH (FORCE)" }

// dropDatabase deletes the database db (dropSQL).
func (m *Manager) dropDatabase(ctx context.Context, c Course, db string) error {
	_, err := m.psql(ctx, c, "postgres", nil, "-c", dropSQL(db))
	return err
}
