export type RequirementType = 'mandatory' | 'optional';

export interface Service {
  id: string;
  canonicalId: string;
  name: string;
  scopeless?: boolean;
}

export interface CapabilityServiceScope {
  serviceId: string;
  scopes: string[];
}

export interface Capability {
  id: string;
  canonicalId: string;
  name: string;
  description: string;
  readOnly: boolean;
  serviceScopes: CapabilityServiceScope[];
}

export interface CapabilityGroup {
  id: string;
  canonicalId: string | null;
  name: string;
  description: string;
  capabilities: Capability[];
  updatedAt: string;
}

export interface CapabilityEntry {
  capabilityId: string;
  requirementType: RequirementType;
}

export interface PermissionSet {
  id: string;
  canonicalId: string | null;
  name: string;
  description: string;
  capabilities: CapabilityEntry[];
  labels: Record<string, string>;
  updatedAt: string;
}

export interface AgentRef {
  id: string;
  name: string;
  permissionSetIds: string[];
  /** Explicit capability subsets per permission set; absent means every set entry. */
  entryCapabilities?: Record<string, string[]>;
}

export const services: Service[] = [
  {
    id: 'svc-google',
    canonicalId: 'google-workspace',
    name: 'Google Workspace',
  },
  { id: 'svc-github', canonicalId: 'github', name: 'GitHub' },
  { id: 'svc-slack', canonicalId: 'slack', name: 'Slack' },
  { id: 'svc-jira', canonicalId: 'jira-cloud', name: 'Jira Cloud' },
  {
    id: 'svc-wiki',
    canonicalId: 'internal-wiki',
    name: 'Internal Wiki',
    scopeless: true,
  },
];

export const capabilityGroups: CapabilityGroup[] = [
  {
    id: 'grp-calendar',
    canonicalId: 'google-calendar',
    name: 'Google Calendar',
    description: 'Calendar access for scheduling assistants',
    updatedAt: '2026-12-09T14:12:00Z',
    capabilities: [
      {
        id: 'cap-cal-view',
        canonicalId: 'google-calendar-view',
        name: 'View calendar events',
        description: "Read events on the user's calendars",
        readOnly: true,
        serviceScopes: [
          {
            serviceId: 'svc-google',
            scopes: ['https://www.googleapis.com/auth/calendar.readonly'],
          },
        ],
      },
      {
        id: 'cap-cal-manage',
        canonicalId: 'google-calendar-manage',
        name: 'Create and update events',
        description:
          'Create, move and cancel events, and respond to invitations',
        readOnly: false,
        serviceScopes: [
          {
            serviceId: 'svc-google',
            scopes: ['https://www.googleapis.com/auth/calendar.events'],
          },
        ],
      },
      {
        id: 'cap-cal-freebusy',
        canonicalId: 'google-calendar-freebusy',
        name: 'Check availability',
        description: 'See free/busy windows without event details',
        readOnly: true,
        serviceScopes: [
          {
            serviceId: 'svc-google',
            scopes: ['https://www.googleapis.com/auth/calendar.freebusy'],
          },
        ],
      },
    ],
  },
  {
    id: 'grp-github',
    canonicalId: 'github',
    name: 'GitHub',
    description: 'Source code, issues and pull requests',
    updatedAt: '2026-12-10T08:40:00Z',
    capabilities: [
      {
        id: 'cap-gh-read',
        canonicalId: 'github-repo-read',
        name: 'Read repositories',
        description: 'Read code, commits and repository metadata',
        readOnly: true,
        serviceScopes: [
          { serviceId: 'svc-github', scopes: ['repo:read', 'read:org'] },
        ],
      },
      {
        id: 'cap-gh-review',
        canonicalId: 'github-pr-review',
        name: 'Review pull requests',
        description: 'Comment on and approve pull requests',
        readOnly: false,
        serviceScopes: [
          {
            serviceId: 'svc-github',
            scopes: ['repo:read', 'pull_requests:write'],
          },
        ],
      },
      {
        id: 'cap-gh-issues',
        canonicalId: 'github-issues-triage',
        name: 'Triage issues',
        description: 'Label, assign and link issues to Jira tickets',
        readOnly: false,
        serviceScopes: [
          { serviceId: 'svc-github', scopes: ['issues:write'] },
          { serviceId: 'svc-jira', scopes: ['read:jira-work'] },
        ],
      },
    ],
  },
  {
    id: 'grp-slack',
    canonicalId: 'slack',
    name: 'Slack',
    description: 'Team messaging',
    updatedAt: '2026-12-02T17:05:00Z',
    capabilities: [
      {
        id: 'cap-slack-read',
        canonicalId: 'slack-channels-read',
        name: 'Read channels',
        description: 'Read messages in public channels the user belongs to',
        readOnly: true,
        serviceScopes: [
          {
            serviceId: 'svc-slack',
            scopes: ['channels:history', 'channels:read'],
          },
        ],
      },
      {
        id: 'cap-slack-post',
        canonicalId: 'slack-post-message',
        name: 'Post messages',
        description: 'Post messages as the user',
        readOnly: false,
        serviceScopes: [{ serviceId: 'svc-slack', scopes: ['chat:write'] }],
      },
    ],
  },
  {
    id: 'grp-wiki',
    canonicalId: null,
    name: 'Internal Wiki',
    description: 'Company knowledge base (scope-less service)',
    updatedAt: '2026-11-28T10:00:00Z',
    capabilities: [
      {
        id: 'cap-wiki-search',
        canonicalId: 'wiki-search',
        name: 'Search the wiki',
        description: 'Full-text search over wiki pages',
        readOnly: true,
        serviceScopes: [{ serviceId: 'svc-wiki', scopes: [] }],
      },
    ],
  },
];

