package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"
)

const providerColumns = `
	s.id, s.canonical_id, s.display_name, s.client_id, s.client_secret_encrypted, s.token_endpoint_auth_method, s.oauth2_flavor, s.issuer_uri,
	s.enable_discovery, s.metadata_url, s.resource_url, s.client_method, s.resource_explicit,
	s.discovery_last_attempt_at, s.discovery_last_success_at, s.discovery_failure_reason,
	s.token_endpoint, s.authorize_endpoint, s.scopes,
	COALESCE((SELECT array_agg(pr.resource_uri ORDER BY pr.resource_uri)
	          FROM service_protected_resources pr WHERE pr.service_id = s.id), ARRAY[]::text[]),
	s.authorization_params, s.created_at, s.updated_at, s.version, s.credential_source, s.credential_source_transitioned, s.client_registration, s.icon_svg, s.labels, s.annotations, s.client_identity_epoch,
	s.credential_changed_at`

type PostgresThirdpartyOAuth2ProviderRepository struct{ adapter *Adapter }

func NewPostgresThirdpartyOAuth2ProviderRepository(adapter *Adapter) *PostgresThirdpartyOAuth2ProviderRepository {
	return &PostgresThirdpartyOAuth2ProviderRepository{adapter: adapter}
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) Create(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.create.thirdparty_provider", "CreateThirdpartyOAuth2Provider")
	defer func() { endSpan(err) }()

	if err := r.requireDB("CreateThirdpartyOAuth2Provider"); err != nil {
		return err
	}
	if entity == nil || entity.ID.IsZero() {
		return storage.NewStorageError("CreateThirdpartyOAuth2Provider", storage.ErrorKindValidation, nil, "provider and provider ID are required")
	}
	record, err := entityToRecord(entity)
	if err != nil {
		return storage.NewStorageError("CreateThirdpartyOAuth2Provider", storage.ErrorKindValidation, err, "failed to convert entity to record")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return providerStorageError("CreateThirdpartyOAuth2Provider", err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(execCtx, `INSERT INTO thirdparty_oauth2_services (
		id, canonical_id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, oauth2_flavor, issuer_uri,
		enable_discovery, metadata_url, resource_url, client_method, resource_explicit,
		discovery_last_attempt_at, discovery_last_success_at, discovery_failure_reason,
		token_endpoint, authorize_endpoint, scopes, authorization_params, created_at, updated_at,
		credential_source, credential_source_transitioned, client_registration, version, icon_svg, labels, annotations, credential_changed_at
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,FALSE,$24,1,$25,$26,$27,$28)`,
		record.ID, record.CanonicalID, record.DisplayName, record.ClientID, record.SecretCiphertext, record.TokenEndpointAuthMethod, record.Flavor, record.IssuerURI,
		record.EnableDiscovery, record.MetadataURL, record.ResourceURL, record.ClientMethod, record.ResourceExplicit,
		record.DiscoveryLastAttemptAt, record.DiscoveryLastSuccessAt, record.DiscoveryFailureReason,
		record.TokenEndpoint, record.AuthorizeEndpoint, record.Scopes, record.AuthorizationParams, record.CreatedAt, record.UpdatedAt, record.CredentialSource, record.ClientRegistration, record.IconSVG, record.Labels, record.Annotations, record.CredentialChangedAt)
	if err != nil {
		return providerStorageError("CreateThirdpartyOAuth2Provider", err, "failed to create provider")
	}
	if err = insertProtectedResources(execCtx, tx, entity.ID, record.ProtectedResources); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return providerStorageError("CreateThirdpartyOAuth2Provider", err, "failed to commit transaction")
	}
	entity.Version = 1
	entity.CredentialSource = model.CredentialSource(record.CredentialSource)
	entity.ClientRegistration = model.ClientRegistration(record.ClientRegistration)
	entity.CredentialSourceTransitioned = false
	return nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) Get(ctx context.Context, serviceID id.ServiceID) (_ *model.ThirdpartyOAuth2ProviderEntity, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get.thirdparty_provider", "GetThirdpartyOAuth2Provider")
	defer func() { endSpan(err) }()

	if err := r.requireDB("GetThirdpartyOAuth2Provider"); err != nil {
		return nil, err
	}
	if serviceID.IsZero() {
		return nil, storage.NewStorageError("GetThirdpartyOAuth2Provider", storage.ErrorKindValidation, nil, "provider ID cannot be empty")
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	record, err := scanProvider(r.adapter.db.QueryRowContext(queryCtx, `SELECT `+providerColumns+` FROM thirdparty_oauth2_services s WHERE s.id = $1`, serviceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.NewStorageError("GetThirdpartyOAuth2Provider", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if err != nil {
		return nil, providerStorageError("GetThirdpartyOAuth2Provider", err, "failed to get provider")
	}
	return recordToEntity(record)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) GetByIDs(ctx context.Context, ids []id.ServiceID) (_ []*model.ThirdpartyOAuth2ProviderEntity, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_by_ids.thirdparty_provider", "GetThirdpartyOAuth2ProvidersByIDs")
	defer func() { endSpan(err) }()

	if err := r.requireDB("GetThirdpartyOAuth2ProvidersByIDs"); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []*model.ThirdpartyOAuth2ProviderEntity{}, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	rows, err := r.adapter.db.QueryContext(queryCtx, `SELECT `+providerColumns+` FROM thirdparty_oauth2_services s WHERE s.id = ANY($1::uuid[])`, pq.Array(ids))
	if err != nil {
		return nil, providerStorageError("GetThirdpartyOAuth2ProvidersByIDs", err, "failed to get providers")
	}
	defer func() { _ = rows.Close() }()
	byID := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(ids))
	for rows.Next() {
		record, err := scanProvider(rows)
		if err != nil {
			return nil, providerStorageError("GetThirdpartyOAuth2ProvidersByIDs", err, "failed to scan provider")
		}
		entity, err := recordToEntity(record)
		if err != nil {
			return nil, err
		}
		byID[entity.ID] = entity
	}
	if err := rows.Err(); err != nil {
		return nil, providerStorageError("GetThirdpartyOAuth2ProvidersByIDs", err, "failed to iterate providers")
	}
	result := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(byID))
	for _, serviceID := range ids {
		if entity := byID[serviceID]; entity != nil {
			result = append(result, entity)
			delete(byID, serviceID)
		}
	}
	return result, nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) GetByCanonicalID(ctx context.Context, canonicalID string) (_ *model.ThirdpartyOAuth2ProviderEntity, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_by_canonical_id.thirdparty_provider", "GetThirdpartyOAuth2ProviderByCanonicalID")
	defer func() { endSpan(err) }()

	if err := r.requireDB("GetThirdpartyOAuth2ProviderByCanonicalID"); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var serviceID id.ServiceID
	if err := r.adapter.db.QueryRowContext(queryCtx, `SELECT id FROM thirdparty_oauth2_services WHERE canonical_id = $1`, canonicalID).Scan(&serviceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, storage.NewStorageError("GetThirdpartyOAuth2ProviderByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
		}
		return nil, providerStorageError("GetThirdpartyOAuth2ProviderByCanonicalID", err, "failed to get provider")
	}
	return r.Get(ctx, serviceID)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) GetCanonicalIDs(ctx context.Context, ids []id.ServiceID) (_ map[id.ServiceID]string, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_canonical_ids.thirdparty_provider", "GetCanonicalIDsThirdpartyOAuth2Provider")
	defer func() { endSpan(err) }()

	if err := r.requireDB("GetCanonicalIDsThirdpartyOAuth2Provider"); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return map[id.ServiceID]string{}, nil
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	rows, err := r.adapter.db.QueryContext(ctxTimeout, `SELECT id, canonical_id FROM thirdparty_oauth2_services WHERE id = ANY($1::uuid[]) AND canonical_id IS NOT NULL`, pq.Array(ids))
	if err != nil {
		return nil, providerStorageError("GetCanonicalIDsThirdpartyOAuth2Provider", err, "failed to get canonical IDs")
	}
	defer func() { _ = rows.Close() }()

	canonicalIDs := make(map[id.ServiceID]string, len(ids))
	for rows.Next() {
		var serviceID id.ServiceID
		var canonicalID string
		if err := rows.Scan(&serviceID, &canonicalID); err != nil {
			return nil, providerStorageError("GetCanonicalIDsThirdpartyOAuth2Provider", err, "failed to scan canonical ID")
		}
		canonicalIDs[serviceID] = canonicalID
	}
	if err := rows.Err(); err != nil {
		return nil, providerStorageError("GetCanonicalIDsThirdpartyOAuth2Provider", err, "failed to read canonical IDs")
	}
	return canonicalIDs, nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) Update(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	return r.update(ctx, entity, expectedVersion, nil)
}

// UpdateWithClientIdentityChange applies Update and, in the same transaction, increments the
// service's Client Identity Epoch and appends one change-history row with current. It writes no
// session row and takes no session lock.
func (r *PostgresThirdpartyOAuth2ProviderRepository) UpdateWithClientIdentityChange(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, current id.ClientID, changedAt time.Time) error {
	if current.IsZero() {
		return storage.NewStorageError("UpdateThirdpartyOAuth2Provider", storage.ErrorKindValidation, nil, "changed client ID is required")
	}
	return r.update(ctx, entity, &expectedVersion, &clientIdentityChangeInput{clientID: current, changedAt: changedAt})
}

// clientIdentityChangeInput is the history row that an update with a client-identity change appends.
type clientIdentityChangeInput struct {
	clientID  id.ClientID
	changedAt time.Time
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) update(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64, change *clientIdentityChangeInput) (err error) {
	const operation = "UpdateThirdpartyOAuth2Provider"
	ctx, endSpan := startStorageSpan(ctx, "storage.update.thirdparty_provider", operation)
	defer func() { endSpan(err) }()

	return r.writeProvider(ctx, operation, entity, expectedVersion, func(ctx context.Context, tx *sql.Tx, record *ThirdpartyOAuth2ProviderRecord, retainParams bool) (func(), error) {
		return updateFullRow(ctx, tx, operation, entity, record, retainParams, expectedVersion, change)
	})
}

// UpdateConfiguration implements ports.ThirdpartyOAuth2ProviderScopedWriter.
func (r *PostgresThirdpartyOAuth2ProviderRepository) UpdateConfiguration(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) (err error) {
	const operation = "UpdateThirdpartyOAuth2ProviderConfiguration"
	ctx, endSpan := startStorageSpan(ctx, "storage.update_configuration.thirdparty_provider", operation)
	defer func() { endSpan(err) }()

	return r.writeProvider(ctx, operation, entity, &expectedVersion, func(ctx context.Context, tx *sql.Tx, record *ThirdpartyOAuth2ProviderRecord, _ bool) (func(), error) {
		var createdAt time.Time
		var version int64
		err := tx.QueryRowContext(ctx, `UPDATE thirdparty_oauth2_services SET display_name=$3, canonical_id=$4, icon_svg=$5,
			oauth2_flavor=$6, issuer_uri=$7, enable_discovery=$8, metadata_url=$9, resource_url=$10, client_method=$11, resource_explicit=$12,
			token_endpoint=$13, authorize_endpoint=$14, scopes=$15, authorization_params=$16, labels=$17, annotations=$18,
			updated_at=$19, version=version+1
			WHERE id=$1 AND version=$2 RETURNING created_at, version`,
			record.ID, expectedVersion, record.DisplayName, record.CanonicalID, record.IconSVG,
			record.Flavor, record.IssuerURI, record.EnableDiscovery, record.MetadataURL, record.ResourceURL, record.ClientMethod, record.ResourceExplicit,
			record.TokenEndpoint, record.AuthorizeEndpoint, record.Scopes, record.AuthorizationParams, record.Labels, record.Annotations,
			record.UpdatedAt).Scan(&createdAt, &version)
		if err != nil {
			return nil, providerStorageError(operation, err, "failed to update provider configuration")
		}
		if err := replaceProtectedResources(ctx, tx, operation, entity.ID, record.ProtectedResources); err != nil {
			return nil, err
		}
		return func() {
			entity.CreatedAt, entity.UpdatedAt, entity.Version = createdAt, record.UpdatedAt, version
			entity.CanonicalID = record.CanonicalID
			entity.AuthorizationParams = maps.Clone(map[string]string(record.AuthorizationParams))
			entity.ResourceExplicit = record.ResourceExplicit
		}, nil
	})
}

// ReplaceCredential implements ports.ThirdpartyOAuth2ProviderScopedWriter.
func (r *PostgresThirdpartyOAuth2ProviderRepository) ReplaceCredential(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, identityChange *model.ClientIdentityChange) (err error) {
	const operation = "ReplaceThirdpartyOAuth2ProviderCredential"
	ctx, endSpan := startStorageSpan(ctx, "storage.replace_credential.thirdparty_provider", operation)
	defer func() { endSpan(err) }()

	return r.writeProvider(ctx, operation, entity, &expectedVersion, func(ctx context.Context, tx *sql.Tx, record *ThirdpartyOAuth2ProviderRecord, _ bool) (func(), error) {
		var createdAt time.Time
		var version, epoch int64
		var transitioned bool
		err := tx.QueryRowContext(ctx, `UPDATE thirdparty_oauth2_services SET client_id=$3, client_secret_encrypted=$4, token_endpoint_auth_method=$5,
			credential_source_transitioned=credential_source_transitioned OR credential_source IS DISTINCT FROM $6,
			credential_source=$6, client_registration=$7, credential_changed_at=$8,
			oauth2_flavor=$9, issuer_uri=$10, token_endpoint=$11, authorize_endpoint=$12, canonical_id=$13,
			resource_url=$14, client_method=$15, resource_explicit=$16,
			discovery_last_attempt_at=$17, discovery_last_success_at=$18, discovery_failure_reason=$19,
			updated_at=$20, version=version+1, client_identity_epoch=client_identity_epoch + CASE WHEN $21 THEN 1 ELSE 0 END
			WHERE id=$1 AND version=$2 RETURNING created_at, version, credential_source_transitioned, client_identity_epoch`,
			record.ID, expectedVersion, record.ClientID, record.SecretCiphertext, record.TokenEndpointAuthMethod,
			record.CredentialSource, record.ClientRegistration, record.CredentialChangedAt,
			record.Flavor, record.IssuerURI, record.TokenEndpoint, record.AuthorizeEndpoint, record.CanonicalID,
			record.ResourceURL, record.ClientMethod, record.ResourceExplicit,
			record.DiscoveryLastAttemptAt, record.DiscoveryLastSuccessAt, record.DiscoveryFailureReason,
			record.UpdatedAt, identityChange != nil).Scan(&createdAt, &version, &transitioned, &epoch)
		if err != nil {
			return nil, providerStorageError(operation, err, "failed to replace provider credential")
		}
		if identityChange != nil {
			if err := appendClientIdentityChange(ctx, tx, operation, record.ID, epoch, identityChange.ClientID, identityChange.ChangedAt); err != nil {
				return nil, err
			}
		}
		return func() {
			entity.CreatedAt, entity.UpdatedAt, entity.Version = createdAt, record.UpdatedAt, version
			entity.CredentialSourceTransitioned, entity.ClientIdentityEpoch = transitioned, epoch
		}, nil
	})
}

// lockedProvider holds the stored values that a write compares with or keeps.
type lockedProvider struct {
	issuerURI           string
	resourceURL         sql.NullString
	authorizationParams providerAuthorizationParams
	resourceExplicit    bool
	version             int64
	source              string
	canonicalID         *string
}

// writeProvider locks the row, checks the version, completes omitted members from the stored row
// and applies the session-count rules before write runs. It commits only if write succeeds, and
// changes entity only after the commit.
func (r *PostgresThirdpartyOAuth2ProviderRepository) writeProvider(ctx context.Context, operation string, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64,
	write func(ctx context.Context, tx *sql.Tx, record *ThirdpartyOAuth2ProviderRecord, retainParams bool) (applyToEntity func(), err error),
) error {
	if err := r.requireDB(operation); err != nil {
		return err
	}
	if entity == nil || entity.ID.IsZero() {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "provider and provider ID are required")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return providerStorageError(operation, err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback() }()
	var stored lockedProvider
	err = tx.QueryRowContext(execCtx, `SELECT issuer_uri, resource_url, authorization_params, resource_explicit, version, credential_source, canonical_id
		FROM thirdparty_oauth2_services WHERE id=$1 FOR UPDATE`, entity.ID).
		Scan(&stored.issuerURI, &stored.resourceURL, &stored.authorizationParams, &stored.resourceExplicit, &stored.version, &stored.source, &stored.canonicalID)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if err != nil {
		return providerStorageError(operation, err, "failed to lock provider")
	}
	if expectedVersion != nil && stored.version != *expectedVersion {
		return staleProvider(operation)
	}
	record, retainParams, err := stored.record(entity)
	if err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "failed to convert entity to record")
	}
	if err := stored.requireNoSessions(execCtx, tx, operation, record); err != nil {
		return err
	}
	applyToEntity, err := write(execCtx, tx, record, retainParams)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return providerStorageError(operation, err, "failed to commit transaction")
	}
	applyToEntity()
	return nil
}

