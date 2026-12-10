package aws

import (
	"errors"

	mpltypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographymaterialproviderssmithygeneratedtypes"
	primitivestypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/primitives/awscryptographyprimitivessmithygeneratedtypes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
)

// The AWS Encryption SDK and the Material Providers Library set no error code on their
// exceptions, so the exception type and its Message field are the only distinction between
// failure classes. The tests that run the SDK with a raw AES keyring fail when a dependency
// update changes one of these messages.
const (
	// sdkContextMismatchMessage is the Message of the Material Providers exception for a
	// decryption whose encryption context has a different value for a stored key.
	sdkContextMismatchMessage = "Encryption context does not match reproduced encryption context."
	// sdkAuthenticationFailedMessage is the Message of the primitives error for an AES-GCM tag
	// that does not verify. The keyring reports it in a collection when it cannot decrypt any
	// encrypted data key.
	sdkAuthenticationFailedMessage = "cipher: message authentication failed"
)

// classifySDKError returns ErrorKindContextMismatch or ErrorKindIntegrityViolation when err is
// an SDK failure of that class, and an empty kind for every other error.
func classifySDKError(err error) encryption.ErrorKind {
	if hasSDKContextMismatch(err) {
		return encryption.ErrorKindContextMismatch
	}
	if hasSDKAuthenticationFailure(err) {
		return encryption.ErrorKindIntegrityViolation
	}
	return ""
}

// hasSDKContextMismatch reports whether err is a Material Providers context-mismatch exception
// or a BranchKeyIdSupplier subject-validation failure inside an OpaqueError or collection.
// Neither mpltypes.OpaqueError nor mpltypes.CollectionOfErrors implements Unwrap.
func hasSDKContextMismatch(err error) bool {
	if exception, ok := errors.AsType[mpltypes.AwsCryptographicMaterialProvidersException](err); ok &&
		exception.Message == sdkContextMismatchMessage {
		return true
	}
	if opaque, ok := errors.AsType[mpltypes.OpaqueError](err); ok {
		if inner, ok := opaque.ErrObject.(error); ok && errors.Is(inner, errInvalidBranchKeySubject) {
			return true
		}
	}
	if collection, ok := errors.AsType[mpltypes.CollectionOfErrors](err); ok {
		for _, listed := range collection.ListOfErrors {
			if hasSDKContextMismatch(listed) {
				return true
			}
		}
	}
	return false
}

// hasSDKAuthenticationFailure reports whether err, or an error in an SDK collection of errors,
// is a failed AES-GCM tag verification. The SDK collections do not implement Unwrap.
func hasSDKAuthenticationFailure(err error) bool {
	if primitive, ok := errors.AsType[primitivestypes.AwsCryptographicPrimitivesError](err); ok &&
		primitive.Message == sdkAuthenticationFailedMessage {
		return true
	}
	if collection, ok := errors.AsType[mpltypes.CollectionOfErrors](err); ok {
		for _, listed := range collection.ListOfErrors {
			if hasSDKAuthenticationFailure(listed) {
				return true
			}
		}
	}
	return false
}
