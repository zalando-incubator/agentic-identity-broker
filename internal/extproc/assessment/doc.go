// Package assessment asks a decision model fixed questions about one MCP tool call and gives the
// answers to the policy through the function aib.assessment(). The answers never select an
// action: the policy result does, inside the system rules of this package.
//
// The package keeps the context and the model response of a call only while it handles the call.
package assessment
