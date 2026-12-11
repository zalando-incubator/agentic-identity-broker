import { useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { Alert } from '@design-system/components/feedback/Alert';
import { Button } from '@design-system/components/primitives/Button';
import { Card } from '@design-system/components/data-display/Card';
import { Select } from '@design-system/components/inputs/Select';
import { Switch } from '@design-system/components/inputs/Switch';
import { TextArea } from '@design-system/components/inputs/TextArea';
import { TextInput } from '@design-system/components/inputs/TextInput';
import { cn } from '@design-system/utils';
import { AdminShell } from './AdminShell';
import { PencilIcon, PlusIcon, TrashIcon, XIcon } from './icons';
import {
  capabilityGroups,
  findService,
  permissionSetsUsing,
  services,
  type Capability,
  type CapabilityGroup,
} from './mockData';
import { AccessBadge, CanonicalId, LockedHint, ServiceTag } from './ui';

interface DraftCapability extends Capability {
  isNew: boolean;
}

const emptyGroup: CapabilityGroup = {
  id: 'new',
  canonicalId: null,
  name: '',
  description: '',
  capabilities: [],
  updatedAt: new Date().toISOString(),
};

function newCapability(): DraftCapability {
  return {
    id: `draft-${Math.random().toString(36).slice(2, 8)}`,
    canonicalId: '',
    name: '',
    description: '',
    readOnly: true,
    serviceScopes: [],
    isNew: true,
  };
}

function ScopeEditor({
  scopes,
  scopeless,
  onChange,
  serviceName,
}: {
  scopes: string[];
  scopeless: boolean;
  onChange: (scopes: string[]) => void;
  serviceName: string;
}) {
  const [value, setValue] = useState('');
  if (scopeless) {
    return (
      <p className="text-xs italic text-neutral-500">
        This service defines no scopes.
      </p>
    );
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {scopes.map((scope) => (
        <span
          key={scope}
          className="inline-flex items-center gap-1 font-mono text-xs text-neutral-800 bg-white border border-neutral-300 rounded px-2 py-1"
        >
          {scope}
          <button
            type="button"
            aria-label={`Remove scope ${scope}`}
            onClick={() => onChange(scopes.filter((s) => s !== scope))}
            className="text-neutral-500 hover:text-error-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-trust-hover rounded"
          >
            <XIcon className="w-3 h-3" />
          </button>
        </span>
      ))}
      <form
        className="inline-flex"
        onSubmit={(e) => {
          e.preventDefault();
          const v = value.trim();
          if (v && !scopes.includes(v)) onChange([...scopes, v]);
          setValue('');
        }}
      >
        <input
          aria-label={`Add scope for ${serviceName}`}
          placeholder="Add scope ↵"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          className="font-mono text-xs w-44 px-2 py-1 rounded border border-dashed border-neutral-400 bg-transparent placeholder-neutral-500 focus:outline-none focus:border-trust focus:ring-1 focus:ring-trust"
        />
      </form>
    </div>
  );
}

function CapabilityEditorCard({
  cap,
  defaultExpanded,
  onChange,
  onRemove,
}: {
  cap: DraftCapability;
  defaultExpanded: boolean;
  onChange: (cap: DraftCapability) => void;
  onRemove: () => void;
}) {
  const usedBy = cap.isNew ? [] : permissionSetsUsing(cap.id);
  const [serviceToAdd, setServiceToAdd] = useState<string | null>(null);
  const [expanded, setExpanded] = useState(defaultExpanded || cap.isNew);
  const bodyId = `cap-body-${cap.id}`;
  const availableServices = services.filter(
    (s) => !cap.serviceScopes.some((ss) => ss.serviceId === s.id),
  );

  const removeButton = (
    <Button
      variant="ghost"
      size="sm"
      iconBefore={<TrashIcon />}
      disabled={usedBy.length > 0}
      onClick={onRemove}
      aria-label={`Delete capability ${cap.name || 'draft'}`}
    >
      Delete
    </Button>
  );

  return (
    <Card
      padding="none"
      as="article"
      className={cn('shadow-sm', cap.isNew && 'ring-2 ring-cta/60')}
      aria-label={cap.name || 'New capability'}
    >
      <div className="flex items-center justify-between gap-4 px-6 py-3 border-b border-neutral-200 bg-neutral-50/60">
        <div className="flex items-center gap-3 min-w-0">
          {cap.isNew ? (
            <span className="text-xs font-semibold uppercase tracking-wider text-cta-hover">
              New capability
            </span>
          ) : (
            <>
              <span className="font-semibold text-trust-deep whitespace-nowrap">
                {cap.name}
              </span>
              <CanonicalId
                value={cap.canonicalId}
                className="whitespace-nowrap"
              />
              <AccessBadge readOnly={cap.readOnly} />
            </>
          )}
          {expanded && usedBy.length > 0 && (
            <span className="text-xs text-neutral-600 truncate">
              Used by {usedBy.map((s) => s.name).join(', ')}. Remove it there
              before deleting.
            </span>
          )}
        </div>
        <div className="flex items-center gap-1 shrink-0">
          {expanded && removeButton}
          {!cap.isNew && (
            <Button
              variant="ghost"
              size="sm"
              aria-expanded={expanded}
              aria-controls={bodyId}
              iconBefore={expanded ? undefined : <PencilIcon />}
              onClick={() => setExpanded((v) => !v)}
            >
              {expanded ? 'Collapse' : 'Edit'}
            </Button>
          )}
        </div>
      </div>

      {!expanded && (
        <div className="px-6 py-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
          <span className="text-neutral-700">{cap.description}</span>
          {cap.serviceScopes.map((ss) => (
            <span key={ss.serviceId} className="inline-flex items-center gap-2">
              <ServiceTag serviceId={ss.serviceId} />
              <span className="text-xs text-neutral-600">
                {ss.scopes.length} scope{ss.scopes.length === 1 ? '' : 's'}
              </span>
            </span>
          ))}
          <span className="text-xs text-neutral-600 ml-auto">
            {usedBy.length === 0
              ? 'Unused'
              : `Used by ${usedBy.map((u) => u.name).join(', ')}`}
          </span>
        </div>
      )}

      {expanded && (
        <div id={bodyId} className="px-6 py-5 space-y-5">
          <div className="grid grid-cols-2 gap-5">
            <div>
              <TextInput
                label="Canonical ID"
                required
                size="sm"
                value={cap.canonicalId}
                disabled={!cap.isNew}
                placeholder="e.g. google-calendar-view"
                className="font-mono"
                onChange={(e) =>
                  onChange({ ...cap, canonicalId: e.target.value })
                }
                helperText={
                  cap.isNew
                    ? 'Globally unique. Policies match on this value. Cannot be changed later.'
                    : undefined
                }
              />
              {!cap.isNew && (
                <LockedHint>
                  Fixed at creation: policies match on this value.
                </LockedHint>
              )}
            </div>
            <TextInput
              label="Name"
              required
              size="sm"
              value={cap.name}
              placeholder="e.g. View calendar events"
              onChange={(e) => onChange({ ...cap, name: e.target.value })}
            />
          </div>
          <TextArea
            label="Description"
            required
            rows={2}
            value={cap.description}
            placeholder="What this capability lets an agent do"
            onChange={(e) => onChange({ ...cap, description: e.target.value })}
          />
          <Switch
            checked={cap.readOnly}
            onChange={(readOnly) => onChange({ ...cap, readOnly })}
            label="Read-only"
            description="Your classification for policies and the consent screen. The broker does not check it against the scopes."
            size="sm"
          />

          <div>
            <div className="flex items-baseline justify-between">
              <h3 className="text-sm font-semibold text-trust-deep">
                Services and scopes
              </h3>
              {!cap.isNew && (
                <LockedHint>
                  Services are fixed at creation; scopes can change.
                </LockedHint>
              )}
            </div>
            <ul className="mt-3 space-y-3">
              {cap.serviceScopes.map((ss) => {
                const service = findService(ss.serviceId);
                return (
                  <li
                    key={ss.serviceId}
                    className="rounded-lg border border-neutral-200 bg-neutral-50 px-4 py-3"
                  >
                    <div className="flex items-center justify-between mb-2">
                      <ServiceTag serviceId={ss.serviceId} />
                      {cap.isNew && (
                        <button
                          type="button"
                          aria-label={`Remove ${service?.name}`}
                          onClick={() =>
                            onChange({
                              ...cap,
                              serviceScopes: cap.serviceScopes.filter(
                                (x) => x.serviceId !== ss.serviceId,
                              ),
                            })
                          }
                          className="p-1 rounded text-neutral-500 hover:text-error-primary"
                        >
                          <XIcon />
                        </button>
                      )}
                    </div>
                    <ScopeEditor
                      serviceName={service?.name ?? ss.serviceId}
                      scopes={ss.scopes}
                      scopeless={!!service?.scopeless}
                      onChange={(scopes) =>
                        onChange({
                          ...cap,
                          serviceScopes: cap.serviceScopes.map((x) =>
                            x.serviceId === ss.serviceId ? { ...x, scopes } : x,
                          ),
                        })
                      }
                    />
                  </li>
                );
              })}
            </ul>
            {cap.isNew && (
              <div className="mt-3 flex items-center gap-3">
                <div className="w-72">
                  <Select
                    aria-label="Add a service"
                    size="sm"
                    placeholder="Choose a service"
                    value={serviceToAdd}
                    onChange={(v) => setServiceToAdd(v as string)}
                    options={availableServices.map((s) => ({
                      value: s.id,
                      label: s.name,
                    }))}
                  />
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  iconBefore={<PlusIcon />}
                  disabled={!serviceToAdd}
                  onClick={() => {
                    if (!serviceToAdd) return;
                    onChange({
                      ...cap,
                      serviceScopes: [
                        ...cap.serviceScopes,
                        { serviceId: serviceToAdd, scopes: [] },
                      ],
                    });
                    setServiceToAdd(null);
                  }}
                >
                  Add service
                </Button>
              </div>
            )}
          </div>
        </div>
      )}
    </Card>
  );
}

export default function CapabilityGroupEditorPage() {
  const { id } = useParams();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const isNew = id === 'new';
  const source = isNew
    ? emptyGroup
    : (capabilityGroups.find((g) => g.id === id) ?? emptyGroup);

  const [name, setName] = useState(source.name);
  const [canonicalId, setCanonicalId] = useState(source.canonicalId ?? '');
  const [description, setDescription] = useState(source.description);
  const [caps, setCaps] = useState<DraftCapability[]>(() => {
    const existing = source.capabilities.map((c) => ({
      ...c,
      serviceScopes: c.serviceScopes.map((ss) => ({
        ...ss,
        scopes: [...ss.scopes],
      })),
      isNew: false,
    }));
    if (isNew || params.get('state') === 'new-capability') {
      const draft = newCapability();
      if (!isNew) {
        draft.canonicalId = 'google-calendar-delegate';
        draft.name = 'Manage delegates';
        draft.description =
          "Add or remove people who can manage the user's calendar";
        draft.readOnly = false;
        draft.serviceScopes = [
          {
            serviceId: 'svc-google',
            scopes: ['https://www.googleapis.com/auth/calendar.acls'],
          },
        ];
      }
      return [...existing, draft];
    }
    return existing;
  });

  const draftCount = caps.filter((c) => c.isNew).length;

  return (
    <AdminShell
      breadcrumbs={[
        { label: 'Access model' },
        { label: 'Capabilities', href: '#/capability-groups' },
        { label: isNew ? 'New group' : source.name },
      ]}
      title={isNew ? 'New capability group' : source.name}
      footer={
        <>
          <p className="text-sm text-neutral-700">
            {isNew
              ? 'Add a name, a description and at least one capability.'
              : draftCount > 0
                ? `${draftCount} new capabilit${draftCount === 1 ? 'y' : 'ies'} not saved yet.`
                : 'No unsaved changes.'}
          </p>
          <div className="flex gap-3">
            <Button
              variant="ghost"
              onClick={() => navigate('/capability-groups')}
            >
              Cancel
            </Button>
            <Button variant="primary">
              {isNew ? 'Create group' : 'Save group'}
            </Button>
          </div>
        </>
      }
      description={
        isNew ? (
          'Groups organise the catalogue. They have no runtime meaning.'
        ) : (
          <CanonicalId value={source.canonicalId} />
        )
      }
    >
      <div className="max-w-4xl space-y-6 ">
        {!isNew && (
          <Alert variant="info" title="Existing capabilities are partly locked">
            A capability&apos;s canonical ID and its set of services are fixed
            once it exists, so existing grants never silently widen. To move a
            capability to other services, create a new capability and switch the
            permission sets to it.
          </Alert>
        )}

        <Card
          padding="default"
          className="shadow-sm"
          as="section"
          aria-labelledby="group-details"
        >
          <div className="space-y-5">
            <h2
              id="group-details"
              className="font-display text-xl font-semibold text-trust-deep"
            >
              Group
            </h2>
            <div className="grid grid-cols-2 gap-5">
              <TextInput
                label="Name"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Google Calendar"
              />
              <TextInput
                label="Canonical ID"
                value={canonicalId}
                className="font-mono"
                placeholder="e.g. google-calendar"
                helperText="Optional. Clearing it on save removes it."
                onChange={(e) => setCanonicalId(e.target.value)}
              />
            </div>
            <TextArea
              label="Description"
              required
              rows={2}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>
        </Card>

        <div className="flex items-end justify-between">
          <div>
            <h2 className="font-display text-xl font-semibold text-trust-deep">
              Capabilities
            </h2>
            <p className="text-sm text-neutral-600">
              {caps.length} in this group. A group needs at least one.
            </p>
          </div>
          <Button
            variant="outline"
            size="sm"
            className="whitespace-nowrap shrink-0"
            iconBefore={<PlusIcon />}
            onClick={() => setCaps((prev) => [...prev, newCapability()])}
          >
            Add capability
          </Button>
        </div>

        <div className="space-y-5">
          {caps.map((cap) => (
            <CapabilityEditorCard
              key={cap.id}
              cap={cap}
              defaultExpanded={cap.id === params.get('expand')}
              onChange={(next) =>
                setCaps((prev) => prev.map((c) => (c.id === cap.id ? next : c)))
              }
              onRemove={() =>
                setCaps((prev) => prev.filter((c) => c.id !== cap.id))
              }
            />
          ))}
        </div>
      </div>
    </AdminShell>
  );
}
