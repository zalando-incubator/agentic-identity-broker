package sqlprojection

import "fmt"

type db struct{}

func (db) Query(query string, args ...any) {}

const sessionColumns = `id, principal, service_id`

const (
	listSessions = `SELECT ` + sessionColumns + ` FROM user_sessions WHERE principal = $1`
	allSessions  = `SELECT ` + `*` + ` FROM user_sessions` // want `SQL statement has the wildcard projection "SELECT \*"; list the result columns`
	starColumns  = `*`
	fromStar     = `SELECT ` + starColumns + ` FROM user_sessions` // want `wildcard projection "SELECT \*"`
	qualified    = `t.*`
)

const filtered = allSessions + ` WHERE principal = $1`
const (
	wrappedOuter = `SELECT a.* FROM (` + allSessions + `) a`               // want `wildcard projection "a.\*"`
	chainedOuter = filtered + ` UNION ALL SELECT u.* FROM user_sessions u` // want `wildcard projection "u.\*"`
	chainedOnly  = filtered + ` ORDER BY id`
)

const (
	selectedMax = max(allSessions, "")
	selectedMin = min(`SELECT x FROM y`, allSessions)
	selectedOut = max(allSessions, "") + ` UNION ALL SELECT v.* FROM v` // want `wildcard projection "v.\*"`
)

func queries(d db, table string) {
	d.Query(listSessions)
	d.Query(allSessions)
	d.Query(filtered)
	d.Query(`SELECT ` + sessionColumns + ` FROM user_sessions`)
	d.Query(`SELECT s.` + `* FROM user_sessions s`)                                                     // want `wildcard projection "s.\*"`
	d.Query(`SELECT ` + qualified + ` FROM t`)                                                          // want `wildcard projection "t.\*"`
	d.Query(`select * from agents`)                                                                     // want `wildcard projection "select \*"`
	d.Query(`INSERT INTO agents (id) VALUES ($1) RETURNING *`)                                          // want `wildcard projection "RETURNING \*"`
	d.Query(`UPDATE agents SET name = $1 RETURNING id, *`)                                              // want `wildcard projection ", \*"`
	d.Query(`SELECT a.id, "s".* FROM agents a JOIN services "s" ON true`)                               // want `wildcard projection "\\"s\\".\*"`
	d.Query(`SELECT (t).* FROM (SELECT ROW(1, 2) AS t) x`)                                              // want `wildcard projection "\).\*"`
	d.Query(`SELECT t.* FROM t`)                                                                        // want `wildcard projection "t.\*"`
	d.Query(`SELECT 3 OPERATOR(pg_catalog.*) 4, t.* FROM t`)                                            // want `wildcard projection "t.\*"`
	d.Query(`SELECT DISTINCT ON (principal) * FROM user_sessions`)                                      // want `wildcard projection "\) \*"`
	d.Query(`SELECT DISTINCT * FROM user_sessions`)                                                     // want `wildcard projection "DISTINCT \*"`
	d.Query(`WITH recent AS (SELECT * FROM user_sessions) SELECT id FROM recent`)                       // want `wildcard projection "SELECT \*"`
	d.Query(`DELETE FROM agents WHERE EXISTS (SELECT * FROM grants WHERE grants.agent_id = agents.id)`) // want `wildcard projection "SELECT \*"`
	d.Query("-- list\n/* every session */ (SELECT * FROM user_sessions)")                               // want `wildcard projection "SELECT \*"`
	d.Query("-- list\rSELECT * FROM user_sessions")                                                     // want `wildcard projection "SELECT \*"`
	d.Query(`COPY (SELECT * FROM user_sessions) TO STDOUT`)                                             // want `wildcard projection "SELECT \*"`
	d.Query(`PREPARE list_all AS SELECT * FROM user_sessions`)                                          // want `wildcard projection "SELECT \*"`
	d.Query(`DECLARE c CURSOR FOR SELECT * FROM user_sessions`)                                         // want `wildcard projection "SELECT \*"`
	d.Query(`SELECT */* all */ FROM user_sessions`)                                                     // want `wildcard projection "SELECT \*"`
	d.Query("SELECT * FROM " + table)                                                                   // want `wildcard projection "SELECT \*"`
	d.Query(fmt.Sprintf("SELECT * FROM %s", table))                                                     // want `wildcard projection "SELECT \*"`

	d.Query(`SET LOCAL statement_timeout = '2s'; SELECT * FROM agents`) // want `wildcard projection "SELECT \*"`
	d.Query(`SELECT 1; ` + `UPDATE agents SET name = $1 RETURNING *;`)  // want `wildcard projection "RETURNING \*"`

	d.Query(`VALUES (0) UNION ALL SELECT * FROM (VALUES (1)) AS v(id)`) // want `wildcard projection "SELECT \*"`
	d.Query(`table agents UNION ALL SELECT a.* FROM agents a`)          // want `wildcard projection "a.\*"`

	d.Query(`SET application_name = 'x; SELECT * FROM agents'; SELECT COUNT(*) FROM agents`)
	d.Query(`VALUES (2 * 3) UNION ALL SELECT COUNT(*) FROM agents`)
	d.Query(`SELECT COUNT(*) FROM agents`)
	d.Query(`SELECT count( * ) FROM agents WHERE EXISTS (SELECT 1 FROM grants)`)
	d.Query(`SELECT price * quantity, 2*3, (a + b) * c, x.y * 2 FROM orders`)
	d.Query(`SELECT m.all * 2, m.select * 2 FROM metrics m`)
	d.Query(`SELECT id FROM agents WHERE name ~* 'a*' AND note !~* $1`)
	d.Query(`SELECT 3 OPERATOR(pg_catalog.*) 4, 2 operator("pg_catalog".*) 5, 6 OPERATOR(a.b.*) 7`)
	d.Query(`SELECT id, 'SELECT * FROM t' AS text, "*" FROM agents -- SELECT * FROM t
		/* RETURNING * /* nested */ t.* */`)
	d.Query(`SELECT $$SELECT * FROM t$$, $body$ t.* $body$, E'it\'s * ok', 1.5 * 2 FROM agents`)
	d.Query(`SELECT id FROM agents WHERE id = $1 RETURNING id`)
	d.Query(`ARRAY[1] * 2`)
	d.Query("SELECT " + table + " FROM agents")
	_ = "Select an option * to continue"
	_ = `SELECTED * rows`
	_ = "* SELECT * FROM agents"
}
