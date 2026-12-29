// Package nested holds an import that only the parent package may have.
package nested

import _ "net/http" // want depguard `domain-net-http.*net/http`
