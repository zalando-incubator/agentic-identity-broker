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
