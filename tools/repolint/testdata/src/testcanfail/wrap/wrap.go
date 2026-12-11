// Package wrap calls the helpers of package helper, so its marks come from imported facts.
package wrap

import (
	"testing"

	"testcanfail/helper"
)

func RequireNoError(t *testing.T, err error) { // want RequireNoError:"^asserter$"
	helper.RequireOK(t, err)
}

func EachCheck(t *testing.T, checks []func(*testing.T)) { // want EachCheck:"^asserter\\(unknown\\)$"
	helper.Each(t, checks)
}
