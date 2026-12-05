// Package cvecorpus manages public CVE reference data separately from task and
// knowledge records. Reference matches are never target verification evidence.
package cvecorpus

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type Entry struct {
	ID          string   `json:"id"`
	Year        int      `json:"year"`
	Vendor      string   `json:"vendor,omitempty"`
	Products    string   `json:"products,omitempty"`
	Published   string   `json:"published,omitempty"`
	Description string   `json:"description"`
	Refs        []string `json:"refs"`
}
type Options struct {
	Query, Vendor, Product string
	Year, Limit, Offset    int
}
type Statistics struct {
	Total       int         `json:"total"`
	Years       map[int]int `json:"years"`
	LastSuccess string      `json:"last_success,omitempty"`
}

func open(path string, write bool) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("_pragma", "busy_timeout(5000)")
	if !write {
		q.Set("mode", "ro")
	}
	u.RawQuery = q.Encode()
	d, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	return d, nil
}

// Prepare creates a managed copy once. The optional offline seed is never opened
// for writing. Publish by link prevents racing initializers overwriting a corpus.
func Prepare(ctx context.Context, path, seed string) error {
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("managed CVE path is not a regular file")
		}
		return initialize(ctx, path)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cve-seed-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if seed != "" {
		in, e := os.Open(seed)
		if e != nil {
			f.Close()
			return e
		}
		st, e := in.Stat()
		if e != nil || !st.Mode().IsRegular() {
			in.Close()
			f.Close()
			return fmt.Errorf("invalid offline CVE seed")
		}
		_, e = io.Copy(f, &contextReader{ctx: ctx, r: in})
		in.Close()
		if e != nil {
			f.Close()
			return e
		}
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Validate and initialize before publication. A cancelled or invalid seed must
	// not hide the original offline corpus behind a broken managed path.
	if err = initialize(ctx, tmp); err != nil {
		return err
	}
	if err = os.Link(tmp, path); err != nil {
		if !os.IsExist(err) {
			return err
		}
		return Prepare(ctx, path, "")
	}
	return nil
}

func initialize(ctx context.Context, path string) error {
	d, err := open(path, true)
	if err != nil {
		return err
	}
	defer d.Close()
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// These extension tables only exist in the managed SQLite copy. Validate the
	// FTS shape before installing triggers so unrelated imports fail closed.
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS cve(id TEXT PRIMARY KEY,year INTEGER NOT NULL,vendor TEXT NOT NULL DEFAULT '',products TEXT NOT NULL DEFAULT '',published TEXT NOT NULL DEFAULT '',desc TEXT NOT NULL DEFAULT '',refs TEXT NOT NULL DEFAULT '[]');
 CREATE UNIQUE INDEX IF NOT EXISTS openai_cve_id ON cve(id);
 CREATE VIRTUAL TABLE IF NOT EXISTS cve_fts USING fts5(id,vendor,products,desc,content='cve',content_rowid='rowid');
 CREATE TABLE IF NOT EXISTS openai_cve_sync(key TEXT PRIMARY KEY,value TEXT NOT NULL);`)
	if err != nil {
		return fmt.Errorf("initialize managed CVE corpus: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `SELECT id,vendor,products,desc FROM cve_fts LIMIT 0`); err != nil {
		return fmt.Errorf("unsupported CVE index: %w", err)
	}
	var triggers int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='trigger' AND tbl_name='cve' AND lower(sql) LIKE '%cve_fts%'`).Scan(&triggers); err != nil {
		return err
	}
	if triggers == 0 {
		_, err = tx.ExecContext(ctx, `CREATE TRIGGER openai_cve_ai AFTER INSERT ON cve BEGIN INSERT INTO cve_fts(rowid,id,vendor,products,desc) VALUES(new.rowid,new.id,new.vendor,new.products,new.desc); END;
 CREATE TRIGGER openai_cve_ad AFTER DELETE ON cve BEGIN INSERT INTO cve_fts(cve_fts,rowid,id,vendor,products,desc) VALUES('delete',old.rowid,old.id,old.vendor,old.products,old.desc); END;
 CREATE TRIGGER openai_cve_au AFTER UPDATE ON cve BEGIN INSERT INTO cve_fts(cve_fts,rowid,id,vendor,products,desc) VALUES('delete',old.rowid,old.id,old.vendor,old.products,old.desc); INSERT INTO cve_fts(rowid,id,vendor,products,desc) VALUES(new.rowid,new.id,new.vendor,new.products,new.desc); END;`)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func Search(ctx context.Context, path string, o Options) ([]Entry, error) {
	if len(o.Query) > 1000 || len(o.Vendor) > 200 || len(o.Product) > 200 || o.Year < 0 || o.Year > 9999 || o.Offset < 0 || o.Offset > 100000 {
		return nil, fmt.Errorf("invalid CVE search filters")
	}
	if o.Limit <= 0 {
		o.Limit = 50
	}
	if o.Limit > 100 {
		o.Limit = 100
	}
	d, err := open(path, false)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	query := `SELECT c.id,c.year,coalesce(c.vendor,''),coalesce(c.products,''),coalesce(c.published,''),coalesce(c.desc,''),coalesce(c.refs,'[]') FROM cve c`
	args := []any{}
	where := []string{"1=1"}
	if fields := strings.Fields(o.Query); len(fields) > 0 {
		if len(fields) > 12 {
			fields = fields[:12]
		}
		for i, f := range fields {
			fields[i] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
		}
		query += ` JOIN cve_fts f ON f.rowid=c.rowid`
		where = append(where, "cve_fts MATCH ?")
		args = append(args, strings.Join(fields, " AND "))
	}
	if o.Year > 0 {
		where = append(where, "c.year=?")
		args = append(args, o.Year)
	}
	if o.Vendor != "" {
		where = append(where, "instr(lower(c.vendor),lower(?))>0")
		args = append(args, o.Vendor)
	}
	if o.Product != "" {
		where = append(where, "instr(lower(c.products),lower(?))>0")
		args = append(args, o.Product)
	}
	query += " WHERE " + strings.Join(where, " AND ")
	if len(strings.Fields(o.Query)) > 0 {
		query += " ORDER BY rank,c.id"
	} else {
		query += " ORDER BY c.published DESC,c.id DESC"
	}
	query += " LIMIT ? OFFSET ?"
	args = append(args, o.Limit, o.Offset)
	rows, err := d.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var raw string
		if err = rows.Scan(&e.ID, &e.Year, &e.Vendor, &e.Products, &e.Published, &e.Description, &raw); err != nil {
			return nil, err
		}
		e.Refs = []string{}
		_ = json.Unmarshal([]byte(raw), &e.Refs)
		if e.Refs == nil {
			e.Refs = []string{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func Stats(ctx context.Context, path string) (Statistics, error) {
	out := Statistics{Years: map[int]int{}}
	d, err := open(path, false)
	if err != nil {
		return out, err
	}
	defer d.Close()
	rows, err := d.QueryContext(ctx, `SELECT year,count(*) FROM cve GROUP BY year ORDER BY year DESC`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var year, n int
		if err = rows.Scan(&year, &n); err != nil {
			rows.Close()
			return out, err
		}
		out.Years[year] = n
		out.Total += n
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	// A seed snapshot predates our optional synchronization metadata table.
	_ = d.QueryRowContext(ctx, `SELECT value FROM openai_cve_sync WHERE key='last_success'`).Scan(&out.LastSuccess)
	return out, nil
}
