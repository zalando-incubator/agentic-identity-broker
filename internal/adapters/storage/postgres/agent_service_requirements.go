package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var _ ports.AgentServiceRequirementRepository = (*AgentRepository)(nil)

// WithLockedServiceRequirements implements ports.AgentServiceRequirementRepository. FOR NO KEY
// UPDATE excludes other writers and deletion of the row, but not the FOR KEY SHARE locks of
// refresh-token rotation and of inserts that reference the agent.
func (r *AgentRepository) WithLockedServiceRequirements(ctx context.Context, agentID id.AgentID,
	change func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error)) error {
	const operation = "WithLockedServiceRequirements"
	lockCtx, endLockSpan := startStorageSpan(ctx, "storage.lock.agent_service_requirements", operation)
	txCtx, cancelTx := context.WithCancel(lockCtx)
	defer cancelTx()
	tx, current, err := r.lockAgentDefinition(txCtx, cancelTx, operation, agentID)
	endLockSpan(err)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	write, err := change(ctx, current)
	if err != nil || write == nil {
		return err
	}

	commitCtx, endCommitSpan := startStorageSpan(ctx, "storage.commit_locked.agent_service_requirements", operation)
	err = r.withinWriteTimeout(commitCtx, cancelTx, operation, func(writeCtx context.Context) error {
		if err := storeServiceRequirements(writeCtx, tx, operation, agentID, write); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to commit service requirements")
		}
		return nil
	})
	endCommitSpan(err)
	return err
}

func (r *AgentRepository) lockAgentDefinition(txCtx context.Context, cancelTx context.CancelFunc, operation string, agentID id.AgentID) (*sql.Tx, *storage.Agent, error) {
	if r.adapter.db == nil {
		return nil, nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	var tx *sql.Tx
	err := r.withinWriteTimeout(txCtx, cancelTx, operation, func(lockCtx context.Context) error {
		var err error
		if tx, err = r.adapter.db.BeginTx(txCtx, nil); err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to begin transaction")
		}
		var locked id.AgentID
		err = tx.QueryRowContext(lockCtx, `SELECT id FROM agents WHERE id = $1 FOR NO KEY UPDATE`, agentID).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
		}
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to lock agent")
		}
		return nil
	})
	var current *storage.Agent
	if err == nil {
		current, err = r.readDefinition(txCtx, tx, operation, agentID)
	}
	if err != nil {
		if tx != nil {
			_ = tx.Rollback()
		}
		return nil, nil, err
	}
	return tx, current, nil
}

func storeServiceRequirements(ctx context.Context, tx *sql.Tx, operation string, agentID id.AgentID, write *storage.ServiceRequirementsWrite) error {
	if write.Written != nil {
		var locked id.ServiceID
		err := tx.QueryRowContext(ctx, `SELECT id FROM thirdparty_oauth2_services WHERE id = $1 FOR SHARE`, *write.Written).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return storage.NewStorageError(operation, storage.ErrorKindNotFound,
				fmt.Errorf("service %s: %w", *write.Written, ports.ErrRequiredServiceNotFound), "service not found")
		}
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to lock service")
		}
	}
	var requirements []byte
	if len(write.Requirements) > 0 {
		var err error
		if requirements, err = json.Marshal(write.Requirements); err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "failed to marshal service_requirements to JSON")
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET service_requirements = $2, updated_at = $3 WHERE id = $1`,
		agentID, requirements, write.UpdatedAt); err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to update service requirements")
	}
	return nil
}

// withinWriteTimeout limits step with the write timeout. It cancels the transaction when the
// timeout passes, because the start and the commit of a transaction take no context of their own.
func (r *AgentRepository) withinWriteTimeout(ctx context.Context, cancelTx context.CancelFunc, operation string, step func(context.Context) error) error {
	stepCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	stop := context.AfterFunc(stepCtx, cancelTx)
	defer stop()
	err := step(stepCtx)
	if err != nil && errors.Is(stepCtx.Err(), context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, stepCtx.Err(), "operation exceeded timeout")
	}
	return err
}
