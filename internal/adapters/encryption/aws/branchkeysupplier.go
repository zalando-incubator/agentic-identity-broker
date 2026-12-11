package aws

import (
	"errors"
	"fmt"

	mpltypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographymaterialproviderssmithygeneratedtypes"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// errInvalidBranchKeySubject marks encryption-context subject validation failures returned by
// BranchKeyIdSupplier so classifySDKError can identify cross-subject mismatches through
// mpltypes.OpaqueError, which does not implement Unwrap.
var errInvalidBranchKeySubject = errors.New("invalid branch key subject in encryption context")

// BranchKeyIdSupplier implements IBranchKeyIdSupplier for the AWS hierarchical keyring.
// It resolves branch key IDs based on the typed branch-key subject embedded in the
// encryption context (for example service_id for third-party services or kid for signing keys).
type BranchKeyIdSupplier struct {
	provider ports.BranchKeyIdProvider
}

func NewBranchKeyIdSupplier(provider ports.BranchKeyIdProvider) *BranchKeyIdSupplier {
	return &BranchKeyIdSupplier{provider: provider}
}

// GetBranchKeyId returns a deterministic branch key identifier based on the encryption context.
// Called by the AWS Encryption SDK hierarchical keyring during encryption/decryption.
func (d *BranchKeyIdSupplier) GetBranchKeyId(input mpltypes.GetBranchKeyIdInput) (*mpltypes.GetBranchKeyIdOutput, error) {
	if d.provider == nil {
		return nil, mpltypes.OpaqueError{ErrObject: fmt.Errorf("branch key ID provider not configured")}
	}

	subject, err := domainencryption.BranchKeySubjectFromEncryptionContext(input.EncryptionContext)
	if err != nil {
		return nil, mpltypes.OpaqueError{ErrObject: fmt.Errorf("%w: %w", errInvalidBranchKeySubject, err)}
	}

	branchKeyID, err := d.provider.GenerateBranchKeyId(subject)
	if err != nil {
		return nil, mpltypes.OpaqueError{ErrObject: fmt.Errorf("failed to derive branch key ID from branch key subject: %w", err)}
	}

	return &mpltypes.GetBranchKeyIdOutput{BranchKeyId: branchKeyID}, nil
}

func (d *BranchKeyIdSupplier) GenerateBranchKeyId(subject domainencryption.BranchKeySubject) (string, error) {
	if d.provider == nil {
		return "", fmt.Errorf("branch key ID provider not configured")
	}
	return d.provider.GenerateBranchKeyId(subject)
}

func (d *BranchKeyIdSupplier) ExtractSubjectFromBranchKey(branchKeyID string) (domainencryption.BranchKeySubject, error) {
	if d.provider == nil {
		return domainencryption.BranchKeySubject{}, fmt.Errorf("branch key ID provider not configured")
	}
	return d.provider.ExtractSubjectFromBranchKey(branchKeyID)
}