func staleProvider(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindConflict, storage.ErrProviderVersionStale, "provider version or discovery attempt is stale")
}

// record converts entity after it takes omitted members from the stored row. retainParams reports
// that the stored authorization parameters stay unchanged.
func (stored *lockedProvider) record(entity *model.ThirdpartyOAuth2ProviderEntity) (record *ThirdpartyOAuth2ProviderRecord, retainParams bool, err error) {
	paramsOmitted := entity.AuthorizationParams == nil
	proposed := *entity
	if proposed.CredentialSource == "" && !proposed.CredentialSourceProvided {
		proposed.CredentialSource = model.CredentialSource(stored.source)
	}
	if proposed.ClearCanonicalID {
		proposed.CanonicalID = nil
	} else if proposed.CanonicalID == nil {
		proposed.CanonicalID = stored.canonicalID
	}
	if paramsOmitted {
		proposed.AuthorizationParams = map[string]string(stored.authorizationParams)
		proposed.ResourceExplicit = stored.resourceExplicit
	}
	retainParams = paramsOmitted
	if proposed.Discovery.ResourceURL == nil {
		proposed.ResourceExplicit = false
	} else {
		_, hasResource := proposed.AuthorizationParams["resource"]
		if !paramsOmitted && !hasResource {
			proposed.ResourceExplicit = false
		}
		if !proposed.ResourceExplicit && (paramsOmitted || !hasResource) {
			if proposed.AuthorizationParams == nil {
				proposed.AuthorizationParams = make(map[string]string, 1)
			} else {
				proposed.AuthorizationParams = maps.Clone(proposed.AuthorizationParams)
			}
			proposed.AuthorizationParams["resource"] = *proposed.Discovery.ResourceURL
			retainParams = false
		}
	}
	record, err = entityToRecord(&proposed)
	return record, retainParams, err
}

