package admin

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type agentGrantLifecycle interface {
	Get(context.Context, string) (*consent.AgentGrantView, error)
	Replace(context.Context, string, []storage.GrantedPermissionSetEntry, *time.Time, *storage.GrantRevision) (*consent.AgentGrantView, bool, error)
	Delete(context.Context, string, *storage.GrantRevision) error
}

type agentGrantPermissionSetReferences interface {
	ResolveID(context.Context, string) (id.PermissionSetID, error)
}

type agentGrantCapabilityReferences interface {
	ResolveCapabilityID(context.Context, string) (id.CapabilityID, error)
}

// AgentSelfGrantHandler exposes administrative Agent Grant lifecycle operations.
type AgentSelfGrantHandler struct {
	service      agentGrantLifecycle
	sets         agentGrantPermissionSetReferences
	capabilities agentGrantCapabilityReferences
	logger       *slog.Logger
}

func NewAgentSelfGrantHandler(service agentGrantLifecycle, logger *slog.Logger) *AgentSelfGrantHandler {
	return &AgentSelfGrantHandler{service: service, logger: logger}
}

// WithReferences supplies domain reference resolution for request identifiers.
func (h *AgentSelfGrantHandler) WithReferences(sets agentGrantPermissionSetReferences, capabilities agentGrantCapabilityReferences) *AgentSelfGrantHandler {
	h.sets, h.capabilities = sets, capabilities
	return h
}

func (h *AgentSelfGrantHandler) Get(w http.ResponseWriter, r *http.Request) {
	if !h.operator(w, r) {
		return
	}
	view, err := h.service.Get(r.Context(), chi.URLParam(r, "agent-id"))
	if err != nil {
		h.domainError(w, r, err)
		return
	}
	h.writeGrant(w, http.StatusOK, view)
}

func (h *AgentSelfGrantHandler) Replace(w http.ResponseWriter, r *http.Request) {
	if !h.operator(w, r) {
		return
	}
	request, ok := h.decode(w, r)
	if !ok {
		return
	}
	expected, ok := h.ifMatch(w, r)
	if !ok {
		return
	}
	entries, err := h.resolveEntries(r.Context(), request.Entries)
	if err != nil {
		h.domainError(w, r, err)
		return
	}
	view, created, err := h.service.Replace(r.Context(), chi.URLParam(r, "agent-id"), entries, request.Expiry, expected)
	if err != nil {
		h.domainError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/agents/"+view.Grant.AgentID.String()+"/self-grant")
	}
	h.writeGrant(w, status, view)
}

func (h *AgentSelfGrantHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.operator(w, r) {
		return
	}
	expected, ok := h.ifMatch(w, r)
	if !ok {
		return
	}
	if err := h.service.Delete(r.Context(), chi.URLParam(r, "agent-id"), expected); err != nil {
		h.domainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AgentSelfGrantHandler) operator(w http.ResponseWriter, r *http.Request) bool {
	_, ok := operatorPrincipalFromContext(r.Context(), h.logger)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
	}
	return ok
}

type agentGrantEntryRequest struct {
	SetID        *string   `json:"permission_set_id"`
	Capabilities []*string `json:"granted_capability_ids"`
}

type agentGrantRequest struct {
	Entries []agentGrantEntryRequest
	Expiry  *time.Time
}

func (h *AgentSelfGrantHandler) decode(w http.ResponseWriter, r *http.Request) (agentGrantRequest, bool) {
	var wire struct {
		Entries json.RawMessage `json:"granted_permission_sets"`
		Expiry  *time.Time      `json:"valid_until"`
	}
	var request agentGrantRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err == nil {
		err = agentGrantObject(body, &wire)
	}
	if err == nil && wire.Entries != nil {
		var entries []json.RawMessage
		if isJSONNull(wire.Entries) {
			err = errInvalidBody
		} else {
			err = jsonv2.Unmarshal(wire.Entries, &entries)
		}
		for _, raw := range entries {
			var entryWire struct {
				SetID        *string         `json:"permission_set_id"`
				Capabilities json.RawMessage `json:"granted_capability_ids"`
			}
			if err != nil {
				break
			}
			err = agentGrantObject(raw, &entryWire)
			if err != nil || entryWire.SetID == nil {
				err = errInvalidBody
				break
			}
			entry := agentGrantEntryRequest{SetID: entryWire.SetID}
			if entryWire.Capabilities != nil {
				if isJSONNull(entryWire.Capabilities) {
					err = errInvalidBody
					break
				}
				err = jsonv2.Unmarshal(entryWire.Capabilities, &entry.Capabilities)
				for _, value := range entry.Capabilities {
					if value == nil {
						err = errInvalidBody
					}
				}
			}
			request.Entries = append(request.Entries, entry)
		}
	}
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid request body", "request body must be one JSON object of at most 64 KiB with known members and valid member types")
		return request, false
	}
	request.Expiry = wire.Expiry
	return request, true
}

func agentGrantObject(body []byte, target any) error {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return errInvalidBody
	}
	return jsonv2.Unmarshal(body, target, jsonv2.RejectUnknownMembers(true))
}

