package tokenexchange

import (
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
)

func sessionDiagnostic(err error) Diagnostic {
	return sessionDiagnosticFor(id.SubjectCategoryHuman, err)
}

func sessionDiagnosticFor(category id.SubjectCategory, err error) Diagnostic {
	var operationErr *oauth2session.OperationError
	if !errors.As(err, &operationErr) {
		return NewDiagnosticFor(category, StageSessionLookup, DetailInternalUnclassified)
	}
	metadata := operationErr.Metadata()
	stage := StageSessionLookup
	switch metadata.Operation() {
	case oauth2session.OperationRefresh, oauth2session.OperationServiceAccountToken:
		stage = StageRefresh
	case oauth2session.OperationScopeValidation:
		stage = StageScopeValidation
	case oauth2session.OperationUnknown, oauth2session.OperationSessionLookup, oauth2session.OperationCodeExchange:
	}
	var detail FailureDetail
	switch metadata.Detail() {
	case oauth2session.DetailSessionMissing:
		detail = DetailSessionMissing
	case oauth2session.DetailAccessTokenExpired:
		detail = DetailAccessTokenExpired
	case oauth2session.DetailRefreshUnavailable:
		detail = DetailRefreshUnavailable
	case oauth2session.DetailRefreshRejected:
		detail = DetailRefreshRejected
	case oauth2session.DetailClientIDInvalidated:
		detail = DetailCredentialIdentityChanged
	case oauth2session.DetailSessionChanged:
		detail = DetailSessionChanged
	case oauth2session.DetailRefreshedTokenExpired:
		detail = DetailRefreshedTokenExpired
	case oauth2session.DetailProviderClientRejected:
		detail = DetailProviderClientRejected
	case oauth2session.DetailProviderRejected:
		detail = DetailProviderRejected
	case oauth2session.DetailProviderUnavailable:
		detail = DetailProviderUnavailable
	case oauth2session.DetailProviderResponseInvalid:
		detail = DetailProviderResponseInvalid
	case oauth2session.DetailRepositoryUnavailable:
		detail = DetailSessionRepositoryUnavailable
	case oauth2session.DetailDecryptionFailed:
		detail = DetailSessionDecryptionFailed
	case oauth2session.DetailEncryptionFailed:
		detail = DetailSessionEncryptionFailed
	case oauth2session.DetailPersistenceFailed:
		detail = DetailSessionPersistenceFailed
	case oauth2session.DetailConfiguration:
		detail = DetailSessionConfiguration
	case oauth2session.DetailCredentialSourceUnavailable:
		detail = DetailCredentialSourceUnavailable
		var sourceErr *model.CredentialSourceError
		if errors.As(err, &sourceErr) && (sourceErr.Reason == model.CredentialSourceReasonIdentityMismatch || sourceErr.Reason == model.CredentialSourceReasonIdentityMissing) {
			detail = DetailCredentialIdentityChanged
		}
	case oauth2session.DetailCallerCanceled:
		detail = DetailCallerCanceled
	default:
		detail = DetailInternalUnclassified
	}
	return NewDiagnosticFor(category, stage, detail)
}
