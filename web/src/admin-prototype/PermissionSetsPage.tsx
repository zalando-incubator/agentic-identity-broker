import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { Button } from '@design-system/components/primitives/Button';
import { Badge } from '@design-system/components/primitives/Badge';
import { Card } from '@design-system/components/data-display/Card';
import {
  Table,
  type TableColumn,
} from '@design-system/components/data-display/Table';
import { TextInput } from '@design-system/components/inputs/TextInput';
import { AdminShell } from './AdminShell';
import { PlusIcon, SearchIcon, TagIcon } from './icons';
import {
  agentsDeclaring,
  effectiveScopes,
  formatDate,
  permissionSets,
  type PermissionSet,
} from './mockData';
import { CanonicalId, ServiceTag } from './ui';

type Row = {
  id: string;
  set: PermissionSet;
};

const columns: TableColumn<Row>[] = [
  {
    key: 'name',
    header: 'Permission set',
    width: '34%',
    accessor: ({ set }) => (
      <div className="py-1">
        <Link
          to={`/permission-sets/${set.id}`}
          className="font-semibold text-trust-deep hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-trust-hover rounded"
        >
          {set.name}
        </Link>
        <p className="text-xs text-neutral-600 mt-0.5 line-clamp-1">
          {set.description}
        </p>
        <CanonicalId value={set.canonicalId} className="mt-1.5 inline-block" />
      </div>
    ),
  },
  {
    key: 'capabilities',
    header: 'Capabilities',
    accessor: ({ set }) => {
      const mandatory = set.capabilities.filter(
        (c) => c.requirementType === 'mandatory',
      ).length;
      const optional = set.capabilities.length - mandatory;
      return (
        <div className="text-sm text-neutral-800">
          <span className="font-semibold">{set.capabilities.length}</span>
          <span className="text-neutral-600">
            {' '}
            · {mandatory} mandatory{optional > 0 && `, ${optional} optional`}
          </span>
        </div>
      );
    },
  },
  {
    key: 'services',
    header: 'Services',
    accessor: ({ set }) => (
      <div className="flex flex-col gap-1">
        {effectiveScopes(set.capabilities).map((s) => (
          <ServiceTag key={s.serviceId} serviceId={s.serviceId} />
        ))}
      </div>
    ),
  },
  {
    key: 'agents',
    header: 'Declared by',
    accessor: ({ set }) => {
      const n = agentsDeclaring(set.id).length;
      return (
        <span className="text-sm text-neutral-800">
          {n === 0 ? (
            <span className="text-neutral-500">No agents</span>
          ) : (
            `${n} agent${n === 1 ? '' : 's'}`
          )}
        </span>
      );
    },
  },
  {
    key: 'labels',
    header: 'Labels',
    accessor: ({ set }) => (
      <div className="flex flex-wrap gap-1">
        {Object.entries(set.labels).map(([k, v]) => (
          <Badge
            key={k}
            variant="neutral"
            size="sm"
            shape="rounded"
            iconBefore={<TagIcon />}
            className="bg-white text-neutral-700 border-neutral-300 font-mono"
          >
            {k}={v}
          </Badge>
        ))}
      </div>
    ),
  },
  {
    key: 'updated',
    header: 'Updated',
    align: 'right',
    accessor: ({ set }) => (
      <span className="text-sm text-neutral-600 whitespace-nowrap">
        {formatDate(set.updatedAt)}
      </span>
    ),
  },
];

export default function PermissionSetsPage() {
  const navigate = useNavigate();
  const [query, setQuery] = useState('');
  const rows = useMemo<Row[]>(
    () =>
      permissionSets
        .filter((s) =>
          `${s.name} ${s.canonicalId ?? ''} ${s.description}`
            .toLowerCase()
            .includes(query.toLowerCase()),
        )
        .map((set) => ({ id: set.id, set })),
    [query],
  );

  return (
    <AdminShell
      breadcrumbs={[{ label: 'Access model' }, { label: 'Permission Sets' }]}
      title="Permission Sets"
      description="Bundles of capabilities that agents declare and users consent to."
      actions={
        <Button
          variant="primary"
          iconBefore={<PlusIcon />}
          onClick={() => navigate('/permission-sets/new')}
        >
          New permission set
        </Button>
      }
    >
      <Card padding="none" className="shadow-sm overflow-hidden">
        <div className="flex items-center justify-between gap-4 px-6 py-4 border-b border-neutral-200">
          <div className="w-80">
            <TextInput
              aria-label="Search permission sets"
              placeholder="Search by name or canonical ID"
              size="sm"
              iconBefore={<SearchIcon />}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <p className="text-sm text-neutral-600">
            {rows.length} of {permissionSets.length} sets
          </p>
        </div>
        <Table columns={columns} data={rows} hover />
      </Card>
    </AdminShell>
  );
}
