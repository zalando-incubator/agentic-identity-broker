package thirdparty

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"

var (
	ServiceCredentialChanged  = domainevent.MustDefine("service.thirdparty.credential_changed")
	ServiceCredentialRejected = domainevent.MustDefine("service.thirdparty.credential_rejected")
)
