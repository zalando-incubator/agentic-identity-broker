package postgrestest

import (
	"fmt"
	"os/user"
	"strconv"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
)

// resolveRunAs returns the account that PostgreSQL runs as. PostgreSQL refuses to run as root,
// so a root caller must name an existing account. Any other caller runs PostgreSQL as itself.
func resolveRunAs(euid int, account string) (*embeddedpostgres.User, error) {
	return resolveRunAsWithLookup(euid, account, user.Lookup)
}

func resolveRunAsWithLookup(euid int, account string, lookup func(string) (*user.User, error)) (*embeddedpostgres.User, error) {
	if euid != 0 {
		return nil, nil
	}
	if account == "" {
		return nil, fmt.Errorf("PostgreSQL does not run as root: set %s to the name of an existing account that is not root", RunAsEnv)
	}
	found, err := lookup(account)
	if err != nil {
		return nil, fmt.Errorf("%s=%q: %w", RunAsEnv, account, err)
	}
	uid, err := strconv.ParseUint(found.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("%s=%q: user ID %q: %w", RunAsEnv, account, found.Uid, err)
	}
	gid, err := strconv.ParseUint(found.Gid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("%s=%q: group ID %q: %w", RunAsEnv, account, found.Gid, err)
	}
	if uid == 0 || gid == 0 {
		return nil, fmt.Errorf("%s=%q: the account must not have user ID 0 or group ID 0", RunAsEnv, account)
	}
	return &embeddedpostgres.User{UID: uint32(uid), GID: uint32(gid)}, nil
}
