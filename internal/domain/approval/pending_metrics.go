package approval

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// PendingMetrics publishes the approval.pending gauge: the pending, unexpired approvals of each
// agent, counted in storage once per metric collection. Every broker instance reports the same
// counts. A failed count publishes nothing for that collection.
type PendingMetrics struct {
	repo         ports.ToolApprovalMetricsRepository
	logger       *slog.Logger
	gauge        metric.Int64ObservableGauge
	registration metric.Registration
	closeOnce    sync.Once
	closeErr     error
}

// NewPendingMetrics registers the approval.pending gauge on the global meter provider.
func NewPendingMetrics(repo ports.ToolApprovalMetricsRepository, logger *slog.Logger) *PendingMetrics {
	meter := otel.Meter("approval")
	gauge, err := meter.Int64ObservableGauge("approval.pending",
		metric.WithDescription("Pending, unexpired tool approvals by agent"), metric.WithUnit("{approval}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "approval.pending", "error", err)
	}
	m := &PendingMetrics{repo: repo, logger: logger, gauge: gauge}
	m.registration, err = meter.RegisterCallback(m.observe, gauge)
	if err != nil {
		logger.Warn("metric callback registration failed", "instrument", "approval.pending", "error", err)
	}
	return m
}

func (m *PendingMetrics) observe(ctx context.Context, observer metric.Observer) error {
	counts, err := m.repo.CountPendingByAgent(ctx)
	if err != nil {
		kind := storage.ErrorKindUnknown
		var storageErr *storage.StorageError
		if errors.As(err, &storageErr) {
			kind = storageErr.Kind
		}
		m.logger.WarnContext(ctx, "pending approval count failed", "error_kind", string(kind))
		return nil
	}
	for agentID, count := range counts {
		observer.ObserveInt64(m.gauge, int64(count), metric.WithAttributes(attribute.String("agent_id", agentID.String())))
	}
	return nil
}

// Close unregisters the gauge callback. It is safe to call more than once.
func (m *PendingMetrics) Close() error {
	m.closeOnce.Do(func() {
		if m.registration != nil {
			m.closeErr = m.registration.Unregister()
		}
	})
	return m.closeErr
}
