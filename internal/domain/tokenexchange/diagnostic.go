package tokenexchange

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

// Diagnostic is a credential-free classification, not an automatic retry policy.
// Its scalar fields are private so errors shared by singleflight callers stay immutable.
type Diagnostic struct {
	outcome Outcome
	stage   FailureStage
	detail  FailureDetail
	action  RecoveryAction
	target  RecoveryTarget
	kind    ExchangeKind
	// capabilityID names the first stale or undeclared capability, when one caused the failure.
	capabilityID id.CapabilityID
}

type Outcome string
type FailureStage string
type FailureDetail string
type RecoveryAction string
type RecoveryTarget string
type ExchangeKind string

const (
	// OutcomeSuccess means the broker issued the requested token, or an access evaluation permitted the request.
	OutcomeSuccess Outcome = "success"
	// OutcomeAuthorizationDenied means the credentials were valid, but the authorization policy, the subject
	// category or the user's grant did not allow the exchange.
	OutcomeAuthorizationDenied Outcome = "authorization_denied"
	// OutcomeAuthenticationFailed means the subject token, an impersonation actor token or the client assertion was
	// invalid or expired.
	OutcomeAuthenticationFailed Outcome = "authentication_failed"
	// OutcomeReauthRequired means the user's stored session with the service is missing or unusable, so the broker
	// answered `invalid_grant` with an `error_uri` to reconnect it.
	OutcomeReauthRequired Outcome = "reauth_required"
	// OutcomeInvalidRequest means the request was malformed, had no resource, or named a resource that no service
	// registers.
	OutcomeInvalidRequest Outcome = "invalid_request"
	// OutcomeConfigurationError means the broker configuration or an agent or service registration prevents the
	// exchange, so a retry fails the same way until an operator fixes it.
	OutcomeConfigurationError Outcome = "configuration_error"
	// OutcomeInfrastructureError means storage, the signing key set, encryption, the provider, a CEL evaluation or
	// the response write failed, the user reconnected the service during the exchange, or the failure is
	// unclassified.
	OutcomeInfrastructureError Outcome = "infrastructure_error"
	// OutcomeCanceled means the request was canceled or its deadline passed before the broker finished it, usually
	// because the caller disconnected.
	OutcomeCanceled Outcome = "canceled"

	// StageNone means the exchange or access evaluation succeeded, and broker spans and logs then leave out the
	// failure stage.
	StageNone FailureStage = "none"
	// StageRequestValidation means the broker was checking the request's parameters or body, such as the grant type,
	// token types, resource or audience.
	StageRequestValidation FailureStage = "request_validation"
	// StageExchangeRouting means the failure is not tied to one exchange step, such as when token exchange is not
	// enabled or an impersonation token cannot be minted.
	// The broker also uses it for an error that carries no stage.
	StageExchangeRouting FailureStage = "exchange_routing"
	// StageSubjectValidation means the broker was validating the subject token, or an impersonation actor token,
	// including fetching its signing keys.
	StageSubjectValidation FailureStage = "subject_validation"
	// StageClientValidation means the broker was validating the client assertion that authenticates the calling
	// client, including fetching its signing keys.
	StageClientValidation FailureStage = "client_validation"
	// StageIdentityResolution means the broker was deriving identities and the subject category from token claims
	// with CEL, or looking up the agent.
	StageIdentityResolution FailureStage = "identity_resolution"
	// StageClientAuthorization means the broker was evaluating the authorization policy for the calling client, or
	// the subject categories that an impersonation rule allows.
	StageClientAuthorization FailureStage = "client_authorization"
	// StageResourceResolution means the broker was looking up the registered service whose protected resources
	// include the requested resource.
	// An access evaluation also uses it while loading canonical service IDs.
	StageResourceResolution FailureStage = "resource_resolution"
	// StageGrantAuthorization means the broker was checking that the user's grant for the agent exists, has not
	// expired and covers the requested service.
	StageGrantAuthorization FailureStage = "grant_authorization"
	// StageSessionLookup means the broker was reading and decrypting the user's stored session for the service.
	StageSessionLookup FailureStage = "session_lookup"
	// StageRefresh means the broker was requesting a token from the provider, or found that it cannot: a refresh for
	// a user session, or a token request for an agent's linked service account.
	StageRefresh FailureStage = "refresh"
	// StageScopeValidation means the broker was checking that the session's scopes cover the scopes that the grant
	// gives the agent for the service.
	StageScopeValidation FailureStage = "scope_validation"
	// StageResponseWrite means the broker was encoding or writing its response to the client.
	StageResponseWrite FailureStage = "response_write"

	// DetailNone means the exchange or access evaluation succeeded, and broker spans and logs then leave out the
	// failure detail.
	DetailNone FailureDetail = "none"
	// DetailResourceMissing means the third-party exchange request had no `resource` parameter.
	DetailResourceMissing FailureDetail = "resource_missing"
	// DetailRequestMalformed means a parameter or the request body was missing, repeated or invalid, repeated
	// `resource` values differ, an impersonation asked for a scope that the target agent does not allow, or the
	// `context.agent` of an access evaluation does not match the subject token.
	DetailRequestMalformed FailureDetail = "request_malformed"
	// DetailSubjectInvalid means the subject token, or an impersonation actor token, failed parsing or its
	// signature, issuer, audience or claim checks.
	DetailSubjectInvalid FailureDetail = "subject_invalid"
	// DetailSubjectExpired means the subject token, or an impersonation actor token, has expired, so the caller
	// needs a new one.
	DetailSubjectExpired FailureDetail = "subject_expired"
	// DetailClientInvalid means the client assertion failed validation, is not trusted or lacks a required subject,
	// or an access evaluation request carried no bearer assertion.
	DetailClientInvalid FailureDetail = "client_invalid"
	// DetailClientExpired means the client assertion has expired, so the calling client must create a new one.
	DetailClientExpired FailureDetail = "client_expired"
	// DetailJWKSUnavailable means the broker could not fetch the signing keys that it needs to verify the subject
	// token, an actor token or the client assertion.
	DetailJWKSUnavailable FailureDetail = "jwks_unavailable"
	// DetailJWTConfiguration means the token validation settings, such as issuers, audience or clock skew, are
	// invalid, which stops the broker at startup instead of failing a request.
	DetailJWTConfiguration FailureDetail = "jwt_configuration"
	// DetailClientPolicyDenied means the CEL authorization policy, or an impersonation rule's authorization
	// predicate, denied the calling client.
	DetailClientPolicyDenied FailureDetail = "client_policy_denied"
	// DetailCELConfiguration means a configured CEL expression returned a value of the wrong type or an empty value, so
	// check the expression and the token claims that it reads; impersonation reports such values as
	// `cel_evaluation_failed` instead. A CEL expression that fails to compile stops the broker at startup.
	DetailCELConfiguration FailureDetail = "cel_configuration"
	// DetailCELEvaluationFailed means a CEL expression failed or timed out while it ran, such as when it reads a
	// claim that the token lacks, or an impersonation expression returned a value that is not a string or an empty
	// identity.
	DetailCELEvaluationFailed FailureDetail = "cel_evaluation_failed"
	// DetailOPAEvaluationFailed means an OPA policy failed, raised a built-in error, or timed out
	// during third-party caller authorization or impersonation. The request fails closed;
	// impersonation does not try later rules.
	DetailOPAEvaluationFailed FailureDetail = "opa_evaluation_failed"
	// DetailOPADecisionInvalid means an OPA decision was undefined for the request or was not
	// exactly one allow or deny object during third-party caller authorization or impersonation.
	// Give the policy a default decision. Impersonation does not try later rules.
	DetailOPADecisionInvalid FailureDetail = "opa_decision_invalid"
	// DetailAgentMissing means no registered agent matches the agent ID that the token claims resolve to, or that the
	// impersonation `audience` names, in which case the caller may have named the wrong agent.
	DetailAgentMissing FailureDetail = "agent_missing"
	// DetailAgentInvalid means the agent ID from the token claims is not a valid agent UUID, or the client ID that
	// it is resolved from matches several registered agents.
	DetailAgentInvalid FailureDetail = "agent_invalid"
	// DetailAgentRepositoryUnavailable means looking up the agent in storage failed for a reason other than the
	// agent not existing.
	DetailAgentRepositoryUnavailable FailureDetail = "agent_repository_unavailable"
	// DetailResourceUnregistered means no registered service lists the requested resource among its protected
	// resources.
	DetailResourceUnregistered FailureDetail = "resource_unregistered"
	// DetailResourceAmbiguous means more than one registered service claims the requested resource; storage keeps
	// each resource unique to one service, so the broker does not currently set it.
	DetailResourceAmbiguous FailureDetail = "resource_ambiguous"
	// DetailResourceRepositoryUnavailable means looking up the service for the resource failed in storage, or an
	// access evaluation could not load canonical service IDs.
	DetailResourceRepositoryUnavailable FailureDetail = "resource_repository_unavailable"
	// DetailGrantMissing means the user has not granted the agent access or has revoked the grant, so the user must
	// consent on the agent's consent page.
	DetailGrantMissing FailureDetail = "grant_missing"
	// DetailGrantExpired means the user's grant for the agent has passed its expiry time, so the user must renew it
	// on the agent's consent page.
	DetailGrantExpired FailureDetail = "grant_expired"
	// DetailGrantEmpty means the user's grant for the agent has no permission set entries.
	DetailGrantEmpty FailureDetail = "grant_empty"
	// DetailGrantPermissionSetUndeclared means the grant references a permission set that the agent no longer
	// declares, or holds a capability that the agent's entry for that set no longer declares.
	DetailGrantPermissionSetUndeclared FailureDetail = "grant_permission_set_undeclared"
	// DetailGrantPermissionSetMissing means the grant references a permission set or capability that no longer
	// exists, or a capability its permission set no longer includes, even one unrelated to the requested service.
	DetailGrantPermissionSetMissing FailureDetail = "grant_permission_set_missing"
	// DetailGrantServiceOmitted means none of the grant's permission set entries includes the requested service.
	DetailGrantServiceOmitted FailureDetail = "grant_service_omitted"
	// DetailGrantServiceDefinitionMissing is no longer emitted: a service included by a grant is always defined by one
	// of its capabilities. It remains a recognized value so that existing consumers keep parsing it.
	DetailGrantServiceDefinitionMissing FailureDetail = "grant_service_definition_missing"
	// DetailGrantServiceRequirementExcluded means the grant covers the requested service, but the agent declares
	// service requirements that do not list it, so check those requirements.
	DetailGrantServiceRequirementExcluded FailureDetail = "grant_service_requirement_excluded"
	// DetailGrantScopeIntersectionEmpty means none of the scopes granted for the service is in the agent's required
	// scopes for it, so check those required scopes.
	DetailGrantScopeIntersectionEmpty FailureDetail = "grant_scope_intersection_empty"
	// DetailGrantRepositoryUnavailable means the broker could not read the user's grant, or the permission sets that
	// it references, from storage.
	DetailGrantRepositoryUnavailable FailureDetail = "grant_repository_unavailable"
	// DetailConsentIncludedSessionMissing means a service selected in the user's grant has no stored session,
	// so the user must connect it from the agent's consent page.
	DetailConsentIncludedSessionMissing FailureDetail = "consent_included_session_missing"
	// DetailConsentIncludedSessionUnusable means a selected service's session needs reconnection before consent is ready.
	DetailConsentIncludedSessionUnusable FailureDetail = "consent_included_session_unusable"
	// DetailConsentMandatorySessionMissing means an agent-required service has no stored session,
	// even when the grant did not select that service.
	DetailConsentMandatorySessionMissing FailureDetail = "consent_mandatory_session_missing"
	// DetailConsentMandatorySessionUnusable means an agent-required service's session needs reconnection.
	DetailConsentMandatorySessionUnusable FailureDetail = "consent_mandatory_session_unusable"
	// DetailConsentMandatoryScopeInsufficient means an agent-required service's session lacks a required scope.
	DetailConsentMandatoryScopeInsufficient FailureDetail = "consent_mandatory_scope_insufficient"
	// DetailSessionMissing means the user has no stored session for the service, so the user must connect it
	// through the `error_uri` of the `invalid_grant` response.
	DetailSessionMissing FailureDetail = "session_missing"
	// DetailAccessTokenExpired means the stored access token has expired and the session has no refresh token, so
	// the user must reconnect the service.
	DetailAccessTokenExpired FailureDetail = "access_token_expired"
	// DetailRefreshUnavailable means the broker had to renew the access token but found no usable refresh token, so
	// the user must reconnect the service.
	DetailRefreshUnavailable FailureDetail = "refresh_unavailable"
	// DetailRefreshRejected means the provider rejected the session's refresh token with `invalid_grant`, now or on
	// an earlier refresh, so the user must reconnect the service.
	DetailRefreshRejected FailureDetail = "refresh_rejected"
	// DetailProviderClientRejected means the provider answered the refresh, or the token request for a service
	// account, with `invalid_client` or `unauthorized_client`, so fix the client credentials or registration of the
	// service, or the credential of the service account.
	DetailProviderClientRejected FailureDetail = "provider_client_rejected"
	// DetailProviderRejected means the provider refused the refresh with a 4xx error that is neither a client
	// rejection nor `invalid_grant`, or refused the token request for a service account with a 4xx error that is no
	// client rejection, including `invalid_grant`.
	DetailProviderRejected FailureDetail = "provider_rejected"
	// DetailProviderUnavailable means the provider's token endpoint was unreachable, timed out or answered 429 or
	// 5xx during refresh or a token request for a service account, or signing the assertion failed.
	DetailProviderUnavailable FailureDetail = "provider_unavailable"
	// DetailProviderResponseInvalid means the provider answered the refresh with a success status but a malformed or
	// oversized body, or one without an access token. For a service account it also means a redirect, a token type
	// other than `Bearer`, a lifetime of zero or less, or a token that lacks a requested scope.
	DetailProviderResponseInvalid FailureDetail = "provider_response_invalid"
	// DetailSessionRepositoryUnavailable means the broker could not read or lock the stored session, or read the
	// service registration for a refresh.
	DetailSessionRepositoryUnavailable FailureDetail = "session_repository_unavailable"
	// DetailSessionChanged means the user reconnected the service while the broker refreshed or checked the stored
	// session, twice for a token release, so the broker returned no token from either session. A retry uses the new
	// session. It is not a storage failure.
	DetailSessionChanged FailureDetail = "session_changed"
	// DetailRefreshedTokenExpired means the access token of the unchanged session expired before the broker
	// released it, twice in a row, so the broker returned no token. It points to short provider token lifetimes or
	// slow refreshes, not to a reconnect. A retry renews the token. It also means that a token the provider issued
	// for a service account expired before the broker released it.
	DetailRefreshedTokenExpired FailureDetail = "refreshed_token_expired"
	// DetailSessionDecryptionFailed means the broker could not decrypt the session's stored tokens or the service's
	// client secret, so check the encryption keys.
	DetailSessionDecryptionFailed FailureDetail = "session_decryption_failed"
	// DetailSessionEncryptionFailed means the broker could not encrypt the tokens from a refresh before storing
	// them, so check the encryption keys.
	DetailSessionEncryptionFailed FailureDetail = "session_encryption_failed"
	// DetailSessionPersistenceFailed means the broker could not save refreshed tokens, or a recorded refresh
	// rejection, to the session store.
	DetailSessionPersistenceFailed FailureDetail = "session_persistence_failed"
	// DetailSessionConfiguration means the service's OAuth2 registration is missing, invalid or incomplete for a
	// refresh, or no key is configured to sign client assertions. For a service account it means that its credential or service has
	// no usable token endpoint or `resource` parameter.
	DetailSessionConfiguration FailureDetail = "session_configuration"
	// DetailCredentialSourceUnavailable means no credential files are configured for the service, or the broker could
	// not read them during refresh.
	DetailCredentialSourceUnavailable FailureDetail = "credential_source_unavailable" // #nosec G101 -- diagnostic detail code, not a credential.
	// DetailCredentialIdentityChanged means the service's configured client ID differs from the one that the session
	// recorded, or the session recorded none, or an Admin update changed the service's client ID after the session was
	// established (a Client-ID Invalidation, which a later change back does not undo), so the user must reconnect.
	DetailCredentialIdentityChanged FailureDetail = "credential_identity_changed" // #nosec G101 -- diagnostic detail code, not a credential.
	// DetailSessionScopeInsufficient means the user's stored session lacks scopes that the grant gives the agent for
	// the service, so the user must reconnect the service, which helps only if the service registration requests those
	// scopes.
	DetailSessionScopeInsufficient FailureDetail = "session_scope_insufficient"
	// DetailResponseWriteFailed means the broker could not encode or fully write its response to the client.
	DetailResponseWriteFailed FailureDetail = "response_write_failed"
	// DetailInternalUnclassified means the broker has no specific classification for the failure, and the failure
	// stage shows where it happened.
	DetailInternalUnclassified FailureDetail = "internal_unclassified"
	// DetailCallerCanceled means the request was canceled or its deadline passed before the broker finished it,
	// usually because the caller disconnected.
	DetailCallerCanceled FailureDetail = "caller_canceled"

	// RecoveryNone means the broker suggests no repair, as for a success, an invalid request, a policy or subject
	// category denial, or a cancellation.
	RecoveryNone RecoveryAction = "none"
	// RecoveryReconsent means a grant check denied the request, so the user should review the grant on the consent page
	// that the response links to, unless the failure detail points to the agent's service requirements.
	RecoveryReconsent RecoveryAction = "reconsent"
	// RecoveryReauthenticate means a fresh credential is needed, which the recovery target names: a subject token, a
	// client assertion or the user's session with the service.
	RecoveryReauthenticate RecoveryAction = "reauthenticate"
	// RecoveryFixConfiguration means an operator must correct the broker configuration or an agent or service
	// registration before the exchange can succeed.
	RecoveryFixConfiguration RecoveryAction = "fix_configuration"
	// RecoveryRetry means the failure is an infrastructure failure or unclassified, so a later request may succeed if
	// its cause was temporary.
	RecoveryRetry RecoveryAction = "retry"

	// TargetNone means the recovery action has no target, which holds for `none` and `retry`.
	TargetNone RecoveryTarget = "none"
	// TargetConsent means the user's grant for the agent, which the user manages on the agent's consent page; it
	// goes with `reconsent`.
	TargetConsent RecoveryTarget = "consent"
	// TargetSubjectIdentity means the subject token, or an impersonation actor token, which the caller must replace
	// with a new, valid one.
	TargetSubjectIdentity RecoveryTarget = "subject_identity"
	// TargetCallingClient means the calling client's client assertion, which the client must replace with a new,
	// valid one.
	TargetCallingClient RecoveryTarget = "calling_client"
	// TargetProviderSession means the user's stored session with the service, which the user reconnects through the
	// `error_uri` of the `invalid_grant` response.
	TargetProviderSession RecoveryTarget = "provider_session"
	// TargetBrokerConfiguration means the broker configuration or an agent or service registration, which an
	// operator must fix.
	TargetBrokerConfiguration RecoveryTarget = "broker_configuration"
	// TargetAgentDelegation means the agent's own grant, its declaration, its account link or the linked account's
	// ceiling, which an administrator repairs for an agent subject; nobody can consent for an agent.
	TargetAgentDelegation RecoveryTarget = "agent_delegation"
	// TargetServiceAccount means the linked service account itself, such as its expired stored credential, which an
	// administrator replaces.
	TargetServiceAccount RecoveryTarget = "service_account"

	// ExchangeThirdParty means the caller exchanged a subject token for the user's stored access token to a
	// registered service.
	// The broker also uses it when token exchange is not enabled.
	ExchangeThirdParty ExchangeKind = "third_party"
	// ExchangeImpersonation means the `audience` parameter selected a target agent, so the broker mints its own token
	// for the subject instead of returning a provider token.
	ExchangeImpersonation ExchangeKind = "impersonation"
)

