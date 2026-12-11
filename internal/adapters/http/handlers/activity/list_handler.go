// Package activity serves GET /api/me/activity.
package activity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/activity"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Service is the part of the activity service that the handler calls.
type Service interface {
	Available() bool
	List(ctx context.Context, request activity.ListRequest) (activity.Page, error)
}

var _ Service = (*activity.Service)(nil)

// ListHandler handles GET /api/me/activity.
type ListHandler struct {
	service Service
	logger  *slog.Logger
}

func NewListHandler(service Service, logger *slog.Logger) *ListHandler {
	if logger == nil {
		panic("activity.NewListHandler: logger must not be nil")
	}
	return &ListHandler{service: service, logger: logger}
}

type pageResponse struct {
	Data       []entryResponse `json:"data"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

type entryResponse struct {
	ID         string         `json:"id"`
	Event      string         `json:"event"`
	OccurredAt string         `json:"occurred_at"`
	Attributes map[string]any `json:"attributes"`
}

type errorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func (h *ListHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	principalValue, ok := principal.FromContext(r.Context())
	if !ok || principalValue.IsZero() {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	// Availability comes first, so that an unavailable deployment answers every request alike.
	if !h.service.Available() {
		writeUnavailable(w)
		return
	}
	// url.ParseQuery reports a query that cannot be decoded. r.URL.Query() drops such pairs.
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 0 {
		writeError(w, http.StatusBadRequest, "bad request", "query parameter is not supported")
		return
	}

	page, err := h.service.List(r.Context(), activity.ListRequest{Principal: principalValue})
	switch {
	case errors.Is(err, activity.ErrUnavailable):
		writeUnavailable(w)
	case err != nil:
		httpmiddleware.FinalizeRequestSecurityContext(r.Context())
		// The error value can quote a stored row, so only its kind is logged.
		h.logger.ErrorContext(r.Context(), "activity read failed",
			"event", "activity.read.failed",
			"error_kind", errorKind(err))
		writeError(w, http.StatusInternalServerError, "internal server error", "an unexpected error occurred")
	default:
		writeJSON(w, http.StatusOK, newPageResponse(page))
	}
}

func newPageResponse(page activity.Page) pageResponse {
	response := pageResponse{Data: make([]entryResponse, len(page.Entries)), NextCursor: page.NextCursor}
	for i, entry := range page.Entries {
		attributes := entry.Attributes
		if attributes == nil {
			attributes = map[string]any{}
		}
		response.Data[i] = entryResponse{
			ID:         entry.ID.String(),
			Event:      entry.Event,
			OccurredAt: entry.OccurredAt.UTC().Format(time.RFC3339Nano),
			Attributes: attributes,
		}
	}
	return response
}

func errorKind(err error) string {
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		return string(storageErr.Kind)
	}
	return string(storage.ErrorKindUnknown)
}

func writeUnavailable(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not found", "activity is not available")
}

func writeError(w http.ResponseWriter, statusCode int, code, message string) {
	writeJSON(w, statusCode, errorResponse{Error: code, Message: message})
}

// writeJSON encodes before it writes the status, so a response is never a partial page.
func writeJSON(w http.ResponseWriter, statusCode int, data any) {
	body, err := json.Marshal(data)
	if err != nil {
		statusCode = http.StatusInternalServerError
		body = []byte(`{"error":"internal server error","message":"an unexpected error occurred"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_, _ = w.Write(body)
}
