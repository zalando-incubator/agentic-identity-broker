package consent

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

// AgentGrantRejectionReason is a credential-free classification of a refused write.
type AgentGrantRejectionReason string

const (
	AgentGrantUndeclaredPermissionSet AgentGrantRejectionReason = "undeclared_permission_set"
	AgentGrantIneligibleCapability    AgentGrantRejectionReason = "ineligible_capability"
	AgentGrantDuplicateReference      AgentGrantRejectionReason = "duplicate_reference"
	AgentGrantUnknownReference        AgentGrantRejectionReason = "unknown_reference"
	AgentGrantEmptyPermissionSet      AgentGrantRejectionReason = "empty_permission_set"
	AgentGrantMissingAccountLink      AgentGrantRejectionReason = "missing_account_link"
	AgentGrantUnsupportedAccountKind  AgentGrantRejectionReason = "unsupported_account_kind"
	AgentGrantCeilingExceeded         AgentGrantRejectionReason = "ceiling_exceeded"
	AgentGrantInvalidExpiry           AgentGrantRejectionReason = "invalid_expiry"
	AgentGrantVersionMismatch         AgentGrantRejectionReason = "version_mismatch"
)

// AgentGrantValidationError carries only a safe public message and a closed diagnostic reason.
type AgentGrantValidationError struct {
	Reason  AgentGrantRejectionReason
	Message string
}

func (e *AgentGrantValidationError) Error() string { return e.Message }

func (*AgentGrantValidationError) Unwrap() error { return ErrGrantValidation }

// AgentGrantWriteError identifies the resolved target of a refused grant mutation.
type AgentGrantWriteError struct {
	AgentID id.AgentID
	Err     error
}

func (e *AgentGrantWriteError) Error() string { return e.Err.Error() }

func (e *AgentGrantWriteError) Unwrap() error { return e.Err }