// requireNoSessions refuses an issuer or audience change of a discovery-backed service that has
// user sessions.
func (stored *lockedProvider) requireNoSessions(ctx context.Context, tx *sql.Tx, operation string, record *ThirdpartyOAuth2ProviderRecord) error {
	if !stored.resourceURL.Valid && record.ResourceURL == nil {
		return nil
	}
	issuerChanged := stored.issuerURI != record.IssuerURI
	if !issuerChanged && stored.authorizationParams["resource"] == record.AuthorizationParams["resource"] {
		return nil
	}
	var sessionCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_sessions WHERE service_id=$1`, record.ID).Scan(&sessionCount); err != nil {
		return providerStorageError(operation, err, "failed to count provider sessions")
	}
	if sessionCount == 0 {
		return nil
	}
	if issuerChanged {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, storage.ErrIssuerChangeHasSessions, "issuer change requires no user sessions")
	}
	return storage.NewStorageError(operation, storage.ErrorKindConflict, storage.ErrResourceChangeHasSessions, "resource change requires no user sessions")
}

func updateFullRow(ctx context.Context, tx *sql.Tx, operation string, entity *model.ThirdpartyOAuth2ProviderEntity, record *ThirdpartyOAuth2ProviderRecord, retainParams bool, expectedVersion *int64, change *clientIdentityChangeInput) (func(), error) {
	canonicalIDOmitted := !entity.ClearCanonicalID && record.CanonicalID == nil
	query := `UPDATE thirdparty_oauth2_services SET display_name=$2, client_id=$3, client_secret_encrypted=$4,
		token_endpoint_auth_method=$5, oauth2_flavor=$6, issuer_uri=$7, enable_discovery=$8, metadata_url=$9,
		resource_url=$10, client_method=$11, resource_explicit=CASE WHEN $10::text IS NULL THEN FALSE WHEN $19 THEN resource_explicit ELSE $12 END,
		discovery_last_attempt_at=$13, discovery_last_success_at=$14, discovery_failure_reason=$15,
		token_endpoint=$16, authorize_endpoint=$17, scopes=$18, authorization_params=CASE WHEN $19 THEN authorization_params ELSE $20 END,
		canonical_id=CASE WHEN $21 THEN NULL WHEN $22 THEN canonical_id ELSE $23 END,
		credential_source_transitioned=credential_source_transitioned OR credential_source IS DISTINCT FROM $25,
		credential_source=$25, client_registration=$26, icon_svg=$27, labels=$28, annotations=$29,
		updated_at=$24, credential_changed_at=$31, version=version+1,
		client_identity_epoch=client_identity_epoch + CASE WHEN $30 THEN 1 ELSE 0 END WHERE id=$1
		AND ($10::text IS NULL OR resource_url IS NULL OR discovery_last_attempt_at < $13)`
	args := []any{record.ID, record.DisplayName, record.ClientID, record.SecretCiphertext, record.TokenEndpointAuthMethod, record.Flavor, record.IssuerURI,
		record.EnableDiscovery, record.MetadataURL, record.ResourceURL, record.ClientMethod, record.ResourceExplicit,
		record.DiscoveryLastAttemptAt, record.DiscoveryLastSuccessAt, record.DiscoveryFailureReason,
		record.TokenEndpoint, record.AuthorizeEndpoint, record.Scopes,
		retainParams, record.AuthorizationParams, entity.ClearCanonicalID, canonicalIDOmitted, record.CanonicalID, record.UpdatedAt, record.CredentialSource, record.ClientRegistration, record.IconSVG, record.Labels, record.Annotations,
		change != nil, record.CredentialChangedAt}
	if expectedVersion != nil {
		query += ` AND version=$32`
		args = append(args, *expectedVersion)
	}
	query += ` RETURNING created_at, authorization_params, version, canonical_id, resource_explicit, credential_source, credential_source_transitioned, icon_svg, client_identity_epoch`
	var createdAt time.Time
	var authorizationParams providerAuthorizationParams
	var version int64
	var canonicalID *string
	var resourceExplicit bool
	var source string
	var transitioned bool
	var iconSVG *string
	var clientIdentityEpoch int64
	err := tx.QueryRowContext(ctx, query, args...).Scan(&createdAt, &authorizationParams, &version, &canonicalID, &resourceExplicit, &source, &transitioned, &iconSVG, &clientIdentityEpoch)
	if errors.Is(err, sql.ErrNoRows) {
		if expectedVersion != nil || record.ResourceURL != nil {
			var exists bool
			if existsErr := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM thirdparty_oauth2_services WHERE id=$1)`, record.ID).Scan(&exists); existsErr != nil {
				return nil, providerStorageError(operation, existsErr, "failed to check provider")
			}
			if exists {
				return nil, staleProvider(operation)
			}
		}
		return nil, storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if err != nil {
		return nil, providerStorageError(operation, err, "failed to update provider")
	}
	if expectedVersion != nil {
		if err := replaceProtectedResources(ctx, tx, operation, entity.ID, record.ProtectedResources); err != nil {
			return nil, err
		}
	}
	if change != nil {
		if err := appendClientIdentityChange(ctx, tx, operation, record.ID, clientIdentityEpoch, change.clientID, change.changedAt); err != nil {
			return nil, err
		}
	}
	return func() {
		entity.CreatedAt, entity.UpdatedAt, entity.Version = createdAt, record.UpdatedAt, version
		entity.ClientIdentityEpoch = clientIdentityEpoch
		entity.CanonicalID = canonicalID
		entity.IconSVG = iconSVG
		entity.AuthorizationParams = maps.Clone(map[string]string(authorizationParams))
		entity.ResourceExplicit = resourceExplicit
		entity.CredentialSource = model.CredentialSource(source)
		entity.ClientRegistration = model.ClientRegistration(record.ClientRegistration)
		entity.CredentialSourceTransitioned = transitioned
	}, nil
}

