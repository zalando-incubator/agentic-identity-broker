package quality

import "strings"

func Timeout(err error) bool {
	return strings.Contains(err.Error(), "context deadline exceeded") // want repolint `errortext: strings\.Contains on the text of an error`
}