const (
	// DetailSubjectCategoryIneligible means an impersonation rule does not allow the subject's category, human or
	// agent, or the subject is a different registered agent.
	DetailSubjectCategoryIneligible FailureDetail = "subject_category_ineligible"
	// DetailSubjectCategoryUnsupported means the agent-subject expression matched, so the subject token is an
	// agent's own token, which the approval endpoints reject.
	DetailSubjectCategoryUnsupported FailureDetail = "subject_category_unsupported"
)

const (
	// DetailGrantStale means the agent's own grant names a permission set or capability that the agent no longer
	// declares, or misses one that is now mandatory, so an administrator must rewrite the grant.
	DetailGrantStale FailureDetail = "grant_stale"
	// DetailAccountLinkMissing means the agent links no service account for the requested service.
	DetailAccountLinkMissing FailureDetail = "account_link_missing"
	// DetailAccountCeilingExceeded means the agent's effective scopes for the service are not within the linked
	// service account's ceiling.
	DetailAccountCeilingExceeded FailureDetail = "account_ceiling_exceeded"
	// DetailAccountKindUnsupported means the linked service account's kind cannot be used in this release.
	DetailAccountKindUnsupported FailureDetail = "account_kind_unsupported"
	// DetailAccountNotReady means the linked service account's status is not ready, for example because its stored
	// JWT has expired. Only the exchange checks it.
	DetailAccountNotReady FailureDetail = "account_not_ready"
	// DetailAccountRepositoryUnavailable means the broker could not read the agent's account link or the linked
	// service account.
	DetailAccountRepositoryUnavailable FailureDetail = "account_repository_unavailable"
	// DetailAccountDecryptionFailed means the broker could not decrypt the linked service account's credential, so
	// check the encryption keys.
	DetailAccountDecryptionFailed FailureDetail = "account_decryption_failed"
)

