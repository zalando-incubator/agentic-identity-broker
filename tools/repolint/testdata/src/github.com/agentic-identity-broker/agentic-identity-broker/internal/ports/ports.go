// Package ports declares driven ports, a service contract, and misplaced directives.
package ports

import "context"

// HealthChecker verifies storage health.
//
//repolint:drivenport
type HealthChecker interface { // want HealthChecker:"drivenport"
	HealthCheck(ctx context.Context) error
}

// AgentRepository stores agents.
//
//repolint:drivenport
type AgentRepository interface { // want AgentRepository:"drivenport"
	HealthChecker
	Get(ctx context.Context, id string) (string, error)
}

type (
	// GrantRepository stores grants.
	//
	//repolint:drivenport
	GrantRepository interface { // want GrantRepository:"drivenport"
		Revoke(ctx context.Context, id string) error
	}

	// GenericRepository stores values of one type.
	//
	//repolint:drivenport
	GenericRepository[T any] interface { // want GenericRepository:"drivenport"
		Put(ctx context.Context, value T) error
	}
)

// Finder is not a driven port, but a driven port inherits its method.
type Finder interface {
	Find(ctx context.Context, id string) (string, error)
}

// SessionRepository is a driven port with a method of an unmarked interface.
//
//repolint:drivenport
type SessionRepository interface { // want SessionRepository:"drivenport"
	Finder
}

// DefinedFinder defines a new interface type from an existing interface.
//
//repolint:drivenport
type DefinedFinder Finder // want DefinedFinder:"drivenport"

// Duplicate carries the directive twice.
//
//repolint:drivenport
//repolint:drivenport // want `duplicate //repolint:drivenport directive`
type Duplicate interface { // want Duplicate:"drivenport"
	Get(ctx context.Context, id string) (string, error)
}

// SigningKeyManager is a service contract with the same method as a driven port.
type SigningKeyManager interface {
	Get(ctx context.Context, id string) (string, error)
}

// Config is route configuration.
type Config struct {
	PublicURL string
}

// NewConfig builds route configuration.
func NewConfig(publicURL string) Config {
	return Config{PublicURL: publicURL}
}

// Record is not an interface.
//
//repolint:drivenport // want `//repolint:drivenport must be a line of the doc comment of a package-level interface type declaration`
type Record struct{}

// RepositoryAlias is an alias, not an interface declaration.
//
//repolint:drivenport // want `//repolint:drivenport must be a line of the doc comment of a package-level interface type declaration`
type RepositoryAlias = AgentRepository

// Misspelled carries an unknown directive.
//
//repolint:drivenports // want `unknown repolint directive //repolint:drivenports;`
type Misspelled interface {
	Get(ctx context.Context, id string) (string, error)
}

//repolint:drivenport // want `//repolint:drivenport must be a line of the doc comment of a package-level interface type declaration`

// Detached has the directive in a comment that is not its doc comment.
type Detached interface {
	Get(ctx context.Context, id string) (string, error)
}

func localInterface() {
	// localPort is not a package-level interface declaration.
	//
	//repolint:drivenport // want `//repolint:drivenport must be a line of the doc comment of a package-level interface type declaration`
	type localPort interface {
		Get(ctx context.Context, id string) (string, error)
	}
	var _ localPort
}
