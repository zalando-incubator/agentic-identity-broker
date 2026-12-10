// Package production imports no test framework. Its interface method calls cannot fail a test.
package production

import "io"

func Drain(r io.Reader) {
	buf := make([]byte, 1)
	for {
		if _, err := r.Read(buf); err != nil {
			return
		}
	}
}

func DrainBound(r io.Reader) {
	read := r.Read
	_, _ = read(nil)
}

func Once(yield func(int) bool) {
	yield(1)
}

func InvokeAny(fn any) {
	fn.(func())()
}
