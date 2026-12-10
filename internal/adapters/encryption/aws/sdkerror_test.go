package aws

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	mpltypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographymaterialproviderssmithygeneratedtypes"
	primitivestypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/primitives/awscryptographyprimitivessmithygeneratedtypes"
	esdktypes "github.com/aws/aws-encryption-sdk/releases/go/encryption-sdk/awscryptographyencryptionsdksmithygeneratedtypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
)

func TestClassifySDKError(t *testing.T) {
	contextMismatch := mpltypes.AwsCryptographicMaterialProvidersException{Message: sdkContextMismatchMessage}
	authenticationFailed := primitivestypes.AwsCryptographicPrimitivesError{Message: sdkAuthenticationFailedMessage}

	tests := map[string]struct {
		err  error
		want encryption.ErrorKind
	}{
		"context mismatch exception":         {contextMismatch, encryption.ErrorKindContextMismatch},
		"wrapped context mismatch exception": {fmt.Errorf("decrypt: %w", contextMismatch), encryption.ErrorKindContextMismatch},
		"authentication failure":             {authenticationFailed, encryption.ErrorKindIntegrityViolation},
		"authentication failure in collection": {
			mpltypes.CollectionOfErrors{ListOfErrors: []error{errors.New("other"), authenticationFailed}},
			encryption.ErrorKindIntegrityViolation,
		},
		"authentication failure in nested, wrapped collection": {
			fmt.Errorf("decrypt: %w", mpltypes.CollectionOfErrors{ListOfErrors: []error{
				mpltypes.CollectionOfErrors{ListOfErrors: []error{authenticationFailed}},
			}}),
			encryption.ErrorKindIntegrityViolation,
		},
		"other material providers exception": {
			mpltypes.AwsCryptographicMaterialProvidersException{Message: "Encryption context keys cannot contain reserved prefix 'aws-crypto-'"},
			"",
		},
		"context mismatch message on another exception type": {
			esdktypes.AwsEncryptionSdkException{Message: sdkContextMismatchMessage},
			"",
		},
		"other primitives error": {
			primitivestypes.AwsCryptographicPrimitivesError{Message: "authentication key unavailable"},
			"",
		},
		"collection without authentication failure": {
			mpltypes.CollectionOfErrors{ListOfErrors: []error{errors.New(sdkAuthenticationFailedMessage)}},
			"",
		},
		"context mismatch text without the exception": {errors.New(sdkContextMismatchMessage), ""},
		"authentication text without the error":       {errors.New("integrity authentication context"), ""},
		"deadline exceeded":                           {context.DeadlineExceeded, ""},
		"canceled":                                    {context.Canceled, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, classifySDKError(tt.err))
		})
	}
}

// TestSDKErrorClassificationWithRealSDK runs the AWS Encryption SDK with a raw AES keyring. It
// fails when a dependency update changes an error that classifySDKError relies on.
func TestSDKErrorClassificationWithRealSDK(t *testing.T) {
	const otherKEK = "IB8eHRwbGhkYFxYVFBMSERAPDg0MCwoJCAcGBQQDAgE="
	adapter, _, err := NewAWSEncryption("AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=", "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	otherAdapter, _, err := NewAWSEncryption(otherKEK, "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	encryptionContext := map[string]string{"service_id": "oauth2"}
	ciphertext, err := adapter.Encrypt(context.Background(), []byte("test-token"), encryptionContext)
	require.NoError(t, err)
	unsupportedVersion := append([]byte(nil), ciphertext...)
	unsupportedVersion[0] ^= 0xFF

	tests := map[string]struct {
		decrypt func() error
		want    encryption.ErrorKind
	}{
		"different value for a stored key": {
			func() error {
				_, err := adapter.Decrypt(context.Background(), ciphertext, map[string]string{"service_id": "github"})
				return err
			},
			encryption.ErrorKindContextMismatch,
		},
		"additional key": {
			func() error {
				_, err := adapter.Decrypt(context.Background(), ciphertext, map[string]string{"service_id": "oauth2", "kid": "k"})
				return err
			},
			encryption.ErrorKindIntegrityViolation,
		},
		"different key encryption key": {
			func() error {
				_, err := otherAdapter.Decrypt(context.Background(), ciphertext, encryptionContext)
				return err
			},
			encryption.ErrorKindIntegrityViolation,
		},
		"unsupported message version": {
			func() error {
				_, err := adapter.Decrypt(context.Background(), unsupportedVersion, encryptionContext)
				return err
			},
			encryption.ErrorKindDecryptionFailed,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := tt.decrypt()
			encErr, ok := errors.AsType[*encryption.EncryptionError](err)
			require.True(t, ok, "got %T: %v", err, err)
			assert.Equal(t, tt.want, encErr.Kind, "error: %v", err)
		})
	}

	t.Run("reserved encryption context key", func(t *testing.T) {
		_, err := adapter.Encrypt(context.Background(), []byte("test-token"), map[string]string{"aws-crypto-public-key": "x"})
		encErr, ok := errors.AsType[*encryption.EncryptionError](err)
		require.True(t, ok, "got %T: %v", err, err)
		assert.Equal(t, encryption.ErrorKindEncryptionFailed, encErr.Kind, "error: %v", err)
	})
}