export const permissionSets: PermissionSet[] = [
  {
    id: 'ps-calendar',
    canonicalId: 'calendar-assistant',
    name: 'Calendar Assistant',
    description:
      'Lets a scheduling agent read your calendar and propose or book meetings.',
    labels: { team: 'productivity', tier: 'standard' },
    updatedAt: '2026-12-10T11:24:00Z',
    capabilities: [
      { capabilityId: 'cap-cal-view', requirementType: 'mandatory' },
      { capabilityId: 'cap-cal-freebusy', requirementType: 'mandatory' },
      { capabilityId: 'cap-cal-manage', requirementType: 'optional' },
      { capabilityId: 'cap-slack-post', requirementType: 'optional' },
    ],
  },
  {
    id: 'ps-review',
    canonicalId: 'code-reviewer',
    name: 'Code Reviewer',
    description: 'Review pull requests and triage incoming issues.',
    labels: { team: 'platform' },
    updatedAt: '2026-12-08T09:02:00Z',
    capabilities: [
      { capabilityId: 'cap-gh-read', requirementType: 'mandatory' },
      { capabilityId: 'cap-gh-review', requirementType: 'mandatory' },
      { capabilityId: 'cap-gh-issues', requirementType: 'optional' },
    ],
  },
  {
    id: 'ps-comms',
    canonicalId: 'team-comms',
    name: 'Team Comms',
    description: 'Read team channels and post summaries.',
    labels: {},
    updatedAt: '2026-12-01T16:45:00Z',
    capabilities: [
      { capabilityId: 'cap-slack-read', requirementType: 'mandatory' },
      { capabilityId: 'cap-slack-post', requirementType: 'optional' },
    ],
  },
  {
    id: 'ps-research',
    canonicalId: null,
    name: 'Research Helper',
    description: 'Search internal documentation.',
    labels: { tier: 'pilot' },
    updatedAt: '2026-11-29T13:30:00Z',
    capabilities: [
      { capabilityId: 'cap-wiki-search', requirementType: 'mandatory' },
    ],
  },
];

export const agents: AgentRef[] = [
  {
    id: 'ag-1',
    name: 'Meeting Scheduler',
    permissionSetIds: ['ps-calendar', 'ps-comms'],
  },
  {
    id: 'ag-2',
    name: 'Executive Assistant',
    permissionSetIds: ['ps-calendar'],
    entryCapabilities: { 'ps-calendar': ['cap-cal-view', 'cap-cal-freebusy'] },
  },
  { id: 'ag-3', name: 'PR Copilot', permissionSetIds: ['ps-review'] },
  { id: 'ag-4', name: 'Standup Bot', permissionSetIds: ['ps-comms'] },
];

const capabilityIndex = new Map<
  string,
  { capability: Capability; group: CapabilityGroup }
>();
for (const group of capabilityGroups) {
  for (const capability of group.capabilities) {
    capabilityIndex.set(capability.id, { capability, group });
  }
}

export function findCapability(id: string) {
  return capabilityIndex.get(id);
}

export function findService(id: string) {
  return services.find((s) => s.id === id);
}

export function permissionSetsUsing(capabilityId: string) {
  return permissionSets.filter((ps) =>
    ps.capabilities.some((e) => e.capabilityId === capabilityId),
  );
}

export function agentsDeclaring(permissionSetId: string) {
  return agents.filter((a) => a.permissionSetIds.includes(permissionSetId));
}

export function effectiveScopes(entries: CapabilityEntry[]) {
  const byService = new Map<
    string,
    { scopes: Set<string>; mandatory: boolean }
  >();
  for (const entry of entries) {
    const found = findCapability(entry.capabilityId);
    if (!found) continue;
    for (const ss of found.capability.serviceScopes) {
      const current = byService.get(ss.serviceId) ?? {
        scopes: new Set<string>(),
        mandatory: false,
      };
      ss.scopes.forEach((s) => current.scopes.add(s));
      current.mandatory ||= entry.requirementType === 'mandatory';
      byService.set(ss.serviceId, current);
    }
  }
  return [...byService.entries()].map(([serviceId, v]) => ({
    serviceId,
    scopes: [...v.scopes].sort(),
    mandatory: v.mandatory,
  }));
}

export function formatDate(iso: string) {
  return new Date(iso).toLocaleDateString('en-GB', {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  });
}
