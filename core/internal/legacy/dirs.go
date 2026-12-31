// Package legacy carries data from the names the app had before it was
// renamed to the current ones.
package legacy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	dpaths "github.com/duxlabs-dev/dux-go/paths"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	sqlite "modernc.org/sqlite"
)

// maxJSON bounds the JSON files read for a path rewrite.
const maxJSON = 64 << 20

type move struct{ from, to string }

// MigrateDirs renames the config, data, state and cache directories of oldName
// to newName, in the same parent so each rename is atomic, and rewrites the
// absolute paths stored in their databases and JSON files. It runs before
// anything creates the new directories. A new directory that exists is never
// replaced or merged into, and its old counterpart stays where it is.
// socketDir holds the daemon locks.
func MigrateDirs(oldName, newName, socketDir string) error {
	if len(plan(oldName, newName)) == 0 {
		return nil
	}
	// Serializes processes that start at once; the loser finds nothing to move.
	lock, err := os.OpenFile(filepath.Join(socketDir, newName+".migrate.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("move %s data: %w", oldName, err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("move %s data: %w", oldName, err)
	}
	moves := plan(oldName, newName)
	if len(moves) == 0 {
		return nil
	}
	if oldDaemonRunning(filepath.Join(socketDir, oldName+".daemon.lock")) {
		return errors.New("the old Dux Player is still running; quit it and start Dux Music again") // legacy name
	}
	// Every rewrite comes before the first rename, so a failure leaves all of
	// it under the old name and the next start tries again.
	for _, m := range moves {
		if err := rewritePaths(m.from, moves); err != nil {
			return err
		}
	}
	for _, m := range moves {
		if err := os.Rename(m.from, m.to); err != nil {
			return fmt.Errorf("move %s to %s: %w; the data stays under the old name", m.from, m.to, err)
		}
		log.Infof("moved %s to %s", m.from, m.to)
	}
	return nil
}

func plan(oldName, newName string) []move {
	var moves []move
	for _, base := range []string{dpaths.XDGConfigHome(), dpaths.XDGDataHome(), dpaths.XDGStateHome(), dpaths.XDGCacheHome()} {
		from, to := filepath.Join(base, oldName), filepath.Join(base, newName)
		if _, err := os.Lstat(from); err != nil {
			continue
		}
		if _, err := os.Lstat(to); err == nil {
			log.Warnf("%s exists, so %s is left as it is", to, from)
			continue
		}
		moves = append(moves, move{from, to})
	}
	return moves
}

// oldDaemonRunning reports whether a daemon holds the lock file. A missing
// file means none runs, and is not created: it would make a directory there.
func oldDaemonRunning(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	return false
}

// notADatabase is SQLite's result code for a file that doesn't start with its
// header.
const notADatabase = 26

// rewritePaths replaces every moved directory's old absolute path in the
// databases and JSON files under dir. A symlinked dir is walked through its
// target. A file that isn't a database or JSON can't hold a path the app
// reads, so it is skipped with a warning; any other failure is returned,
// naming the file.
func rewritePaths(dir string, moves []move) error {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("update stored paths in %s: %w; the data stays under the old name", dir, err)
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		var rerr error
		switch filepath.Ext(p) {
		case ".db":
			rerr = rewriteDB(p, moves)
		case ".json":
			rerr = rewriteJSON(p, moves)
		}
		var serr *sqlite.Error
		switch {
		case rerr == nil:
		case errors.As(rerr, &serr) && serr.Code()&0xff == notADatabase:
			log.Warnf("%s is not a database, its paths stay as they are", p)
		default:
			return fmt.Errorf("update stored paths in %s: %w; the data stays under the old name", p, rerr)
		}
		return nil
	})
}

func rewriteJSON(path string, moves []move) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > maxJSON {
		log.Warnf("%s is larger than %d bytes, its paths stay as they are", path, maxJSON)
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(data)
	for _, m := range moves {
		text = strings.ReplaceAll(text, m.from+"/", m.to+"/")
	}
	if text == string(data) {
		return nil
	}
	if !json.Valid(data) {
		log.Warnf("%s is not JSON, its paths stay as they are", path)
		return nil
	}
	return atomicfile.WriteFile(path, []byte(text), info.Mode().Perm())
}

func rewriteDB(path string, moves []move) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND sql NOT LIKE 'CREATE VIRTUAL%'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	rows.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range tables {
		cols, err := textColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		for _, col := range cols {
			for _, m := range moves {
				q := fmt.Sprintf(`UPDATE %[1]s SET %[2]s = replace(%[2]s, ?, ?) WHERE instr(%[2]s, ?) > 0`, quote(table), quote(col))
				if _, err := tx.ExecContext(ctx, q, m.from+"/", m.to+"/", m.from+"/"); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

func textColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info(?) WHERE upper(type) = 'TEXT'`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func quote(id string) string { return `"` + strings.ReplaceAll(id, `"`, `""`) + `"` }
