// Package production imports no test framework. A value that a test passes to it can still fail
// the test, so its interface method calls make the result unknown.
package production

import "io"

func Drain(r io.Reader) { // want Drain:"^asserter\\(unknown\\)$"
	buf := make([]byte, 1)
	for {
		if _, err := r.Read(buf); err != nil {
			return
		}
	}
}

func DrainBound(r io.Reader) { // want DrainBound:"^asserter\\(unknown\\)$"
	read := r.Read
	_, _ = read(nil)
}
