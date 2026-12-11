package aws

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	keystore "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographykeystoresmithygenerated"
	keystoretypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographykeystoresmithygeneratedtypes"
	mpl "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographymaterialproviderssmithygenerated"
	mpltypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/mpl/awscryptographymaterialproviderssmithygeneratedtypes"
	primitivestypes "github.com/aws/aws-cryptographic-material-providers-library/releases/go/primitives/awscryptographyprimitivessmithygeneratedtypes"
	client "github.com/aws/aws-encryption-sdk/releases/go/encryption-sdk/awscryptographyencryptionsdksmithygenerated"
	esdktypes "github.com/aws/aws-encryption-sdk/releases/go/encryption-sdk/awscryptographyencryptionsdksmithygeneratedtypes"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/branchkey"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
)

func TestClassifySDKError(t *testing.T) {
	contextMismatch := mpltypes.AwsCryptographicMaterialProvidersException{Message: sdkContextMismatchMessage}
	authenticationFailed := primitivestypes.AwsCryptographicPrimitivesError{Message: sdkAuthenticationFailedMessage}
	invalidSubject := mpltypes.OpaqueError{ErrObject: fmt.Errorf("%w: ambiguous subject", errInvalidBranchKeySubject)}

	tests := map[string]struct {
		err  error
		want encryption.ErrorKind
	}{
		"context mismatch exception":              {contextMismatch, encryption.ErrorKindContextMismatch},
		"wrapped context mismatch exception":      {fmt.Errorf("decrypt: %w", contextMismatch), encryption.ErrorKindContextMismatch},
		"branch key subject opaque error":         {invalidSubject, encryption.ErrorKindContextMismatch},
		"wrapped branch key subject opaque error": {fmt.Errorf("decrypt: %w", invalidSubject), encryption.ErrorKindContextMismatch},
		"branch key subject opaque error in collection": {
			mpltypes.CollectionOfErrors{ListOfErrors: []error{errors.New("other"), invalidSubject}},
			encryption.ErrorKindContextMismatch,
		},
		"authentication failure": {authenticationFailed, encryption.ErrorKindIntegrityViolation},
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
		"branch key subject text without sentinel in opaque error": {
			mpltypes.OpaqueError{ErrObject: errors.New(errInvalidBranchKeySubject.Error())},
			"",
		},
		"other opaque error":                    {mpltypes.OpaqueError{ErrObject: errors.New("provider not configured")}, ""},
		"non-error opaque object":               {mpltypes.OpaqueError{ErrObject: "opaque string"}, ""},
		"authentication text without the error": {errors.New("integrity authentication context"), ""},
		"deadline exceeded":                     {context.DeadlineExceeded, ""},
		"canceled":                              {context.Canceled, ""},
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

	t.Run("hierarchical keyring cross-subject decryption", func(t *testing.T) {
		ksClient, err := keystore.NewClient(keystoretypes.KeyStoreConfig{
			DdbTableName: "TestBranchKeys",
			KmsConfiguration: &keystoretypes.KMSConfigurationMemberkmsKeyArn{
				Value: "arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012",
			},
			LogicalKeyStoreName: "TestKeyStore",
			DdbClient:           dynamodb.New(dynamodb.Options{Region: "us-east-1"}),
			KmsClient:           kms.New(kms.Options{Region: "us-east-1"}),
		})
		require.NoError(t, err)
		matProvider, err := mpl.NewClient(mpltypes.MaterialProvidersConfig{})
		require.NoError(t, err)
		hierarchicalKeyring, err := matProvider.CreateAwsKmsHierarchicalKeyring(context.Background(), mpltypes.CreateAwsKmsHierarchicalKeyringInput{
			KeyStore:            ksClient,
			BranchKeyIdSupplier: NewBranchKeyIdSupplier(branchkey.NewDefaultProvider()),
			TtlSeconds:          int64(DefaultBranchKeyTTL.Seconds()),
		})
		require.NoError(t, err)
		policy := mpltypes.ESDKCommitmentPolicyRequireEncryptRequireDecrypt
		encClient, err := client.NewClient(esdktypes.AwsEncryptionSdkConfig{
			CommitmentPolicy: &policy,
		})
		require.NoError(t, err)
		hierarchicalAdapter := &AWSAdapter{
			encryptionClient: encClient,
			keyring:          hierarchicalKeyring,
			logger:           slog.New(slog.DiscardHandler),
		}

		kidContext := map[string]string{"kid": "kid-123"}
		serviceContext := map[string]string{"service_id": "550e8400-e29b-41d4-a716-446655440000"}

		kidCiphertext, err := adapter.Encrypt(context.Background(), []byte("test-token"), kidContext)
		require.NoError(t, err)
		serviceCiphertext, err := adapter.Encrypt(context.Background(), []byte("test-token"), serviceContext)
		require.NoError(t, err)

		for name, tc := range map[string]struct {
			ciphertext []byte
			decryptCtx map[string]string
		}{
			"kid ciphertext decrypted with service_id": {kidCiphertext, serviceContext},
			"service_id ciphertext decrypted with kid": {serviceCiphertext, kidContext},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := hierarchicalAdapter.Decrypt(context.Background(), tc.ciphertext, tc.decryptCtx)
				encErr, ok := errors.AsType[*encryption.EncryptionError](err)
				require.True(t, ok, "got %T: %v", err, err)
				assert.Equal(t, encryption.ErrorKindContextMismatch, encErr.Kind, "error: %v", err)
			})
		}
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
