package repolint

import (
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

const (
	migrationsDir        = "migrations"
	migrationsSource     = "constitution Principle IX, tools/repolint/migrations.go"
	noTransactionComment = "-- migrate:no-transaction"
)

var migrationName = regexp.MustCompile(`^(([0-9]{3})_[a-z0-9_]+)\.(up|down)\.sql$`)

// concurrentMigration permits CONCURRENTLY in one migration file.
type concurrentMigration struct {
	file string
	// noTransaction requires noTransactionComment as the first line.
	noTransaction bool
}

// concurrentMigrations is complete: a new entry needs an accepted ADR.
var concurrentMigrations = []concurrentMigration{
	// Historical, not a template (adrs/039-concurrent-session-expiry-index.md).
	{file: "030_cimd_client_uri_pattern_index.up.sql"},
	// adrs/039-concurrent-session-expiry-index.md
	{file: "037_user_sessions_access_token_expiry_index.down.sql", noTransaction: true},
	{file: "037_user_sessions_access_token_expiry_index.up.sql", noTransaction: true},
}

// CheckMigrations returns one line for each violation of the migration rules in fsys, the
// migrations directory:
//
//   - a file name has the format NNN_description.{up,down}.sql
//   - a migration has both directions, and no other migration has its number
//   - a statement has no wildcard projection
//   - only the files in concurrentMigrations use CONCURRENTLY, and migration 037 keeps its
//     first-line comment
//
// The bodies of DO blocks and functions in dollar quotes are checked too. SQL in a string literal,
// such as the argument of EXECUTE, is not checked.
func CheckMigrations(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var findings []string
	report := func(position, format string, args ...any) {
		findings = append(findings, fmt.Sprintf("%s/%s: %s (%s)", migrationsDir, position, fmt.Sprintf(format, args...), migrationsSource))
	}

	files := map[string]bool{}
	for _, entry := range entries {
		files[entry.Name()] = true
	}
	usedNumbers := map[string]string{}
	for _, entry := range entries {
		file := entry.Name()
		if strings.HasPrefix(file, ".") {
			continue
		}
		match := migrationName.FindStringSubmatch(file)
		if match == nil {
			report(file, "the name does not have the format NNN_description.{up,down}.sql; rename the file")
			continue
		}
		migration, number, direction := match[1], match[2], match[3]
		opposite := migration + ".down.sql"
		if direction == "down" {
			opposite = migration + ".up.sql"
		}
		if !files[opposite] {
			report(file, "the migration has no %s; add both directions", opposite)
		}
		if first, used := usedNumbers[number]; !used {
			usedNumbers[number] = migration
		} else if first != migration && (direction == "up" || !files[opposite]) {
			report(file, "the number %s is already used by %s; use the next free number", number, first)
		}

		content, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, err
		}
		checkMigrationSQL(file, string(content), report)
	}
	for _, exception := range concurrentMigrations {
		if !files[exception.file] {
			report(exception.file, "the exception for CONCURRENTLY has no file; remove it from the exception list")
		}
	}
	return findings, nil
}

func checkMigrationSQL(file, sql string, report func(position, format string, args ...any)) {
	at := func(tok sqlToken) string {
		return fmt.Sprintf("%s:%d", file, 1+strings.Count(sql[:tok.pos], "\n"))
	}
	exception := slices.IndexFunc(concurrentMigrations, func(m concurrentMigration) bool { return m.file == file })
	if exception >= 0 && concurrentMigrations[exception].noTransaction {
		if first, _, _ := strings.Cut(sql, "\n"); first != noTransactionComment {
			report(file+":1", "the first line is not %q; restore the comment", noTransactionComment)
		}
	}

	concurrent := false
	tokens := migrationTokens(sql, 0)
	for i, tok := range tokens {
		switch {
		case tok.kind == sqlOperator && tok.text == "*" && i > 0 && isWildcardStar(tokens, i):
			report(at(tok), "SQL statement has the wildcard projection %q; list the result columns", wildcardSnippet(tokens, i))
		case tok.kind == sqlWord && strings.EqualFold(tok.text, "CONCURRENTLY"):
			concurrent = true
			if exception < 0 {
				report(at(tok), "CONCURRENTLY is not permitted, because a migration must be atomic; remove it, or add the exception of an accepted ADR")
			}
		}
	}
	if exception >= 0 && !concurrent {
		report(file, "the exception for CONCURRENTLY permits nothing; remove it from the exception list")
	}
}

// migrationTokens returns the tokens of sql, which starts at offset in its file. It replaces a
// dollar-quoted body with the tokens of that body.
func migrationTokens(sql string, offset int) []sqlToken {
	var tokens []sqlToken
	for _, tok := range tokenizeSQL(sql) {
		start := offset + tok.pos
		if tok.kind == sqlLiteral && tok.text[0] == '$' {
			tag := dollarTag(tok.text, 0)
			body := strings.TrimSuffix(tok.text[len(tag):], tag)
			tokens = append(tokens, migrationTokens(body, start+len(tag))...)
			continue
		}
		tokens = append(tokens, sqlToken{tok.kind, tok.text, start})
	}
	return tokens
}
