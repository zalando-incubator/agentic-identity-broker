package oauth2session

import "golang.org/x/sync/singleflight"

// ObserveRefreshFlightJoins sends on joined each time a token release has registered with a
// shared refresh flight, so a test can release the flight only after a caller joined it.
func ObserveRefreshFlightJoins(s *OAuth2SessionService, joined chan<- struct{}) {
	s.refreshGroup = joinObservedFlights{refreshFlights: s.refreshGroup, joined: joined}
}

type joinObservedFlights struct {
	refreshFlights
	joined chan<- struct{}
}

func (f joinObservedFlights) DoChan(key string, fn func() (any, error)) <-chan singleflight.Result {
	result := f.refreshFlights.DoChan(key, fn)
	f.joined <- struct{}{}
	return result
}
