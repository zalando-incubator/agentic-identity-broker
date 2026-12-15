/**
 * DelegationDetailPage - /delegations/:agentId, the delegation detail of an agent in the
 * capabilities Consent Granularity (specs/20261127-103502-consent-capability-narrowing, FR-007,
 * plan decision D5).
 *
 * Shows what the agent may do and the connected accounts, with Revoke All Access and Change
 * permissions. /agents/:agentId stays the consent screen; agents in the services granularity and
 * agents without a delegation are sent there.
 */

import { useCallback, useMemo } from 'react';
import { Navigate, useNavigate, useParams } from 'react-router-dom';
import { format } from 'date-fns';
import { AppLayout } from '@components/layout/AppLayout';
import { PageTransition } from '@components/ui/PageTransition';
import { Skeleton } from '@components/ui/Skeleton';
import { InlineError } from '@components/ui/InlineError';
import { useToast } from '@components/ui/Toast';
import { Breadcrumb } from '@design-system/components/navigation/Breadcrumb';
import { Card } from '@design-system/components/data-display/Card';
import { Badge } from '@design-system/components/primitives/Badge';
import { Button } from '@design-system/components/primitives/Button';
import { DelegationSummary, positiveBadge } from '@components/consent/DelegationSummary';
import { RevokeGrantButton } from '@components/consent/RevokeGrantButton';
import { startServiceLogin } from '@components/consent/serviceLogin';
import { useAgentGrants } from '@hooks';

const longDate = (value: string) => format(new Date(value), 'MMMM d, yyyy');

export function DelegationDetailPage() {
  const { agentId = '' } = useParams<{ agentId: string }>();
  const navigate = useNavigate();
  const { showToast } = useToast();
  const { agent, services, grants, loading, error, refetch } = useAgentGrants(agentId);

  const serviceNames = useMemo(() => {
    const names: Record<string, string> = {};
    for (const service of services) {
      names[service.serviceId] =
        service.kind === 'requirement' ? service.serviceName : (service.displayName ?? service.serviceId);
    }
    return names;
  }, [services]);

  const handleLogin = useCallback(
    (serviceId: string) => {
      if (!startServiceLogin(serviceId)) {
        showToast('Unable to preserve the return page. Please try again.', 'error');
      }
    },
    [showToast],
  );

  const handleRevoked = useCallback(() => {
    navigate('/');
    showToast('All access for this agent has been revoked.', 'success');
  }, [navigate, showToast]);

  if (loading) {
    return (
      <AppLayout>
        <div className="space-y-6">
          <Breadcrumb items={[{ label: 'Delegations', href: '/' }, { label: 'Loading...' }]} />
          <Card padding="default">
            <div className="space-y-3">
              <Skeleton width="60%" height="2rem" />
              <Skeleton width="40%" height="1rem" />
            </div>
          </Card>
          <Skeleton width="100%" height="200px" className="rounded-lg" />
        </div>
      </AppLayout>
    );
  }

  if (error || !agent) {
    return (
      <AppLayout>
        <div className="space-y-6">
          <Breadcrumb items={[{ label: 'Delegations', href: '/' }, { label: 'Delegation' }]} />
          <InlineError error={error ?? 'Agent data not available'} onRetry={refetch} />
        </div>
      </AppLayout>
    );
  }

  if (agent.consent_granularity !== 'capabilities' || grants === null) {
    return <Navigate to={`/agents/${agentId}`} replace />;
  }

  const validity = grants.valid_until ? `until ${longDate(grants.valid_until)}` : 'no end date';
  const expired = !!grants.valid_until && new Date(grants.valid_until).getTime() <= Date.now();
  const status = expired
    ? { label: 'Expired', positive: false }
    : grants.reconsent_required
      ? { label: 'Needs approval', positive: false }
      : { label: 'Active', positive: true };

  return (
    <AppLayout>
      <PageTransition>
        <div className="space-y-6">
          <Breadcrumb items={[{ label: 'Delegations', href: '/' }, { label: agent.displayName }]} />

          <Card padding="default">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="min-w-0 space-y-2">
                <h1
                  className="text-2xl font-display font-bold text-trust-deep"
                  data-testid="agent-name-heading"
                >
                  {agent.displayName}
                </h1>
                <p className="text-sm text-neutral-600">
                  Granted on {longDate(grants.created_at)} · {validity}
                </p>
              </div>
              <Badge
                variant={status.positive ? 'success' : 'warning'}
                size="sm"
                shape="rounded"
                className={status.positive ? positiveBadge : undefined}
              >
                {status.label}
              </Badge>
            </div>
            {grants.reconsent_required && !expired && (
              <p role="status" className="mt-3 text-sm text-neutral-700">
                {agent.displayName} can do nothing with this delegation until you approve it again.
              </p>
            )}
          </Card>

          <DelegationSummary
            permissionSets={agent.permission_sets ?? []}
            capabilitySelections={grants.capability_selections ?? {}}
            serviceNames={serviceNames}
            connectedServiceIds={agent.active_session_service_ids ?? []}
            onLogin={handleLogin}
          />

          <div className="flex items-center justify-between gap-3 pt-4">
            <RevokeGrantButton agentId={agentId} agentName={agent.displayName} onRevoked={handleRevoked} />
            <Button variant="primary" onClick={() => navigate(`/agents/${agentId}`)}>
              Change permissions
            </Button>
          </div>
        </div>
      </PageTransition>
    </AppLayout>
  );
}

export default DelegationDetailPage;