func (h *AgentSelfGrantHandler) resolveEntries(ctx context.Context, requested []agentGrantEntryRequest) ([]storage.GrantedPermissionSetEntry, error) {
	var entries []storage.GrantedPermissionSetEntry
	for _, request := range requested {
		setID, err := h.sets.ResolveID(ctx, *request.SetID)
		if err != nil {
			return nil, agentGrantReferenceError(err, *request.SetID, "permission set")
		}
		entry := storage.GrantedPermissionSetEntry{PermissionSetID: setID}
		for _, reference := range request.Capabilities {
			capabilityID, err := h.capabilities.ResolveCapabilityID(ctx, *reference)
			if err != nil {
				return nil, agentGrantReferenceError(err, *reference, "capability")
			}
			entry.GrantedCapabilityIDs = append(entry.GrantedCapabilityIDs, capabilityID)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func agentGrantReferenceError(err error, reference, kind string) error {
	// UUID-shaped input rejected by a reference parser is a syntax error, not an outage.
	_, parseErr := uuid.Parse(reference)
	var storageErr *storage.StorageError
	malformedUUID := parseErr != nil && !errors.As(err, &storageErr) && len(reference) == 36 && reference[8] == '-' && reference[13] == '-' && reference[18] == '-' && reference[23] == '-'
	if unknownReference(err) || ports.IsNotFoundErr(err) || malformedUUID {
		return &consent.AgentGrantValidationError{Reason: consent.AgentGrantUnknownReference, Message: "unknown or invalid " + kind + " reference " + reference}
	}
	return err
}

func (h *AgentSelfGrantHandler) ifMatch(w http.ResponseWriter, r *http.Request) (*storage.GrantRevision, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return nil, true
	}
	if len(values) == 1 {
		value := strings.TrimSpace(values[0])
		if len(value) > 2 && value[0] == '"' && value[len(value)-1] == '"' {
			grant, version, found := strings.Cut(value[1:len(value)-1], ":")
			grantID, idErr := id.ParseGrantID(grant)
			number, versionErr := strconv.ParseInt(version, 10, 64)
			if found && idErr == nil && versionErr == nil && number > 0 && strconv.FormatInt(number, 10) == version && grantID.String() == grant {
				return &storage.GrantRevision{GrantID: grantID, Version: number}, true
			}
		}
	}
	h.writeError(w, http.StatusBadRequest, "invalid If-Match", "If-Match must be one strong ETag")
	return nil, false
}

func (h *AgentSelfGrantHandler) domainError(w http.ResponseWriter, r *http.Request, err error) {
	var validation *consent.AgentGrantValidationError
	switch {
	case errors.As(err, &validation) && agentGrantClosedReason(validation.Reason):
		h.rejected(r, err, validation.Reason)
		h.writeError(w, http.StatusBadRequest, "validation failed", validation.Message)
	case errors.Is(err, ports.ErrAgentGrantVersionMismatch):
		h.rejected(r, err, consent.AgentGrantVersionMismatch)
		h.writeError(w, http.StatusPreconditionFailed, "precondition failed", "self-grant version does not match")
	case errors.Is(err, consent.ErrAgentNotFound):
		h.writeError(w, http.StatusNotFound, "not found", "agent not found")
	case errors.Is(err, consent.ErrGrantNotFound):
		h.writeError(w, http.StatusNotFound, "not found", "agent has no self-grant")
	default:
		kind := storage.ErrorKindUnknown
		var storageErr *storage.StorageError
		if errors.As(err, &storageErr) {
			kind = storageErr.Kind
		}
		h.logger.ErrorContext(r.Context(), "agent grant request failed", "error_kind", kind)
		h.writeError(w, http.StatusInternalServerError, "internal server error", "")
	}
}

func agentGrantClosedReason(reason consent.AgentGrantRejectionReason) bool {
	switch reason {
	case consent.AgentGrantUndeclaredPermissionSet, consent.AgentGrantIneligibleCapability,
		consent.AgentGrantDuplicateReference, consent.AgentGrantUnknownReference,
		consent.AgentGrantEmptyPermissionSet, consent.AgentGrantMissingAccountLink,
		consent.AgentGrantUnsupportedAccountKind, consent.AgentGrantCeilingExceeded,
		consent.AgentGrantInvalidExpiry:
		return true
	default:
		return false
	}
}

func (h *AgentSelfGrantHandler) rejected(r *http.Request, err error, reason consent.AgentGrantRejectionReason) {
	fields := []any{"reason", reason}
	var rejected *consent.AgentGrantWriteError
	if errors.As(err, &rejected) {
		fields = append(fields, "agent_id", rejected.AgentID)
	}
	h.logger.WarnContext(r.Context(), "agent grant write rejected", fields...)
}

func agentGrantETag(revision storage.GrantRevision) string {
	return fmt.Sprintf("\"%s:%d\"", revision.GrantID, revision.Version)
}

func (h *AgentSelfGrantHandler) writeGrant(w http.ResponseWriter, status int, view *consent.AgentGrantView) {
	entries := view.Grant.GrantedPermissionSets
	if entries == nil {
		entries = []storage.GrantedPermissionSetEntry{}
	}
	var expiry *string
	if view.Grant.ValidUntil != nil {
		expiry = new(view.Grant.ValidUntil.UTC().Format(time.RFC3339Nano))
	}
	response := struct {
		Entries []storage.GrantedPermissionSetEntry `json:"granted_permission_sets"`
		Expiry  *string                             `json:"valid_until,omitempty"`
	}{entries, expiry}
	w.Header().Set("ETag", agentGrantETag(view.Revision))
	h.writeJSON(w, status, response)
}

func (h *AgentSelfGrantHandler) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *AgentSelfGrantHandler) writeError(w http.ResponseWriter, status int, code, message string) {
	h.writeJSON(w, status, ErrorResponse{Error: code, Message: message})
}
