package quality

import "net/http"

func Swallowed(load func() error) error {
	err := load()
	if err != nil {
		return nil // want nilerr `error is not nil \(line 6\) but it returns nil`
	}
	return nil
}

func Unclosed(client *http.Client, request *http.Request) error {
	_, err := client.Do(request) // want bodyclose `response body must be closed`
	return err
}

type notFoundError struct{}

func (*notFoundError) Error() string { return "not found" }

var errStopped = &notFoundError{}

func Compared(err error) bool {
	if err == errStopped { // want errorlint `comparing with == will fail on wrapped errors`
		return true
	}
	_, ok := err.(*notFoundError) // want errorlint `type assertion on error will fail on wrapped errors`
	return ok
}

func Name(value any) string {
	return value.(string) // want forcetypeassert `type assertion must be checked`
}