// NewDiagnosticFor classifies a failure for a subject of the given category. For an agent subject a grant denial
// that would ask a user to consent asks an administrator to repair the agent's delegation instead; every other
// classification, and every classification for a human or an unclassified subject, is that of NewDiagnostic.
func NewDiagnosticFor(category id.SubjectCategory, stage FailureStage, detail FailureDetail) Diagnostic {
	d := NewDiagnostic(stage, detail)
	if category == id.SubjectCategoryAgent && d.action == RecoveryReconsent {
		d.action, d.target = RecoveryFixConfiguration, TargetAgentDelegation
	}
	if category == id.SubjectCategoryAgent && (detail == DetailProviderClientRejected || detail == DetailProviderRejected || detail == DetailSessionConfiguration) {
		// The repair is the linked account's credential, its ceiling or its service.
		d.action, d.target = RecoveryFixConfiguration, TargetServiceAccount
	}
	if category == id.SubjectCategoryAgent && detail == DetailAgentMissing {
		// An agent subject naming an agent that is not registered, for example one an
		// administrator removed, is a refusal like a missing grant, not a broker misconfiguration.
		d.stage, d.outcome, d.action, d.target = StageGrantAuthorization, OutcomeAuthorizationDenied, RecoveryFixConfiguration, TargetAgentDelegation
	}
	return d
}