func replaceProtectedResources(ctx context.Context, tx *sql.Tx, operation string, serviceID id.ServiceID, resources []string) error {
	current, err := protectedResources(ctx, tx, serviceID)
	if err != nil {
		return providerStorageError(operation, err, "failed to list protected resources")
	}
	slices.Sort(current)
	slices.Sort(resources)
	if slices.Equal(current, resources) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_protected_resources WHERE service_id=$1`, serviceID); err != nil {
		return providerStorageError(operation, err, "failed to replace protected resources")
	}
	return insertProtectedResources(ctx, tx, serviceID, resources)
}

func appendClientIdentityChange(ctx context.Context, tx *sql.Tx, operation, serviceID string, epoch int64, clientID id.ClientID, changedAt time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO service_client_identity_changes (service_id, epoch, client_id, changed_at) VALUES ($1, $2, $3, $4)`,
		serviceID, epoch, clientID.String(), changedAt); err != nil {
		return providerStorageError(operation, err, "failed to record client identity change")
	}
	return nil
}

const activeProviderGrantReferenceQuery = `
	SELECT EXISTS(
		SELECT 1
		FROM user_grants ug
		JOIN user_grant_included_services ugis ON ugis.grant_id = ug.id
		WHERE ugis.service_id = $1::uuid
		  AND (ug.valid_until IS NULL OR ug.valid_until > NOW())
	)
`

