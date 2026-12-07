package approval

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// failingQueryRepo fails every query with err.
type failingQueryRepo struct{ err error }

func (r failingQueryRepo) ListAllActive(context.Context, *id.Principal, []string) ([]*storage.ToolApproval, error) {
	return nil, r.err
}

func (r failingQueryRepo) FindPendingByKey(context.Context, id.Principal, id.AgentID, string, string) (*storage.ToolApproval, error) {
	return nil, r.err
}

func (r failingQueryRepo) ListPermanentByPrincipal(context.Context, id.Principal) ([]*storage.ToolApproval, error) {
	return nil, r.err
}

// principalSpans are the approval spans that act for one principal and carry it under the
// reserved approval.principal key (OPENTELEMETRY.md section 4.3).
var principalSpans = map[string]bool{
	"approval.created":        true,
	"approval.review":         true,
	"approval.approve":        true,
	"approval.deny":           true,
	"approval.list_pending":   true,
	"approval.list_permanent": true,
}

// TestService_SpanStatus asserts the kind, the status and error.type of each approval span
// (OPENTELEMETRY.md sections 3.3 and 3.4): every error that the operation returns is a failure,
// except caller cancellation. It also asserts the principal of the spans that carry one. The span
// pipeline renders that value through the principal policy at export.
func TestService_SpanStatus(t *testing.T) {
	principal := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	connectionErr := storage.NewStorageError("Approve", storage.ErrorKindConnection, errors.New("connection reset"), "database unavailable")
	permanent := storage.ApprovalPersistencePermanent

	newService := func(repo *mockApprovalRepo, queries ports.ToolApprovalQueryRepository) *Service {
		return NewService(repo, queries, nil, &mockSyncStateRepo{}, nil, NewApprovalRateLimiter(50, 1),
			NewApprovalSyncBroadcaster(0), 10*time.Minute, "https://broker.example.com", slog.New(slog.DiscardHandler))
	}
	request := func(tool string) CreateApprovalRequest {
		return CreateApprovalRequest{Principal: principal, AgentID: agentID, ToolName: tool, Arguments: map[string]any{"repo": "acme/app"}}
	}
	seed := func(repo *mockApprovalRepo, change func(*storage.ToolApproval)) id.ApprovalID {
		approval := makePendingApproval(principal, agentID)
		if change != nil {
			change(approval)
		}
		repo.approvals[approval.ID] = approval
		return approval.ID
	}

	tests := []struct {
		name      string
		span      string
		run       func(ctx context.Context, repo *mockApprovalRepo) error
		cancel    bool
		errorType string
	}{
		{
			name: "created",
			span: "approval.created",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).CreatePendingApproval(ctx, request("create_pull_request"))
				return err
			},
		},
		{
			name: "created rate limited",
			span: "approval.created",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				svc := newService(repo, nil)
				if _, err := svc.CreatePendingApproval(ctx, request("first_tool")); err != nil {
					return err
				}
				_, err := svc.CreatePendingApproval(ctx, request("second_tool"))
				return err
			},
			errorType: "rate_limited",
		},
		{
			name: "review",
			span: "approval.review",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).GetApproval(ctx, seed(repo, nil), principal)
				return err
			},
		},
		{
			name: "review expired",
			span: "approval.review",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				approvalID := seed(repo, func(a *storage.ToolApproval) { a.ExpiresAt = time.Now().Add(-time.Minute) })
				_, err := newService(repo, nil).GetApproval(ctx, approvalID, principal)
				return err
			},
			errorType: "gone",
		},
		{
			name: "approve",
			span: "approval.approve",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).ApproveApproval(ctx, seed(repo, nil), principal, ApproveRequest{Persistence: storage.ApprovalPersistenceOnce})
				return err
			},
		},
		{
			name: "approve invalid pattern",
			span: "approval.approve",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).ApproveApproval(ctx, seed(repo, nil), principal,
					ApproveRequest{Persistence: storage.ApprovalPersistenceOnce, ParamsPattern: map[string]string{"repo": "*"}})
				return err
			},
			errorType: "invalid_pattern",
		},
		{
			name: "approve storage failure",
			span: "approval.approve",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				repo.approveFunc = func(context.Context, id.ApprovalID, storage.ApprovalDecision, time.Time) (*storage.ToolApproval, error) {
					return nil, connectionErr
				}
				_, err := newService(repo, nil).ApproveApproval(ctx, seed(repo, nil), principal, ApproveRequest{Persistence: storage.ApprovalPersistenceOnce})
				return err
			},
			errorType: "storage",
		},
		{
			name: "approve canceled by the caller",
			span: "approval.approve",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				repo.approveFunc = func(context.Context, id.ApprovalID, storage.ApprovalDecision, time.Time) (*storage.ToolApproval, error) {
					return nil, storage.NewStorageError("Approve", storage.ErrorKindUnknown, context.Canceled, "approve failed")
				}
				_, err := newService(repo, nil).ApproveApproval(ctx, seed(repo, nil), principal, ApproveRequest{Persistence: storage.ApprovalPersistenceOnce})
				return err
			},
			cancel: true,
		},
		{
			name: "deny not pending",
			span: "approval.deny",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				approvalID := seed(repo, func(a *storage.ToolApproval) { a.Status = storage.ApprovalStatusApproved })
				_, err := newService(repo, nil).DenyApproval(ctx, approvalID, principal, nil)
				return err
			},
			errorType: "not_pending",
		},
		{
			name: "consume not consumable",
			span: "approval.consume",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).ConsumeApproval(ctx, seed(repo, nil), principal)
				return err
			},
			errorType: "not_consumable",
		},
		{
			name: "revoke not revocable",
			span: "approval.revoke",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, nil).RevokePermanentApproval(ctx, seed(repo, nil), principal)
				return err
			},
			errorType: "not_revocable",
		},
		{
			name: "revoke",
			span: "approval.revoke",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				approvalID := seed(repo, func(a *storage.ToolApproval) {
					a.Status = storage.ApprovalStatusApproved
					a.Persistence = &permanent
				})
				_, err := newService(repo, nil).RevokePermanentApproval(ctx, approvalID, principal)
				return err
			},
		},
		{
			name: "sync storage failure",
			span: "approval.sync",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, failingQueryRepo{err: connectionErr}).GetSyncState(ctx, nil, nil)
				return err
			},
			errorType: "storage",
		},
		{
			name: "list pending storage failure",
			span: "approval.list_pending",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, failingQueryRepo{err: connectionErr}).ListPendingApprovals(ctx, principal)
				return err
			},
			errorType: "storage",
		},
		{
			name: "list permanent",
			span: "approval.list_permanent",
			run: func(ctx context.Context, repo *mockApprovalRepo) error {
				_, err := newService(repo, &mockQueryRepo{}).ListPermanentApprovals(ctx, principal)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			previous := otel.GetTracerProvider()
			otel.SetTracerProvider(provider)
			t.Cleanup(func() {
				otel.SetTracerProvider(previous)
				_ = provider.Shutdown(context.Background())
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				cancel()
			}
			err := tt.run(ctx, newMockApprovalRepo())
			if wantErr := tt.errorType != "" || tt.cancel; (err != nil) != wantErr {
				t.Fatalf("error = %v, want error %t", err, wantErr)
			}

			var span sdktrace.ReadOnlySpan
			for _, ended := range recorder.Ended() {
				if ended.Name() == tt.span {
					span = ended
				}
			}
			if span == nil {
				t.Fatalf("no %s span", tt.span)
			}
			if span.SpanKind() != trace.SpanKindInternal {
				t.Errorf("kind = %s, want internal", span.SpanKind())
			}
			errorType, spanPrincipal := "", ""
			for _, attr := range span.Attributes() {
				switch attr.Key {
				case "error.type":
					errorType = attr.Value.AsString()
				case "approval.principal":
					spanPrincipal = attr.Value.AsString()
				}
			}
			if errorType != tt.errorType {
				t.Errorf("error.type = %q, want %q", errorType, tt.errorType)
			}
			if wantPrincipal := principalSpans[tt.span]; wantPrincipal && spanPrincipal != principal.String() {
				t.Errorf("approval.principal = %q, want %q", spanPrincipal, principal)
			} else if !wantPrincipal && spanPrincipal != "" {
				t.Errorf("approval.principal = %q on a span without one principal", spanPrincipal)
			}
			wantStatus := codes.Unset
			if tt.errorType != "" {
				wantStatus = codes.Error
			}
			if span.Status().Code != wantStatus {
				t.Errorf("status = %s, want %s", span.Status().Code, wantStatus)
			}
		})
	}
}
