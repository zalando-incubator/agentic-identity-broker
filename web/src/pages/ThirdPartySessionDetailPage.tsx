/**
 * ThirdPartySessionDetailPage — `/sessions/:service`
 *
 * The page behind a Virtual Service Scope (specs/055-incremental-service-authorization): one
 * service's identity, the signed-in user's session state, the user's dependent agents, and
 * Login, Refresh and Terminate. Signing in here repairs the session only; it never grants an
 * agent permission.
 */

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate, useParams } from 'react-router-dom';
import { AppLayout } from '@components/layout/AppLayout';
import { PageTransition } from '@components/ui/PageTransition';
import { TerminationDialog } from '@components/sessions/TerminationDialog';
import { ServiceIcon } from '@components/services/ServiceIcon';
import { Card } from '@design-system/components/data-display/Card';
import { Alert } from '@design-system/components/feedback/Alert';
import { EmptyState } from '@design-system/components/feedback/EmptyState';
import { Skeleton } from '@design-system/components/feedback/Skeleton';
import { Badge } from '@design-system/components/primitives/Badge';
import { Button } from '@design-system/components/primitives/Button';
import { Avatar } from '@design-system/components/primitives/Avatar';
import { Breadcrumb } from '@design-system/components/navigation/Breadcrumb';
import { sessionsApi, type ServiceSessionDetail } from '@services/api/sessions';
import { isApiError } from '@services/api/client';
import { extractApiError } from '@utils/api';

type LoadState =
  | { kind: 'loading' }
  | { kind: 'not_found' }
  | { kind: 'error'; message: string }
  | { kind: 'loaded'; detail: ServiceSessionDetail };

interface AlertState {
  type: 'success' | 'error';
  message: string;
}

const formatTime = (value?: string) => (value ? new Date(value).toLocaleString() : 'Unknown');

