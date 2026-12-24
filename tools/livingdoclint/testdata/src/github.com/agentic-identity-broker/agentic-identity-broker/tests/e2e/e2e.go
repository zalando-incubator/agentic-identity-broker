package e2e

import (
	"fmt"

	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/livingdoc"
)

func fact[T any](name string, value T) T { return livingdoc.Fact(name, value) }

func good(g Gomega, status int) {
	Expect(fact("status", status)).To(Equal(400))
	Expect(livingdoc.Fact("status", status)).To(Equal(400))
	g.Expect(fact("status", status)).To(Equal(400))
	Eventually(fact("status", status)).To(Equal(400))
}

func bad(status int, name string) {
	fact("status", status)                        // want `fact-asserted: pass the result of Fact straight to an assertion`
	fmt.Println(fact("status", status))           // want `fact-asserted: pass the result of Fact straight to an assertion`
	Expect(status).To(Equal(fact("status", 400))) // want `fact-asserted: pass the result of Fact straight to an assertion`
	Expect(fact(name, status)).To(Equal(400))     // want `fact-name: the name of a fact must be a string literal`
}
