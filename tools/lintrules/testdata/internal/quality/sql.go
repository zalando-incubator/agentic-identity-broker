package quality

const agentColumns = `id, display_name`

const (
	ListAgents   = `SELECT ` + agentColumns + ` FROM agents`
	SelectAgents = `SELECT ` + `*` + ` FROM agents` // want repolint `^sqlprojection: SQL statement has the wildcard projection "SELECT \*"; list the result columns \(AGENTS\.md Code Style, tools/repolint/sqlprojection\.go\)$`
)