export const ThirdPartySessionDetailPage: React.FC = () => {
  const { service: identifier = '' } = useParams<{ service: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const [state, setState] = useState<LoadState>({ kind: 'loading' });
  const [alert, setAlert] = useState<AlertState | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [confirmingTermination, setConfirmingTermination] = useState(false);
  const [terminating, setTerminating] = useState(false);
  const [terminationError, setTerminationError] = useState<string | null>(null);
  const loginButton = useRef<HTMLButtonElement>(null);
  const latestLoad = useRef(0);
  const currentIdentifier = useRef(identifier);
  currentIdentifier.current = identifier;
  // Each route visit gets a new generation, so a refresh or termination started on an earlier
  // visit, even of the same service, cannot update this one.
  const visit = useRef(0);
  const isCurrent = (requested: number) => visit.current === requested;

  useEffect(() => {
    if (state.kind === 'loaded' && !state.detail.session && alert?.message === 'Session terminated successfully.') {
      loginButton.current?.focus();
    }
  }, [state, alert]);

  const load = useCallback(async () => {
    const request = ++latestLoad.current;
    try {
      const detail = await sessionsApi.getServiceSessionDetail(identifier);
      if (request === latestLoad.current && currentIdentifier.current === identifier) {
        setState({ kind: 'loaded', detail });
      }
      return detail;
    } catch (err) {
      if (request !== latestLoad.current || currentIdentifier.current !== identifier) {
        return null;
      }
      if (isApiError(err) && err.status === 404) {
        setState({ kind: 'not_found' });
      } else {
        setState({ kind: 'error', message: extractApiError(err, 'Failed to load the service session.') });
      }
      return null;
    }
  }, [identifier]);

  useEffect(() => {
    visit.current += 1;
    setState({ kind: 'loading' });
    setAlert(null);
    setConfirmingTermination(false);
    setTerminationError(null);
    setTerminating(false);
    setRefreshing(false);
    void load();
  }, [load]);

  useEffect(() => {
    const params = new URLSearchParams(location.search);
    if (params.get('success') === 'true') {
      setAlert({ type: 'success', message: 'Successfully connected to service.' });
      navigate(location.pathname, { replace: true });
    } else if (params.get('error')) {
      setAlert({ type: 'error', message: 'Authorization failed. Please try again.' });
      navigate(location.pathname, { replace: true });
    }
  }, [location.pathname, location.search, navigate]);

  const handleLogin = (serviceID: string) => {
    const returnURL = `${window.location.origin}/sessions/${encodeURIComponent(identifier)}`;
    window.location.assign(
      `/api/third-party/${serviceID}/oauth2/authorize?redirect_uri=${encodeURIComponent(returnURL)}`,
    );
  };

  const handleRefresh = async (serviceID: string) => {
    const requested = visit.current;
    setRefreshing(true);
    setAlert(null);
    try {
      await sessionsApi.refreshSession(serviceID);
      if (!isCurrent(requested)) return;
      await load();
      if (!isCurrent(requested)) return;
      setAlert({ type: 'success', message: 'Session token refreshed successfully.' });
    } catch (err) {
      if (!isCurrent(requested)) return;
      const detail = await load();
      if (!isCurrent(requested)) return;
      setAlert({
        type: 'error',
        message: detail?.session?.requires_reauthentication
          ? 'This session can no longer be renewed. Log in to reconnect.'
          : extractApiError(err, 'Failed to refresh session token. Please try again.'),
      });
    } finally {
      if (isCurrent(requested)) setRefreshing(false);
    }
  };

  const handleTerminationConfirm = async (serviceID: string) => {
    const requested = visit.current;
    setTerminating(true);
    setTerminationError(null);
    try {
      await sessionsApi.terminateSession(serviceID);
      if (!isCurrent(requested)) return;
      setConfirmingTermination(false);
      await load();
      if (!isCurrent(requested)) return;
      setAlert({ type: 'success', message: 'Session terminated successfully.' });
    } catch (err) {
      if (!isCurrent(requested)) return;
      setTerminationError(extractApiError(err, 'Failed to terminate session. Please try again.'));
    } finally {
      if (isCurrent(requested)) setTerminating(false);
    }
  };

  const renderBody = () => {
    switch (state.kind) {
      case 'loading':
        return <Skeleton height="12rem" />;
      case 'not_found':
        return (
          <EmptyState
            title="Service not found"
            description="No third-party service matches this link. Check the address or open your sessions list."
            primaryAction={{ label: 'View all sessions', onClick: () => navigate('/sessions') }}
          />
        );
      case 'error':
        return (
          <Alert variant="error" title="Unable to load session">
            <p>{state.message}</p>
            <div className="mt-3">
              <Button variant="outline" size="sm" onClick={() => void load()}>
                Retry
              </Button>
            </div>
          </Alert>
        );
      case 'loaded': {
        const { service, session, dependent_agents: agents } = state.detail;
        const needsLogin = !session || session.requires_reauthentication;
        return (
          <>
            <Card as="section" aria-labelledby="service-session-heading" padding="default" className="shadow-sm">
              <div className="flex min-w-0 items-start gap-4 border-b border-neutral-200 pb-6">
                <ServiceIcon
                  iconSvg={session?.service_icon_svg}
                  className="h-12 w-12"
                  fallback={<Avatar initials={service.display_name.charAt(0)} size="lg" shape="rounded" />}
                />
                <div className="min-w-0 flex-1">
                  <h2 id="service-session-heading" className="font-display text-2xl font-bold text-trust-deep">
                    {service.display_name}
                  </h2>
                  <p className="mt-2 break-all font-mono text-xs text-text-secondary">{service.scope_url}</p>
                </div>
              </div>

              <div data-testid="service-session-status" className="mt-6 space-y-5">
                {!session && (
                  <>
                    <Badge variant="warning">No active session</Badge>
                    <p className="text-neutral-700">
                      Sign in to {service.display_name} so your agents can use it. Signing in does not
                      grant any agent new permissions.
                    </p>
                  </>
                )}
                {session && session.requires_reauthentication && (
                  <>
                    <Badge variant="error">Login required</Badge>
                    <p className="text-neutral-700">This session can no longer be renewed. Log in to reconnect.</p>
                  </>
                )}
                {session && !session.requires_reauthentication && (
                  <>
                    <div className="flex flex-wrap gap-2">
                      {session.access_token_expired ? (
                        <Badge variant="warning">Access Token Expired</Badge>
                      ) : (
                        <Badge variant="success" className="bg-success-dark border-success-dark">Active</Badge>
                      )}
                      {session.is_encrypted && <Badge variant="primary">Encrypted</Badge>}
                    </div>
                    <dl className="grid gap-4 rounded-lg bg-neutral-50 p-4 text-sm sm:grid-cols-3">
                      <div>
                        <dt className="text-text-secondary">Established</dt>
                        <dd className="mt-1 font-medium text-neutral-800">{formatTime(session.initiated_at)}</dd>
                      </div>
                      <div>
                        <dt className="text-text-secondary">Access token expires</dt>
                        <dd className="mt-1 font-medium text-neutral-800">{formatTime(session.access_token_expires_at)}</dd>
                      </div>
                      <div>
                        <dt className="text-text-secondary">Refresh rejection</dt>
                        <dd className="mt-1 font-medium text-neutral-800">Not observed</dd>
                      </div>
                    </dl>
                  </>
                )}
                {session && session.scope.length > 0 && (
                  <div>
                    <h3 className="text-sm font-semibold text-trust">Granted scopes</h3>
                    <ul aria-label="Granted scopes" className="mt-2 flex flex-wrap gap-2">
                      {session.scope.map((scope) => (
                        <li key={scope}>
                          <Badge variant="neutral" size="sm" shape="rounded" className="font-mono text-neutral-800">{scope}</Badge>
                        </li>
                      ))}
                    </ul>
                  </div>
                )}
              </div>

              <div className="mt-6 flex flex-wrap gap-3 border-t border-neutral-200 pt-6">
                {needsLogin ? (
                  <Button ref={loginButton} variant="primary" onClick={() => handleLogin(service.id)}>
                    Login
                  </Button>
                ) : session?.has_refresh_token ? (
                  <Button variant="secondary" className="bg-success-hover hover:bg-success-dark" isLoading={refreshing} onClick={() => void handleRefresh(service.id)}>
                    Refresh
                  </Button>
                ) : null}
                {session && (
                  <Button variant="danger" onClick={() => setConfirmingTermination(true)}>
                    Terminate
                  </Button>
                )}
              </div>

              <section aria-labelledby="dependent-agents-heading" className="mt-6 border-t border-neutral-200 pt-6">
                <h3 id="dependent-agents-heading" className="font-display text-lg font-semibold text-trust-deep">
                  Agents using this service
                </h3>
                {agents.length === 0 ? (
                  <p className="mt-2 text-text-secondary">None of your agents use this service.</p>
                ) : (
                  <ul data-testid="service-dependent-agents" className="mt-3 space-y-2">
                    {agents.map((agent) => (
                      <li key={agent.agent_id} className="rounded-lg bg-neutral-50 px-4 py-3 text-sm text-neutral-700">
                        {agent.display_name}
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            </Card>

            {session && (
              <TerminationDialog
                isOpen={confirmingTermination}
                onClose={() => {
                  setConfirmingTermination(false);
                  setTerminationError(null);
                }}
                onConfirm={() => void handleTerminationConfirm(service.id)}
                serviceName={service.display_name}
                dependentAgents={agents.map((agent) => ({ id: agent.agent_id, display_name: agent.display_name }))}
                loading={terminating}
                error={terminationError}
              />
            )}
          </>
        );
      }
    }
  };

  return (
    <AppLayout>
      <PageTransition>
        <div className="mx-auto w-full max-w-4xl space-y-6">
          <Breadcrumb
            items={[
              { label: 'Third-Party Sessions', href: '/sessions' },
              { label: state.kind === 'loaded' ? state.detail.service.display_name : 'Service session' },
            ]}
          />
          {alert && (
            <Alert
              variant={alert.type}
              title={alert.type === 'success' ? 'Success' : 'Error'}
              dismissible
              onDismiss={() => setAlert(null)}
            >
              <p>{alert.message}</p>
            </Alert>
          )}
          {renderBody()}
        </div>
      </PageTransition>
    </AppLayout>
  );
};

export default ThirdPartySessionDetailPage;
