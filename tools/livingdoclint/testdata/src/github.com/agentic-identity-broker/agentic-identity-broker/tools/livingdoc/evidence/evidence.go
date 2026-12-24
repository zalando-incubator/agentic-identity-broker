package evidence

import "testing"

func ForTest(t testing.TB, id string) {}

func Fact[T any](t testing.TB, name string, value T) T { return value }
