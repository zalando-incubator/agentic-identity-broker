import { useState } from 'react';
import { Modal } from '@design-system/components/overlays/Modal';
import { Button } from '@design-system/components/primitives/Button';
import { Checkbox } from '@design-system/components/inputs/Checkbox';
import { TextInput } from '@design-system/components/inputs/TextInput';
import { capabilityGroups, findService } from './mockData';
import { SearchIcon } from './icons';
import { AccessBadge, CanonicalId } from './ui';

interface AddCapabilitiesModalProps {
  isOpen: boolean;
  onClose: () => void;
  includedIds: string[];
  onAdd: (ids: string[]) => void;
  initialSelection?: string[];
}

export function AddCapabilitiesModal({
  isOpen,
  onClose,
  includedIds,
  onAdd,
  initialSelection = [],
}: AddCapabilitiesModalProps) {
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<string[]>(initialSelection);

  const toggle = (id: string) =>
    setSelected((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );

  const q = query.toLowerCase();
  const groups = capabilityGroups
    .map((g) => ({
      ...g,
      capabilities: g.capabilities.filter((c) =>
        `${c.name} ${c.canonicalId} ${g.name}`.toLowerCase().includes(q),
      ),
    }))
    .filter((g) => g.capabilities.length > 0);

  return (
    <Modal
      isOpen={isOpen}
      onClose={onClose}
      title="Add capabilities"
      size="lg"
      scrollable
      footer={
        <div className="flex items-center justify-between w-full">
          <p className="text-sm text-neutral-600">
            New entries are added as{' '}
            <span className="font-semibold text-trust-deep">optional</span>.
          </p>
          <div className="flex gap-3">
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={selected.length === 0}
              onClick={() => {
                onAdd(selected);
                setSelected([]);
              }}
            >
              {selected.length === 0
                ? 'Add capabilities'
                : `Add ${selected.length} capabilit${selected.length === 1 ? 'y' : 'ies'}`}
            </Button>
          </div>
        </div>
      }
    >
      <div className="space-y-5">
        <TextInput
          aria-label="Search capabilities"
          placeholder="Search capabilities by name, canonical ID or group"
          size="sm"
          iconBefore={<SearchIcon />}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        {groups.map((group) => (
          <section key={group.id} aria-labelledby={`grp-${group.id}`}>
            <h3
              id={`grp-${group.id}`}
              className="text-xs font-semibold uppercase tracking-wider text-neutral-600 mb-2"
            >
              {group.name}
            </h3>
            <ul className="divide-y divide-neutral-200 rounded-lg border border-neutral-200">
              {group.capabilities.map((cap) => {
                const included = includedIds.includes(cap.id);
                return (
                  <li
                    key={cap.id}
                    className={`flex items-start gap-3 px-4 py-3 ${included ? 'bg-neutral-50' : ''}`}
                  >
                    <div className="flex-1 min-w-0">
                      <Checkbox
                        id={`add-${cap.id}`}
                        label={cap.name}
                        description={cap.description}
                        checked={included || selected.includes(cap.id)}
                        disabled={included}
                        onChange={() => toggle(cap.id)}
                      />
                      <div className="ml-8 mt-2 flex flex-wrap items-center gap-2">
                        <CanonicalId value={cap.canonicalId} />
                        {cap.serviceScopes.map((ss) => (
                          <span
                            key={ss.serviceId}
                            className="text-xs text-neutral-600"
                          >
                            {findService(ss.serviceId)?.name}
                          </span>
                        ))}
                      </div>
                    </div>
                    <div className="flex flex-col items-end gap-1">
                      <AccessBadge readOnly={cap.readOnly} />
                      {included && (
                        <span className="text-xs text-neutral-600">
                          Already in set
                        </span>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          </section>
        ))}
      </div>
    </Modal>
  );
}
