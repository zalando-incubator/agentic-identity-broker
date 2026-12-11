import { Link, useNavigate } from 'react-router-dom';
import { Button } from '@design-system/components/primitives/Button';
import { Card } from '@design-system/components/data-display/Card';
import { AdminShell } from './AdminShell';
import { ChevronRightIcon, PencilIcon, PlusIcon } from './icons';
import { capabilityGroups, formatDate, permissionSetsUsing } from './mockData';
import { AccessBadge, CanonicalId, ScopeChip, ServiceTag } from './ui';

export default function CapabilityCataloguePage() {
  const navigate = useNavigate();
  const total = capabilityGroups.reduce((n, g) => n + g.capabilities.length, 0);
  return (
    <AdminShell
      breadcrumbs={[{ label: 'Access model' }, { label: 'Capabilities' }]}
      title="Capabilities"
      description={`${total} capabilities in ${capabilityGroups.length} groups. A capability's canonical ID is the key that policies match.`}
      actions={
        <Button
          variant="primary"
          iconBefore={<PlusIcon />}
          onClick={() => navigate('/capability-groups/new')}
        >
          New capability group
        </Button>
      }
    >
      <div className="space-y-6">
        {capabilityGroups.map((group) => (
          <Card
            key={group.id}
            padding="none"
            className="shadow-sm overflow-hidden"
            as="section"
            aria-labelledby={`h-${group.id}`}
          >
            <div className="flex items-start justify-between gap-6 px-6 py-5 border-b border-neutral-200 bg-neutral-50/60">
              <div>
                <div className="flex items-center gap-3">
                  <h2
                    id={`h-${group.id}`}
                    className="font-display text-xl font-semibold text-trust-deep"
                  >
                    {group.name}
                  </h2>
                  <CanonicalId value={group.canonicalId} />
                </div>
                <p className="mt-0.5 text-sm text-neutral-600">
                  {group.description} · updated {formatDate(group.updatedAt)}
                </p>
              </div>
              <Button
                variant="outline"
                size="sm"
                iconBefore={<PencilIcon />}
                onClick={() => navigate(`/capability-groups/${group.id}`)}
              >
                Edit group
              </Button>
            </div>
            <table className="w-full text-left">
              <thead>
                <tr className="text-xs uppercase tracking-wider text-neutral-600">
                  <th scope="col" className="px-6 py-2.5 font-semibold w-[34%]">
                    Capability
                  </th>
                  <th scope="col" className="px-3 py-2.5 font-semibold">
                    Access
                  </th>
                  <th scope="col" className="px-3 py-2.5 font-semibold">
                    Services and scopes
                  </th>
                  <th
                    scope="col"
                    className="px-6 py-2.5 font-semibold text-right"
                  >
                    Used by
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-neutral-200 border-t border-neutral-200">
                {group.capabilities.map((cap) => {
                  const sets = permissionSetsUsing(cap.id);
                  return (
                    <tr
                      key={cap.id}
                      className="align-top hover:bg-neutral-50 transition-colors duration-150"
                    >
                      <td className="px-6 py-4">
                        <p className="font-semibold text-trust-deep">
                          {cap.name}
                        </p>
                        <p className="text-sm text-neutral-600">
                          {cap.description}
                        </p>
                        <CanonicalId
                          value={cap.canonicalId}
                          className="mt-1.5 inline-block"
                        />
                      </td>
                      <td className="px-3 py-4">
                        <AccessBadge readOnly={cap.readOnly} />
                      </td>
                      <td className="px-3 py-4 space-y-2">
                        {cap.serviceScopes.map((ss) => (
                          <div key={ss.serviceId} className="space-y-1">
                            <ServiceTag serviceId={ss.serviceId} />
                            <div className="flex flex-wrap gap-1 pl-6">
                              {ss.scopes.length === 0 ? (
                                <span className="text-xs italic text-neutral-500">
                                  scope-less service
                                </span>
                              ) : (
                                ss.scopes.map((s) => (
                                  <ScopeChip key={s} scope={s} />
                                ))
                              )}
                            </div>
                          </div>
                        ))}
                      </td>
                      <td className="px-6 py-4 text-right">
                        {sets.length === 0 ? (
                          <span className="text-sm text-neutral-500">
                            Unused
                          </span>
                        ) : (
                          <ul className="space-y-1">
                            {sets.map((ps) => (
                              <li key={ps.id}>
                                <Link
                                  to={`/permission-sets/${ps.id}`}
                                  className="inline-flex items-center gap-1 text-sm font-medium text-trust hover:underline"
                                >
                                  {ps.name}
                                  <ChevronRightIcon className="w-3.5 h-3.5" />
                                </Link>
                              </li>
                            ))}
                          </ul>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </Card>
        ))}
      </div>
    </AdminShell>
  );
}