func TestSDKErrorClassificationThroughAdapter(t *testing.T) {
	contextMismatch := fmt.Errorf("sdk: %w", mpltypes.AwsCryptographicMaterialProvidersException{Message: sdkContextMismatchMessage})
	authenticationFailed := mpltypes.CollectionOfErrors{ListOfErrors: []error{
		primitivestypes.AwsCryptographicPrimitivesError{Message: sdkAuthenticationFailedMessage},
	}}
	unclassified := esdktypes.AwsEncryptionSdkException{Message: "Invalid signature"}
	encryptionContext := map[string]string{"service_id": "oauth2"}

	tests := map[string]struct {
		sdkErr      error
		wantEncrypt encryption.ErrorKind
		wantDecrypt encryption.ErrorKind
	}{
		"context mismatch":      {contextMismatch, encryption.ErrorKindContextMismatch, encryption.ErrorKindContextMismatch},
		"authentication failed": {authenticationFailed, encryption.ErrorKindIntegrityViolation, encryption.ErrorKindIntegrityViolation},
		"unclassified":          {unclassified, encryption.ErrorKindEncryptionFailed, encryption.ErrorKindDecryptionFailed},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			adapter := &AWSAdapter{
				logger:           slog.New(slog.DiscardHandler),
				encryptionClient: &testMockEncryptionSDKClient{onCall: func(context.Context) error { return tt.sdkErr }},
			}

			_, encryptErr := adapter.Encrypt(context.Background(), []byte("test-token"), encryptionContext)
			_, decryptErr := adapter.Decrypt(context.Background(), []byte("ciphertext"), encryptionContext)

			for _, got := range []struct {
				err  error
				want encryption.ErrorKind
			}{{encryptErr, tt.wantEncrypt}, {decryptErr, tt.wantDecrypt}} {
				encErr, ok := errors.AsType[*encryption.EncryptionError](got.err)
				require.True(t, ok, "got %T: %v", got.err, got.err)
				assert.Equal(t, got.want, encErr.Kind)
				assert.Equal(t, tt.sdkErr, errors.Unwrap(got.err))
			}
		})
	}

	t.Run("context that ends during the call takes precedence over a classified SDK error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		adapter := &AWSAdapter{
			logger: slog.New(slog.DiscardHandler),
			encryptionClient: &testMockEncryptionSDKClient{onCall: func(context.Context) error {
				cancel()
				return contextMismatch
			}},
		}

		_, err := adapter.Decrypt(ctx, []byte("ciphertext"), encryptionContext)

		encErr, ok := errors.AsType[*encryption.EncryptionError](err)
		require.True(t, ok, "got %T: %v", err, err)
		assert.Equal(t, encryption.ErrorKindKEKUnavailable, encErr.Kind)
	})
}