func NewDiagnostic(stage FailureStage, detail FailureDetail) Diagnostic {
	d := Diagnostic{outcome: OutcomeInfrastructureError, stage: boundedStage(stage), detail: detail,
		action: RecoveryRetry, target: TargetNone, kind: ExchangeThirdParty}
	switch detail {
	case DetailResourceMissing, DetailRequestMalformed:
		d.stage, d.outcome, d.action = StageRequestValidation, OutcomeInvalidRequest, RecoveryNone
	case DetailSubjectInvalid, DetailSubjectExpired:
		d.stage, d.outcome, d.action, d.target = StageSubjectValidation, OutcomeAuthenticationFailed, RecoveryReauthenticate, TargetSubjectIdentity
	case DetailClientInvalid, DetailClientExpired:
		d.stage, d.outcome, d.action, d.target = StageClientValidation, OutcomeAuthenticationFailed, RecoveryReauthenticate, TargetCallingClient
	case DetailSubjectCategoryUnsupported:
		d.stage, d.outcome, d.action = StageIdentityResolution, OutcomeAuthorizationDenied, RecoveryNone
	case DetailClientPolicyDenied, DetailSubjectCategoryIneligible:
		d.stage, d.outcome, d.action = StageClientAuthorization, OutcomeAuthorizationDenied, RecoveryNone
	case DetailOPAEvaluationFailed:
		d.stage = StageClientAuthorization
	case DetailOPADecisionInvalid:
		d.stage, d.outcome, d.action, d.target = StageClientAuthorization, OutcomeConfigurationError, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailCELConfiguration, DetailJWTConfiguration:
		d.outcome, d.action, d.target = OutcomeConfigurationError, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailAgentMissing, DetailAgentInvalid:
		d.stage, d.outcome, d.action, d.target = StageIdentityResolution, OutcomeConfigurationError, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailAgentRepositoryUnavailable:
		d.stage = StageIdentityResolution
	case DetailResourceUnregistered:
		d.stage, d.outcome, d.action = StageResourceResolution, OutcomeInvalidRequest, RecoveryNone
	case DetailResourceAmbiguous:
		d.stage, d.outcome, d.action, d.target = StageResourceResolution, OutcomeConfigurationError, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailResourceRepositoryUnavailable:
		d.stage = StageResourceResolution
	case DetailGrantMissing, DetailGrantExpired, DetailGrantEmpty, DetailGrantPermissionSetUndeclared,
		DetailGrantPermissionSetMissing, DetailGrantServiceOmitted, DetailGrantServiceDefinitionMissing,
		DetailGrantServiceRequirementExcluded, DetailGrantScopeIntersectionEmpty:
		d.stage, d.outcome, d.action, d.target = StageGrantAuthorization, OutcomeAuthorizationDenied, RecoveryReconsent, TargetConsent
	case DetailConsentIncludedSessionMissing, DetailConsentIncludedSessionUnusable,
		DetailConsentMandatorySessionMissing, DetailConsentMandatorySessionUnusable:
		d.stage, d.outcome, d.action, d.target = StageSessionLookup, OutcomeAuthorizationDenied, RecoveryReconsent, TargetConsent
	case DetailConsentMandatoryScopeInsufficient:
		d.stage, d.outcome, d.action, d.target = StageScopeValidation, OutcomeAuthorizationDenied, RecoveryReconsent, TargetConsent
	case DetailGrantRepositoryUnavailable:
		d.stage = StageGrantAuthorization
	case DetailGrantStale, DetailAccountLinkMissing, DetailAccountCeilingExceeded, DetailAccountKindUnsupported:
		d.stage, d.outcome, d.action, d.target = StageGrantAuthorization, OutcomeAuthorizationDenied, RecoveryFixConfiguration, TargetAgentDelegation
	case DetailAccountNotReady:
		d.stage, d.outcome, d.action, d.target = StageSessionLookup, OutcomeAuthorizationDenied, RecoveryFixConfiguration, TargetServiceAccount
	case DetailAccountDecryptionFailed:
		d.stage, d.action, d.target = StageSessionLookup, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailAccountRepositoryUnavailable:
		// Read at grant authorization by the resolver and at session lookup by the exchange; retain the origin's stage.
	case DetailSessionMissing:
		d.stage, d.outcome, d.action, d.target = StageSessionLookup, OutcomeReauthRequired, RecoveryReauthenticate, TargetProviderSession
	case DetailAccessTokenExpired, DetailRefreshUnavailable, DetailCredentialIdentityChanged:
		d.outcome, d.action, d.target = OutcomeReauthRequired, RecoveryReauthenticate, TargetProviderSession
	case DetailRefreshRejected:
		d.stage, d.outcome, d.action, d.target = StageRefresh, OutcomeReauthRequired, RecoveryReauthenticate, TargetProviderSession
	case DetailProviderClientRejected, DetailSessionConfiguration:
		d.outcome, d.action, d.target = OutcomeConfigurationError, RecoveryFixConfiguration, TargetBrokerConfiguration
	case DetailProviderRejected, DetailProviderUnavailable, DetailProviderResponseInvalid, DetailRefreshedTokenExpired:
		d.stage = StageRefresh
	case DetailSessionRepositoryUnavailable, DetailSessionChanged, DetailSessionDecryptionFailed, DetailSessionEncryptionFailed, DetailSessionPersistenceFailed,
		DetailCredentialSourceUnavailable, DetailJWKSUnavailable, DetailCELEvaluationFailed, DetailInternalUnclassified:
		// These failures can occur at more than one stage; retain the origin's stage.
	case DetailSessionScopeInsufficient:
		d.stage, d.outcome, d.action, d.target = StageScopeValidation, OutcomeReauthRequired, RecoveryReauthenticate, TargetProviderSession
	case DetailResponseWriteFailed:
		d.stage = StageResponseWrite
	case DetailCallerCanceled:
		d.outcome, d.action = OutcomeCanceled, RecoveryNone
	default:
		d.detail = DetailInternalUnclassified
	}
	return d
}

