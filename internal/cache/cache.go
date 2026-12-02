package cache

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/henriquepw/gorgs/internal/github"
	_ "modernc.org/sqlite"
)

// ponytail: fixed overlap, a merged branch with commits older than this since the last sync is missed.
const commitOverlap = 30 * 24 * time.Hour

func Open() (*sql.DB, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, "gorgs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "gorgs.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // sqlite allows one writer, this serializes the workers
	_, err = db.Exec(`create table if not exists records(org text, kind text, repo text, key text, data blob, primary key(org, kind, repo, key));
create table if not exists synced(org text, repo text, since integer, at integer, primary key(org, repo));
create table if not exists excluded(org text, repo text, primary key(org, repo))`)
	return db, err
}

// syncRepo fetches what changed since the last sync, plus the gap when since goes further back than before.
func syncRepo(db *sql.DB, org, repo string, since time.Time) error {
	now := time.Now()
	prCutoff, commitCutoff := since, since
	var from, at int64
	if db.QueryRow(`select since, at from synced where org = ? and repo = ?`, org, repo).Scan(&from, &at) == nil && !since.Before(time.Unix(from, 0)) {
		since = time.Unix(from, 0)
		prCutoff = time.Unix(at, 0)
		if commitCutoff = prCutoff.Add(-commitOverlap); commitCutoff.Before(since) {
			commitCutoff = since
		}
	}
	c, p, i, fetchErr := github.FetchRepo(org, repo, commitCutoff, prCutoff)

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	save := func(kind, key string, v any) error {
		b, _ := json.Marshal(v)
		_, err := tx.Exec(`insert or replace into records values (?, ?, ?, ?, ?)`, org, kind, repo, key, b)
		return err
	}
	var errs []error
	for _, x := range c {
		errs = append(errs, save("commit", x.OID, x))
	}
	for _, x := range p {
		errs = append(errs, save("pr", strconv.Itoa(x.Number), x))
	}
	for _, x := range i {
		errs = append(errs, save("issue", strconv.Itoa(x.Number), x))
	}
	if fetchErr == nil { // partial fetches are kept but resynced next time
		_, err = tx.Exec(`insert or replace into synced values (?, ?, ?, ?)`, org, repo, since.Unix(), now.Unix())
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return errors.Join(fetchErr, tx.Commit())
}

// load reads cached records of repos that fall in [since, until).
func load(db *sql.DB, org string, repos []string, since, until time.Time) (github.Data, error) {
	var d github.Data
	rows, err := db.Query(`select kind, repo, data from records where org = ?`, org)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	in := func(t time.Time) bool { return !t.Before(since) && t.Before(until) }
	for rows.Next() {
		var kind, repo string
		var b []byte
		if err := rows.Scan(&kind, &repo, &b); err != nil {
			return d, err
		}
		if !slices.Contains(repos, repo) {
			continue
		}
		switch kind {
		case "commit":
			var x github.Commit
			if json.Unmarshal(b, &x) == nil && in(x.Date) {
				d.Commits = append(d.Commits, x)
			}
		case "pr":
			var x github.PR
			if json.Unmarshal(b, &x) == nil && in(x.Created) {
				d.PRs = append(d.PRs, x)
			}
		case "issue":
			var x github.Issue
			if json.Unmarshal(b, &x) == nil && in(x.Created) {
				d.Issues = append(d.Issues, x)
			}
		}
	}
	return d, rows.Err()
}

// FetchAll syncs every repo into the cache, then reads the period back.
func FetchAll(db *sql.DB, org string, repos []string, since, until time.Time, progress func(done int)) (github.Data, error) {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs []error
		done int
		sem  = make(chan struct{}, 6) // GitHub refuses bursts of parallel requests
	)
	for _, repo := range repos {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			err := syncRepo(db, org, repo, since)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", repo, err))
			}
			done++
			progress(done)
		})
	}
	wg.Wait()
	d, err := load(db, org, repos, since, until)
	return d, errors.Join(append(errs, err)...)
}

// Excluded lists the repos left out of the counts.
func Excluded(db *sql.DB, org string) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := db.Query(`select repo from excluded where org = ?`, org)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return out, err
		}
		out[r] = true
	}
	return out, rows.Err()
}

func SetExcluded(db *sql.DB, org, repo string, excluded bool) error {
	q := `delete from excluded where org = ? and repo = ?`
	if excluded {
		q = `insert or ignore into excluded values (?, ?)`
	}
	_, err := db.Exec(q, org, repo)
	return err
}
