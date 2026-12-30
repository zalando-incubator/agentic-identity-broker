package repolint_test

import (
	"maps"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

const migrationSource = " (constitution Principle IX, tools/repolint/migrations.go)"

// baseMigrations satisfies each rule. It has the three files that may use CONCURRENTLY.
var baseMigrations = map[string]string{
	"001_create_agents.up.sql":                             "CREATE TABLE agents (id uuid PRIMARY KEY);\n",
	"001_create_agents.down.sql":                           "DROP TABLE agents;\n",
	"030_cimd_client_uri_pattern_index.up.sql":             "CREATE INDEX CONCURRENTLY i ON agent_client_uris (client_uri);\n",
	"030_cimd_client_uri_pattern_index.down.sql":           "DROP INDEX i;\n",
	"037_user_sessions_access_token_expiry_index.up.sql":   "-- migrate:no-transaction\nCREATE INDEX CONCURRENTLY i ON user_sessions (id);\n",
	"037_user_sessions_access_token_expiry_index.down.sql": "-- migrate:no-transaction\nDROP INDEX CONCURRENTLY i;\n",
}

func TestCheckMigrations(t *testing.T) {
	tests := []struct {
		name   string
		files  map[string]string
		remove []string
		want   []string
	}{
		{name: "compliant migrations"},
		{
			name: "stars, comments, and strings that are not a projection",
			files: map[string]string{
				"002_x.up.sql": "-- SELECT * FROM agents, CONCURRENTLY\n/* RETURNING * */\n" +
					"DO $$\nBEGIN\n  IF (SELECT COUNT(*) FROM agents) * 2 > 1 THEN\n    RAISE EXCEPTION 'SELECT * CONCURRENTLY';\n  END IF;\nEND $$;\n",
				"002_x.down.sql": "UPDATE \"concurrently\" SET a = b * 2 WHERE c LIKE '%*%';\n",
			},
		},
		{
			name:   "missing down file",
			remove: []string{"001_create_agents.down.sql"},
			want:   []string{"migrations/001_create_agents.up.sql: the migration has no 001_create_agents.down.sql; add both directions"},
		},
		{
			name:   "missing up file",
			remove: []string{"001_create_agents.up.sql"},
			want:   []string{"migrations/001_create_agents.down.sql: the migration has no 001_create_agents.up.sql; add both directions"},
		},
		{
			name:  "duplicate number",
			files: map[string]string{"001_other.up.sql": "", "001_other.down.sql": ""},
			want:  []string{"migrations/001_other.up.sql: the number 001 is already used by 001_create_agents; use the next free number"},
		},
		{
			name:  "file names",
			files: map[string]string{"2_x.up.sql": "", "002-x.up.sql": "", "002_x.sql": "", "002_X.up.sql": "", "README.md": "", ".DS_Store": ""},
			want: []string{
				"migrations/002-x.up.sql: the name does not have the format NNN_description.{up,down}.sql; rename the file",
				"migrations/002_X.up.sql: the name does not have the format NNN_description.{up,down}.sql; rename the file",
				"migrations/002_x.sql: the name does not have the format NNN_description.{up,down}.sql; rename the file",
				"migrations/2_x.up.sql: the name does not have the format NNN_description.{up,down}.sql; rename the file",
				"migrations/README.md: the name does not have the format NNN_description.{up,down}.sql; rename the file",
			},
		},
		{
			name: "wildcard projections",
			files: map[string]string{
				"002_x.up.sql":   "CREATE TABLE a (id int);\n\nINSERT INTO a\n  SELECT * FROM b;\nDELETE FROM a RETURNING *;\n",
				"002_x.down.sql": "DO $body$\nBEGIN\n  INSERT INTO b SELECT a.* FROM a;\nEND $body$;\n",
			},
			want: []string{
				`migrations/002_x.down.sql:3: SQL statement has the wildcard projection "a.*"; list the result columns`,
				`migrations/002_x.up.sql:4: SQL statement has the wildcard projection "SELECT *"; list the result columns`,
				`migrations/002_x.up.sql:5: SQL statement has the wildcard projection "RETURNING *"; list the result columns`,
			},
		},
		{
			name: "new CONCURRENTLY statements",
			files: map[string]string{
				"002_x.up.sql":   "-- migrate:no-transaction\ncreate index concurrently i ON a (id);\n",
				"002_x.down.sql": "DROP INDEX CONCURRENTLY i;\n",
				"030_cimd_client_uri_pattern_index.down.sql": "DROP INDEX CONCURRENTLY i;\n",
			},
			want: []string{
				"migrations/002_x.down.sql:1: CONCURRENTLY is not permitted, because a migration must be atomic; remove it, or add the exception of an accepted ADR",
				"migrations/002_x.up.sql:2: CONCURRENTLY is not permitted, because a migration must be atomic; remove it, or add the exception of an accepted ADR",
				"migrations/030_cimd_client_uri_pattern_index.down.sql:1: CONCURRENTLY is not permitted, because a migration must be atomic; remove it, or add the exception of an accepted ADR",
			},
		},
		{
			name: "037 without its first-line comment",
			files: map[string]string{
				"037_user_sessions_access_token_expiry_index.up.sql":   "CREATE INDEX CONCURRENTLY i ON user_sessions (id);\n",
				"037_user_sessions_access_token_expiry_index.down.sql": "\n-- migrate:no-transaction\nDROP INDEX CONCURRENTLY i;\n",
			},
			want: []string{
				`migrations/037_user_sessions_access_token_expiry_index.down.sql:1: the first line is not "-- migrate:no-transaction"; restore the comment`,
				`migrations/037_user_sessions_access_token_expiry_index.up.sql:1: the first line is not "-- migrate:no-transaction"; restore the comment`,
			},
		},
		{
			name:  "unused exception",
			files: map[string]string{"030_cimd_client_uri_pattern_index.up.sql": "CREATE INDEX i ON agent_client_uris (client_uri);\n"},
			want:  []string{"migrations/030_cimd_client_uri_pattern_index.up.sql: the exception for CONCURRENTLY permits nothing; remove it from the exception list"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := maps.Clone(baseMigrations)
			maps.Copy(files, tt.files)
			fsys := fstest.MapFS{}
			for name, content := range files {
				if !slices.Contains(tt.remove, name) {
					fsys[name] = &fstest.MapFile{Data: []byte(content)}
				}
			}
			var want []string
			for _, finding := range tt.want {
				want = append(want, finding+migrationSource)
			}
			got, err := repolint.CheckMigrations(fsys)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Errorf("findings:\n got %q\nwant %q", got, want)
			}
		})
	}
}