func (r *PostgresThirdpartyOAuth2ProviderRepository) Delete(ctx context.Context, serviceID id.ServiceID) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.thirdparty_provider", "DeleteThirdpartyOAuth2Provider")
	defer func() { endSpan(err) }()

	if err := r.requireDB("DeleteThirdpartyOAuth2Provider"); err != nil {
		return err
	}
	if serviceID.IsZero() {
		return storage.NewStorageError("DeleteThirdpartyOAuth2Provider", storage.ErrorKindValidation, nil, "provider ID cannot be empty")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback() }()

	var lockedServiceID id.ServiceID
	if err := tx.QueryRowContext(execCtx, `SELECT id FROM thirdparty_oauth2_services WHERE id = $1 FOR UPDATE`, serviceID).Scan(&lockedServiceID); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "failed to lock provider")
	}

	referenceFilter := fmt.Sprintf(`[{"service_id":%q}]`, serviceID.String())
	var referenced bool
	if err := tx.QueryRowContext(execCtx, `SELECT EXISTS(SELECT 1 FROM agents WHERE service_requirements @> $1::jsonb)`, referenceFilter).Scan(&referenced); err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "failed to check agent references")
	}
	if referenced {
		return storage.NewStorageError("DeleteThirdpartyOAuth2Provider", storage.ErrorKindConflict, nil, "cannot delete provider: agent service requirements reference it")
	}
	var grantReferenced bool
	if err := tx.QueryRowContext(execCtx, activeProviderGrantReferenceQuery, serviceID.String()).Scan(&grantReferenced); err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "failed to check active user grant references")
	}
	if grantReferenced {
		return storage.NewStorageError("DeleteThirdpartyOAuth2Provider", storage.ErrorKindConflict, nil, "cannot delete provider: active user grants reference it")
	}
	if _, err := tx.ExecContext(execCtx, `DELETE FROM thirdparty_oauth2_services WHERE id = $1`, serviceID); err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "cannot delete provider: it is still referenced")
	}
	if err := tx.Commit(); err != nil {
		return providerStorageError("DeleteThirdpartyOAuth2Provider", err, "failed to commit transaction")
	}
	return nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) List(ctx context.Context) (_ []*model.ThirdpartyOAuth2ProviderEntity, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list.thirdparty_provider", "ListThirdpartyOAuth2Providers")
	defer func() { endSpan(err) }()

	if err := r.requireDB("ListThirdpartyOAuth2Providers"); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	rows, err := r.adapter.db.QueryContext(queryCtx, `SELECT `+providerColumns+` FROM thirdparty_oauth2_services s ORDER BY s.created_at DESC`)
	if err != nil {
		return nil, providerStorageError("ListThirdpartyOAuth2Providers", err, "failed to list providers")
	}
	defer func() { _ = rows.Close() }()
	entities := make([]*model.ThirdpartyOAuth2ProviderEntity, 0)
	for rows.Next() {
		record, scanErr := scanProvider(rows)
		if scanErr != nil {
			return nil, providerStorageError("ListThirdpartyOAuth2Providers", scanErr, "failed to scan provider")
		}
		entity, conversionErr := recordToEntity(record)
		if conversionErr != nil {
			return nil, conversionErr
		}
		entities = append(entities, entity)
	}
	if err = rows.Err(); err != nil {
		return nil, providerStorageError("ListThirdpartyOAuth2Providers", err, "failed to iterate providers")
	}
	return entities, nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) FindByProtectedResource(ctx context.Context, resourceURI string) (_ *model.ThirdpartyOAuth2ProviderEntity, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.find_by_protected_resource.thirdparty_provider", "FindByProtectedResource")
	defer func() { endSpan(handledAs(err, storage.ErrorKindNotFound, tokenexchange.ErrResourceUnregistered)) }()

	if err := r.requireDB("FindByProtectedResource"); err != nil {
		return nil, err
	}
	if resourceURI == "" {
		return nil, storage.NewStorageError("FindByProtectedResource", storage.ErrorKindValidation, nil, "resource URI cannot be empty")
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	record, err := scanProvider(r.adapter.db.QueryRowContext(queryCtx, `SELECT `+providerColumns+` FROM thirdparty_oauth2_services s JOIN service_protected_resources pr ON pr.service_id=s.id WHERE pr.resource_uri=$1`, resourceURI))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tokenexchange.NewResourceUnregisteredError()
	}
	if err != nil {
		return nil, providerStorageError("FindByProtectedResource", err, "failed to find provider")
	}
	return recordToEntity(record)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) ListProtectedResources(ctx context.Context, serviceID id.ServiceID) (_ []string, _ int64, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_protected_resources.thirdparty_provider", "ListProtectedResources")
	defer func() { endSpan(err) }()

	if err := r.requireDB("ListProtectedResources"); err != nil {
		return nil, 0, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var (
		resources []string
		version   int64
	)
	err = r.adapter.db.QueryRowContext(queryCtx, `SELECT
	COALESCE((SELECT array_agg(pr.resource_uri ORDER BY pr.resource_uri)
	          FROM service_protected_resources pr WHERE pr.service_id = s.id), ARRAY[]::text[]),
	s.version
FROM thirdparty_oauth2_services s WHERE s.id=$1`, serviceID).Scan(pq.Array(&resources), &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, storage.NewStorageError("ListProtectedResources", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if err != nil {
		return nil, 0, providerStorageError("ListProtectedResources", err, "failed to list protected resources")
	}
	return resources, version, nil
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) AddProtectedResource(ctx context.Context, serviceID id.ServiceID, resourceURI string) (_ ports.ProtectedResourceMutationResult, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.add_protected_resource.thirdparty_provider", "AddProtectedResource")
	defer func() { endSpan(err) }()

	return r.mutateProtectedResources(ctx, "AddProtectedResource", serviceID, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		var inserted string
		err := tx.QueryRowContext(ctx, `INSERT INTO service_protected_resources (resource_uri, service_id) VALUES ($1,$2) ON CONFLICT (resource_uri) DO NOTHING RETURNING resource_uri`, resourceURI, serviceID).Scan(&inserted)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		var owner id.ServiceID
		if err = tx.QueryRowContext(ctx, `SELECT service_id FROM service_protected_resources WHERE resource_uri=$1`, resourceURI).Scan(&owner); err != nil {
			return false, err
		}
		if owner == serviceID {
			return false, nil
		}
		return false, storage.NewStorageError("AddProtectedResource", storage.ErrorKindConflict, nil, "protected resource is owned by another provider")
	}, resourceURI)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) RemoveProtectedResource(ctx context.Context, serviceID id.ServiceID, resourceURI string) (_ ports.ProtectedResourceMutationResult, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.remove_protected_resource.thirdparty_provider", "RemoveProtectedResource")
	defer func() { endSpan(err) }()

	return r.mutateProtectedResources(ctx, "RemoveProtectedResource", serviceID, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		result, err := tx.ExecContext(ctx, `DELETE FROM service_protected_resources WHERE service_id=$1 AND resource_uri=$2`, serviceID, resourceURI)
		if err != nil {
			return false, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		if count == 0 {
			return false, storage.NewStorageError("RemoveProtectedResource", storage.ErrorKindNotFound, ports.ErrNotFound, "protected resource not found")
		}
		return true, nil
	}, resourceURI)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) RenameProtectedResource(ctx context.Context, serviceID id.ServiceID, fromURI, toURI string) (_ ports.ProtectedResourceMutationResult, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.rename_protected_resource.thirdparty_provider", "RenameProtectedResource")
	defer func() { endSpan(err) }()

	return r.mutateProtectedResources(ctx, "RenameProtectedResource", serviceID, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		if fromURI == toURI {
			var exists bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_protected_resources WHERE service_id=$1 AND resource_uri=$2)`, serviceID, fromURI).Scan(&exists)
			if err != nil {
				return false, err
			}
			if !exists {
				return false, storage.NewStorageError("RenameProtectedResource", storage.ErrorKindNotFound, ports.ErrNotFound, "protected resource not found")
			}
			return false, nil
		}
		result, err := tx.ExecContext(ctx, `UPDATE service_protected_resources SET resource_uri=$1 WHERE service_id=$2 AND resource_uri=$3`, toURI, serviceID, fromURI)
		if err != nil {
			return false, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return false, err
		}
		if count == 0 {
			return false, storage.NewStorageError("RenameProtectedResource", storage.ErrorKindNotFound, ports.ErrNotFound, "protected resource not found")
		}
		return true, nil
	}, toURI)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) mutateProtectedResources(ctx context.Context, operation string, serviceID id.ServiceID, mutate func(context.Context, *sql.Tx) (bool, error), resource string) (ports.ProtectedResourceMutationResult, error) {
	if err := r.requireDB(operation); err != nil {
		return ports.ProtectedResourceMutationResult{}, err
	}
	if serviceID.IsZero() || resource == "" {
		return ports.ProtectedResourceMutationResult{}, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "provider ID and resource URI are required")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback() }()
	var version int64
	if err = tx.QueryRowContext(execCtx, `SELECT version FROM thirdparty_oauth2_services WHERE id=$1 FOR UPDATE`, serviceID).Scan(&version); errors.Is(err, sql.ErrNoRows) {
		return ports.ProtectedResourceMutationResult{}, storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	} else if err != nil {
		return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to lock provider")
	}
	changed, err := mutate(execCtx, tx)
	if err != nil {
		var storageErr *storage.StorageError
		if errors.As(err, &storageErr) {
			return ports.ProtectedResourceMutationResult{}, err
		}
		return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to mutate protected resource")
	}
	if changed {
		if err = tx.QueryRowContext(execCtx, `UPDATE thirdparty_oauth2_services SET version=version+1 WHERE id=$1 RETURNING version`, serviceID).Scan(&version); err != nil {
			return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to update provider version")
		}
	}
	resources, err := protectedResources(execCtx, tx, serviceID)
	if err != nil {
		return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to list protected resources")
	}
	if err = tx.Commit(); err != nil {
		return ports.ProtectedResourceMutationResult{}, providerStorageError(operation, err, "failed to commit transaction")
	}
	return ports.ProtectedResourceMutationResult{Resource: resource, ProtectedResources: resources, Version: version, Changed: changed}, nil
}

type providerRowScanner interface{ Scan(...any) error }
type providerResourceQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func scanProvider(scanner providerRowScanner) (*ThirdpartyOAuth2ProviderRecord, error) {
	var record ThirdpartyOAuth2ProviderRecord
	err := scanner.Scan(
		&record.ID, &record.CanonicalID, &record.DisplayName, &record.ClientID,
		&record.SecretCiphertext, &record.TokenEndpointAuthMethod, &record.Flavor, &record.IssuerURI,
		&record.EnableDiscovery, &record.MetadataURL, &record.ResourceURL, &record.ClientMethod,
		&record.ResourceExplicit, &record.DiscoveryLastAttemptAt, &record.DiscoveryLastSuccessAt,
		&record.DiscoveryFailureReason, &record.TokenEndpoint, &record.AuthorizeEndpoint,
		&record.Scopes, pq.Array(&record.ProtectedResources), &record.AuthorizationParams,
		&record.CreatedAt, &record.UpdatedAt, &record.Version,
		&record.CredentialSource, &record.CredentialSourceTransitioned, &record.ClientRegistration, &record.IconSVG,
		&record.Labels, &record.Annotations, &record.ClientIdentityEpoch, &record.CredentialChangedAt,
	)
	return &record, err
}
func protectedResources(ctx context.Context, db providerResourceQuerier, serviceID id.ServiceID) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT resource_uri FROM service_protected_resources WHERE service_id=$1 ORDER BY resource_uri`, serviceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	resources := make([]string, 0)
	for rows.Next() {
		var resource string
		if err = rows.Scan(&resource); err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	return resources, rows.Err()
}
func insertProtectedResources(ctx context.Context, tx *sql.Tx, serviceID id.ServiceID, resources []string) error {
	for _, resource := range resources {
		if _, err := tx.ExecContext(ctx, `INSERT INTO service_protected_resources (resource_uri, service_id) VALUES ($1,$2)`, resource, serviceID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "service_protected_resources_pkey" {
				return storage.NewStorageError("insertProtectedResources", storage.ErrorKindConflict,
					fmt.Errorf("%w: %w", storage.ErrProtectedResourceOwned, err), "protected resource is already owned")
			}
			return providerStorageError("insertProtectedResources", err, "failed to insert protected resources")
		}
	}
	return nil
}
func (r *PostgresThirdpartyOAuth2ProviderRepository) requireDB(operation string) error {
	if r.adapter == nil || r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	return nil
}
func providerStorageError(operation string, err error, message string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation exceeded timeout")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23505" && pgErr.ConstraintName == "ux_thirdparty_oauth2_services_dcr_issuer_client_id" {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, fmt.Errorf("%w: %w", storage.ErrDuplicateDCRClientIdentity, err), message)
		}
		if pgErr.Code == "23505" && pgErr.ConstraintName == "uq_thirdparty_oauth2_services_canonical_id" {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, fmt.Errorf("%w: %w", storage.ErrServiceCanonicalIDTaken, err), message)
		}
		if pgErr.Code == "23505" || pgErr.Code == "23503" {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, message)
		}
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, message)
}