func boundedStage(stage FailureStage) FailureStage {
	switch stage {
	case StageRequestValidation, StageExchangeRouting, StageSubjectValidation, StageClientValidation, StageIdentityResolution,
		StageClientAuthorization, StageResourceResolution, StageGrantAuthorization, StageSessionLookup, StageRefresh,
		StageScopeValidation, StageResponseWrite:
		return stage
	default:
		return StageExchangeRouting
	}
}

func SuccessDiagnostic(kind ExchangeKind) Diagnostic {
	return Diagnostic{outcome: OutcomeSuccess, stage: StageNone, detail: DetailNone, action: RecoveryNone,
		target: TargetNone, kind: boundedExchangeKind(kind)}
}

func boundedExchangeKind(kind ExchangeKind) ExchangeKind {
	if kind == ExchangeImpersonation {
		return kind
	}
	return ExchangeThirdParty
}

func (d Diagnostic) Outcome() Outcome               { return d.outcome }
func (d Diagnostic) Stage() FailureStage            { return d.stage }
func (d Diagnostic) Detail() FailureDetail          { return d.detail }
func (d Diagnostic) RecoveryAction() RecoveryAction { return d.action }
func (d Diagnostic) RecoveryTarget() RecoveryTarget { return d.target }
func (d Diagnostic) ExchangeKind() ExchangeKind     { return d.kind }

// CapabilityID returns the capability that caused a grant failure, or the zero ID.
func (d Diagnostic) CapabilityID() id.CapabilityID { return d.capabilityID }

// WithCapability names the stale or undeclared capability that caused a grant failure.
func (d Diagnostic) WithCapability(capabilityID id.CapabilityID) Diagnostic {
	d.capabilityID = capabilityID
	return d
}

func (d Diagnostic) WithExchangeKind(kind ExchangeKind) Diagnostic {
	d.kind = boundedExchangeKind(kind)
	return d
}
