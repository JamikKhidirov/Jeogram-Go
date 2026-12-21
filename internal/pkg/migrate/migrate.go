package migrate

import (
	"context"
	"embed"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migration is a single versioned SQL migration.
type Migration struct {
	Version string
	Name    string
	SQL     string
}

// Load reads and orders migration files from the embedded filesystem.
func Load() ([]Migration, error) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	mods := make([]Migration, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		raw, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			return nil, err
		}
		parts := strings.SplitN(strings.TrimSuffix(e.Name(), ".sql"), "_", 2)
		version := parts[0]
		name := e.Name()
		if len(parts) > 1 {
			name = parts[1]
		}
		mods = append(mods, Migration{Version: version, Name: name, SQL: string(raw)})
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Version < mods[j].Version })
	return mods, nil
}

// Run applies all pending migrations in order, tracking applied versions in
// the schema_migrations table. Safe to call on every startup. On PostgreSQL
// with replicas configured this MUST be called with the primary-only handle
// (database.Primary(db)) so the SELECT below does not hit a lagging replica.
func Run(db *gorm.DB) error {
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz DEFAULT now()
	)`).Error; err != nil {
		return err
	}

	applied := map[string]bool{}
	rows, err := db.Raw(`SELECT version FROM schema_migrations`).Rows()
	if err != nil {
		return err
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return err
		}
		applied[v] = true
	}
	_ = rows.Close()

	mods, err := Load()
	if err != nil {
		return err
	}

	for _, m := range mods {
		if applied[m.Version] {
			continue
		}
		log.Info().Str("version", m.Version).Str("name", m.Name).Msg("applying migration")
		if err := runTx(db, m.SQL); err != nil {
			return err
		}
		if err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, m.Version).Error; err != nil {
			return err
		}
	}
	return nil
}

// runTx executes the migration SQL as a single transaction. Statements are
// split on top-level semicolons; dollar-quoted blocks (DO $$ ... $$),
// single/double-quoted strings and comments are kept intact.
func runTx(db *gorm.DB, sqlText string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, stmt := range splitStatements(sqlText) {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if err := tx.Exec(stmt).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// splitStatements разбивает SQL-скрипт на отдельные команды, корректно
// пропуская точки с запятой внутри строк, комментариев и dollar-quoted
// блоков PostgreSQL ($$...$$ или $tag$...$tag$).
func splitStatements(s string) []string {
	var (
		out       []string
		start     int
		i         int
		n         = len(s)
		inSingle  bool
		inDouble  bool
		inLineCmt bool
		blockCmt  int
		dollarTag string
	)
	for i < n {
		c := s[i]
		if inLineCmt {
			if c == '\n' {
				inLineCmt = false
			}
			i++
			continue
		}
		if blockCmt > 0 {
			if c == '/' && i+1 < n && s[i+1] == '*' {
				blockCmt++
				i += 2
				continue
			}
			if c == '*' && i+1 < n && s[i+1] == '/' {
				blockCmt--
				i += 2
				continue
			}
			i++
			continue
		}
		if dollarTag != "" {
			if strings.HasPrefix(s[i:], dollarTag) {
				i += len(dollarTag)
				dollarTag = ""
				continue
			}
			i++
			continue
		}
		if inSingle {
			if c == '\'' {
				if i+1 < n && s[i+1] == '\'' {
					i += 2
					continue
				}
				inSingle = false
			}
			i++
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < n && s[i+1] == '"' {
					i += 2
					continue
				}
				inDouble = false
			}
			i++
			continue
		}
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			inLineCmt = true
			i += 2
		case c == '/' && i+1 < n && s[i+1] == '*':
			blockCmt++
			i += 2
		case c == '\'':
			inSingle = true
			i++
		case c == '"':
			inDouble = true
			i++
		case c == '$':
			if tag, ok := dollarQuoteTag(s, i); ok {
				dollarTag = tag
				i += len(tag)
			} else {
				i++
			}
		case c == ';':
			stmt := strings.TrimSpace(s[start:i])
			if stmt != "" {
				out = append(out, stmt)
			}
			start = i + 1
			i++
		default:
			i++
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

// dollarQuoteTag распознаёт открывающий тег dollar-quoting в позиции i:
// $$ или $tag$ (tag — буквы, цифры, подчёркивания).
func dollarQuoteTag(s string, i int) (string, bool) {
	if i >= len(s) || s[i] != '$' {
		return "", false
	}
	j := i + 1
	for j < len(s) {
		c := s[j]
		if c == '$' {
			return s[i : j+1], true
		}
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return "", false
		}
		j++
	}
	return "", false
}

// AppliedVersions returns the versions already applied (for debugging/health).
func AppliedVersions(db *gorm.DB) ([]string, error) {
	var versions []string
	err := db.Raw(`SELECT version FROM schema_migrations ORDER BY version`).Scan(&versions).Error
	return versions, err
}

// EnsureMessagePartitions creates monthly partitions for the current month
// and the next monthsAhead months. It is a no-op for non-PostgreSQL databases
// and when the messages table is not partitioned.
func EnsureMessagePartitions(ctx context.Context, db *gorm.DB, now time.Time, monthsAhead int) error {
	if db == nil || db.Dialector.Name() != "postgres" {
		return nil
	}
	if monthsAhead < 1 {
		monthsAhead = 1
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i <= monthsAhead; i++ {
		m := month.AddDate(0, i, 0)
		if err := db.WithContext(ctx).Exec(`SELECT ensure_message_partition(?)`, m.Format("2006-01-02")).Error; err != nil {
			return err
		}
	}
	return nil
}