func (r *PostgresThirdpartyOAuth2ProviderRepository) RecordDiscoveryFailure(ctx context.Context, serviceID id.ServiceID, expectedVersion int64, completedAt time.Time, failureCode string) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.record_discovery_failure.thirdparty_provider", "RecordDiscoveryFailure")
	defer func() { endSpan(err) }()

	const operation = "RecordDiscoveryFailure"
	if err := r.requireDB(operation); err != nil {
		return err
	}
	if serviceID.IsZero() || expectedVersion <= 0 || completedAt.IsZero() || !model.ValidDiscoveryFailureCode(failureCode) {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "invalid discovery failure status")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	result, err := r.adapter.db.ExecContext(execCtx, `UPDATE thirdparty_oauth2_services
		SET discovery_last_attempt_at=$1, discovery_failure_reason=$2
		WHERE id=$3 AND version=$4 AND resource_url IS NOT NULL
		AND discovery_last_attempt_at < $1 AND discovery_last_success_at < $1`,
		completedAt, failureCode, serviceID, expectedVersion)
	if err != nil {
		return providerStorageError(operation, err, "failed to record discovery failure")
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return providerStorageError(operation, err, "failed to check discovery failure status")
	}
	if rows == 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "provider discovery attempt is stale or provider was deleted")
	}
	return nil
}
