package opa

// Consumer selects the engine's configuration context and lifecycle and evaluation signals.
// Constructors copy it so an engine retains its selected consumer for its lifetime.
type Consumer struct {
	ConfigField     string
	EvaluateSpan    string
	ActionAttribute string
	NameAttribute   string
	MetricPrefix    string
	LogSubject      string
	EventPrefix     string
}

// ImpersonationConsumer preserves the existing impersonation signal contract.
var ImpersonationConsumer = Consumer{
	ConfigField:     "oauth2_authorization_server.impersonation.opa",
	EvaluateSpan:    evaluateSpan,
	ActionAttribute: attrAction,
	NameAttribute:   attrRule,
	MetricPrefix:    "tokenexchange.impersonation_opa",
	LogSubject:      "impersonation policy",
	EventPrefix:     "oauth2_server.impersonation_policy",
}

// TokenExchangeConsumer selects the independent third-party caller-policy engine signals.
var TokenExchangeConsumer = Consumer{
	ConfigField:     "token_exchange.authorization.opa",
	EvaluateSpan:    tokenExchangeEvaluateSpan,
	ActionAttribute: attrTokenExchangeAction,
	MetricPrefix:    "tokenexchange.token_exchange_opa",
	LogSubject:      "token exchange policy",
	EventPrefix:     "token_exchange.policy",
}

func (c Consumer) tokenExchange() bool {
	return c.ConfigField == "token_exchange.authorization.opa"
}
