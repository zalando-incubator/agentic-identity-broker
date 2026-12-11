import { useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { Alert } from '@design-system/components/feedback/Alert';
import { EmptyState } from '@design-system/components/feedback/EmptyState';
import { Badge } from '@design-system/components/primitives/Badge';
import { Button } from '@design-system/components/primitives/Button';
import { Card } from '@design-system/components/data-display/Card';
import { TextArea } from '@design-system/components/inputs/TextArea';
import { TextInput } from '@design-system/components/inputs/TextInput';
import { Tooltip } from '@design-system/components/overlays/Tooltip';
import { cn } from '@design-system/utils';
import { AdminShell } from './AdminShell';
import { AddCapabilitiesModal } from './AddCapabilitiesModal';
import { PlusIcon, TagIcon, TrashIcon, XIcon } from './icons';
import {
  agentsDeclaring,
  effectiveScopes,
  findCapability,
  permissionSets,
  type CapabilityEntry,
  type PermissionSet,
  type RequirementType,
} from './mockData';
import {
  AccessBadge,
  CanonicalId,
  ScopeChip,
  SectionHeading,
  SegmentedControl,
  ServiceTag,
} from './ui';

const emptySet: PermissionSet = {
  id: 'new',
  canonicalId: null,
  name: '',
  description: '',
  capabilities: [],
  labels: {},
  updatedAt: new Date().toISOString(),
};

function CapabilityEntryRow({
  entry,
  onChange,
  onRemove,
}: {
  entry: CapabilityEntry;
  onChange: (type: RequirementType) => void;
  onRemove: () => void;
}) {
  const found = findCapability(entry.capabilityId);
  if (!found) return null;
  const { capability, group } = found;
  return (
    <li className="grid grid-cols-[1fr_auto] gap-x-6 gap-y-3 px-6 py-4">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <p className="font-semibold text-trust-deep">{capability.name}</p>
          <AccessBadge readOnly={capability.readOnly} />
        </div>
        <p className="mt-0.5 text-sm text-neutral-600">
          {capability.description}
        </p>
        <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-neutral-600">
          <CanonicalId value={capability.canonicalId} />
          <span>in {group.name}</span>
        </div>
      </div>
      <div className="flex items-start gap-2">
        <SegmentedControl
          label={`Requirement for ${capability.name}`}
          value={entry.requirementType}
          onChange={onChange}
          options={[
            { value: 'mandatory', label: 'Mandatory' },
            { value: 'optional', label: 'Optional' },
          ]}
        />
        <Tooltip content="Remove from set" position="top">
          <button
            type="button"
            onClick={onRemove}
            aria-label={`Remove ${capability.name}`}
            className="p-1.5 rounded-md text-neutral-500 hover:text-error-primary hover:bg-error-light/50 transition-colors duration-150 focus:outline-none focus-visible:ring-2 focus-visible:ring-trust-hover"
          >
            <TrashIcon />
          </button>
        </Tooltip>
      </div>
      <div className="col-span-2 flex flex-col gap-1.5">
        {capability.serviceScopes.map((ss) => (
          <div key={ss.serviceId} className="flex flex-wrap items-center gap-2">
            <ServiceTag serviceId={ss.serviceId} />
            <span className="text-neutral-400" aria-hidden="true">
              →
            </span>
            {ss.scopes.length === 0 ? (
              <span className="text-xs italic text-neutral-500">
                scope-less service
              </span>
            ) : (
              ss.scopes.map((s) => <ScopeChip key={s} scope={s} />)
            )}
          </div>
        ))}
      </div>
    </li>
  );
}

export default function PermissionSetEditorPage() {
  const { id } = useParams();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const isNew = id === 'new';
  const source = isNew
    ? emptySet
    : (permissionSets.find((s) => s.id === id) ?? emptySet);

  const [name, setName] = useState(source.name);
  const [canonicalId, setCanonicalId] = useState(source.canonicalId ?? '');
  const [description, setDescription] = useState(source.description);
  const [entries, setEntries] = useState<CapabilityEntry[]>(() => {
    const base = source.capabilities.map((e) => ({ ...e }));
    if (params.get('state') === 'conflict') {
      return base
        .filter((e) => e.capabilityId !== 'cap-cal-view')
        .map((e) =>
          e.capabilityId === 'cap-cal-manage'
            ? { ...e, requirementType: 'mandatory' as const }
            : e,
        );
    }
    return base;
  });
  const [labels, setLabels] = useState(source.labels);
  const [modalOpen, setModalOpen] = useState(params.get('modal') === 'add');
  const conflict = params.get('state') === 'conflict';

  const dirty =
    conflict ||
    name !== source.name ||
    description !== source.description ||
    JSON.stringify(entries) !== JSON.stringify(source.capabilities);

  const scopes = effectiveScopes(entries);
  const declaringAgents = agentsDeclaring(source.id);
  const mandatoryCount = entries.filter(
    (e) => e.requirementType === 'mandatory',
  ).length;

  return (
    <AdminShell
      breadcrumbs={[
        { label: 'Access model' },
        { label: 'Permission Sets', href: '#/permission-sets' },
        { label: isNew ? 'New permission set' : source.name },
      ]}
      title={isNew ? 'New permission set' : source.name}
      description={
        isNew ? (
          'Choose the capabilities that agents can declare with this set.'
        ) : (
          <span className="flex items-center gap-3">
            <CanonicalId value={source.canonicalId} />
            <span className="font-mono text-xs text-neutral-500">
              {source.id}
            </span>
          </span>
        )
      }
      footer={
        <>
          <p className="text-sm text-neutral-700">
            {conflict ? (
              <span className="text-error-dark font-medium">
                Resolve the conflict before saving.
              </span>
            ) : isNew ? (
              'Fill in the details and add at least one capability.'
            ) : dirty ? (
              'You have unsaved changes.'
            ) : (
              'No unsaved changes.'
            )}
          </p>
          <div className="flex gap-3">
            <Button
              variant="ghost"
              onClick={() => navigate('/permission-sets')}
            >
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={conflict || !dirty || entries.length === 0 || !name}
            >
              {isNew ? 'Create permission set' : 'Save changes'}
            </Button>
          </div>
        </>
      }
      actions={
        !isNew && (
          <Button
            variant="outline"
            iconBefore={<TrashIcon />}
            disabled={declaringAgents.length > 0}
          >
            Delete
          </Button>
        )
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)_22rem] gap-8 ">
        <div className="space-y-6">
          {conflict && (
            <Alert
              variant="error"
              title="Saving would break 1 agent (409 Conflict)"
            >
              <p>
                <span className="font-semibold">Executive Assistant</span> lists{' '}
                <CanonicalId value="google-calendar-view" /> in its entry for
                this set. Removing the capability would invalidate that entry.
                Remove it from the agent first, or keep the capability in the
                set.
              </p>
            </Alert>
          )}

          <Card
            padding="default"
            className="shadow-sm"
            as="section"
            aria-labelledby="details-heading"
          >
            <div className="space-y-5">
              <h2
                id="details-heading"
                className="font-display text-xl font-semibold text-trust-deep"
              >
                Details
              </h2>
              <div className="grid grid-cols-2 gap-5">
                <TextInput
                  label="Name"
                  required
                  value={name}
                  maxLength={255}
                  placeholder="e.g. Calendar Assistant"
                  helperText="Shown to users on the consent screen."
                  onChange={(e) => setName(e.target.value)}
                />
                <TextInput
                  label="Canonical ID"
                  value={canonicalId}
                  placeholder="e.g. calendar-assistant"
                  helperText="Optional. Letters, digits, '.', '_' and '-'."
                  className="font-mono"
                  onChange={(e) => setCanonicalId(e.target.value)}
                />
              </div>
              <TextArea
                label="Description"
                required
                rows={2}
                value={description}
                placeholder="What an agent can do with this set"
                helperText="Users read this when they decide whether to grant the set."
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
          </Card>

          <Card
            padding="none"
            className="shadow-sm"
            as="section"
            aria-labelledby="caps-heading"
          >
            <div className="px-6 pt-6 pb-4 border-b border-neutral-200">
              <div className="flex items-start justify-between gap-4">
                <div>
                  <h2
                    id="caps-heading"
                    className="font-display text-xl font-semibold text-trust-deep"
                  >
                    Capabilities
                  </h2>
                  <p className="mt-0.5 text-sm text-neutral-600">
                    {entries.length} entries · {mandatoryCount} mandatory. Users
                    must grant mandatory capabilities and may decline optional
                    ones.
                  </p>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  className="whitespace-nowrap shrink-0"
                  iconBefore={<PlusIcon />}
                  onClick={() => setModalOpen(true)}
                >
                  Add capabilities
                </Button>
              </div>
            </div>
            {entries.length === 0 ? (
              <div className="p-6">
                <EmptyState
                  title="No capabilities yet"
                  description="A permission set needs at least one capability."
                  primaryAction={{
                    label: 'Add capabilities',
                    onClick: () => setModalOpen(true),
                  }}
                  size="compact"
                />
              </div>
            ) : (
              <ul className="divide-y divide-neutral-200">
                {entries.map((entry) => (
                  <CapabilityEntryRow
                    key={entry.capabilityId}
                    entry={entry}
                    onChange={(type) =>
                      setEntries((prev) =>
                        prev.map((e) =>
                          e.capabilityId === entry.capabilityId
                            ? { ...e, requirementType: type }
                            : e,
                        ),
                      )
                    }
                    onRemove={() =>
                      setEntries((prev) =>
                        prev.filter(
                          (e) => e.capabilityId !== entry.capabilityId,
                        ),
                      )
                    }
                  />
                ))}
              </ul>
            )}
          </Card>

          <Card
            padding="default"
            className="shadow-sm"
            as="section"
            aria-labelledby="labels-heading"
          >
            <div className="space-y-4">
              <div>
                <h2
                  id="labels-heading"
                  className="font-display text-xl font-semibold text-trust-deep"
                >
                  Labels
                </h2>
                <p className="mt-0.5 text-sm text-neutral-600">
                  Identifying metadata for operators. Labels have no runtime
                  effect on permission sets.
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                {Object.entries(labels).map(([k, v]) => (
                  <Badge
                    key={k}
                    variant="neutral"
                    size="md"
                    shape="rounded"
                    iconBefore={<TagIcon />}
                    className="bg-white text-neutral-800 border-neutral-300 font-mono"
                  >
                    {k}={v}
                    <button
                      type="button"
                      aria-label={`Remove label ${k}`}
                      className="ml-1 text-neutral-500 hover:text-error-primary"
                      onClick={() =>
                        setLabels((prev) =>
                          Object.fromEntries(
                            Object.entries(prev).filter(([key]) => key !== k),
                          ),
                        )
                      }
                    >
                      <XIcon className="w-3 h-3" />
                    </button>
                  </Badge>
                ))}
                <Button variant="ghost" size="sm" iconBefore={<PlusIcon />}>
                  Add label
                </Button>
              </div>
            </div>
          </Card>
        </div>

        <aside className="space-y-6">
          <Card
            padding="default"
            className="shadow-sm"
            as="section"
            aria-label="Effective scopes"
          >
            <div className="space-y-4">
              <SectionHeading
                title="Effective scopes"
                description="Union of the capabilities' scopes per service. Derived; not editable."
              />
              {scopes.length === 0 ? (
                <p className="text-sm text-neutral-500">
                  Add capabilities to see the scopes this set requests.
                </p>
              ) : (
                <ul className="space-y-4">
                  {scopes.map((s) => (
                    <li key={s.serviceId} className="space-y-2">
                      <div className="flex items-center justify-between">
                        <ServiceTag serviceId={s.serviceId} />
                        <span className="text-xs text-neutral-600">
                          {s.mandatory ? 'Required' : 'Only if granted'}
                        </span>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {s.scopes.length === 0 ? (
                          <span className="text-xs italic text-neutral-500">
                            no scopes
                          </span>
                        ) : (
                          s.scopes.map((scope) => (
                            <ScopeChip key={scope} scope={scope} />
                          ))
                        )}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </Card>

          {!isNew && (
            <Card
              padding="default"
              className="shadow-sm"
              as="section"
              aria-labelledby="agents-heading"
            >
              <div className="space-y-4">
                <div>
                  <h2
                    id="agents-heading"
                    className="font-display text-xl font-semibold text-trust-deep"
                  >
                    Declared by
                  </h2>
                  <p className="mt-0.5 text-sm text-neutral-600">
                    The broker rejects a save that would invalidate one of these
                    agents.
                  </p>
                </div>
                <ul className="space-y-2">
                  {declaringAgents.map((agent) => {
                    const broken =
                      conflict && agent.name === 'Executive Assistant';
                    return (
                      <li
                        key={agent.id}
                        className={cn(
                          'flex items-center justify-between rounded-md border px-3 py-2',
                          broken
                            ? 'border-error-primary bg-error-light/40'
                            : 'border-neutral-200',
                        )}
                      >
                        <span className="text-sm font-medium text-trust-deep">
                          {agent.name}
                        </span>
                        {broken ? (
                          <Badge variant="error" size="sm" shape="rounded">
                            Would break
                          </Badge>
                        ) : (
                          <span className="text-xs text-neutral-600">
                            {agent.entryCapabilities?.[source.id]
                              ? `Lists ${agent.entryCapabilities[source.id].length} of ${source.capabilities.length}`
                              : 'All capabilities'}
                          </span>
                        )}
                      </li>
                    );
                  })}
                </ul>
              </div>
            </Card>
          )}
        </aside>
      </div>

      <AddCapabilitiesModal
        isOpen={modalOpen}
        onClose={() => setModalOpen(false)}
        includedIds={entries.map((e) => e.capabilityId)}
        initialSelection={
          params.get('modal') === 'add' ? ['cap-cal-freebusy'] : []
        }
        onAdd={(ids) => {
          setEntries((prev) => [
            ...prev,
            ...ids.map((capabilityId) => ({
              capabilityId,
              requirementType: 'optional' as const,
            })),
          ]);
          setModalOpen(false);
        }}
      />
    </AdminShell>
  );
}
