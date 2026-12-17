// Package handlers holds a handler whose comment names a route that the routing fixture does not
// register. The routing fixture imports this package only through the app fixture.
package handlers

import "net/http"

// Registered handles GET /api/fixture/registered.
func Registered(http.ResponseWriter, *http.Request) {}

// Unregistered handles GET /api/fixture/unregistered.
func Unregistered(http.ResponseWriter, *http.Request) {}
