import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActivityEntry } from '../../types/activity';
import { toGenericTimelineEntry } from './presentation';

const RealDateTimeFormat = Intl.DateTimeFormat;

const entry = (overrides: Partial<ActivityEntry> = {}): ActivityEntry => ({
  id: '01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f',
  event: 'consent.grant.revoked',
  occurred_at: '2026-12-02T10:15:00.123456Z',
  attributes: {},
  ...overrides,
});

const reference = (type: string, display_name: unknown) => ({
  type,
  id: '550e8400-e29b-41d4-a716-446655440000',
  display_name,
});

const groupsOf = (attributes: unknown) =>
  toGenericTimelineEntry(entry({ attributes: attributes as ActivityEntry['attributes'] })).groups;

describe('toGenericTimelineEntry', () => {
  it('keeps the id and the exact instant', () => {
    expect(toGenericTimelineEntry(entry())).toMatchObject({
      id: '01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f',
      instant: '2026-12-02T10:15:00.123456Z',
    });
  });

  it.each([
    ['consent.grant.revoked', 'Consent grant revoked'],
    ['agent.service_account.linked', 'Agent service account linked'],
    ['session.expired', 'Session expired'],
    ['unknown', 'Unknown'],
    ['a__b..c', 'A  b  c'],
    ['consent.MFA.required', 'Consent MFA required'],
  ])('gives the event %s the title "%s"', (event, title) => {
    expect(toGenericTimelineEntry(entry({ event })).title).toBe(title);
  });

  describe('time', () => {
    beforeEach(() => {
      vi.spyOn(Intl, 'DateTimeFormat').mockImplementation(function (locales, options) {
        return new RealDateTimeFormat(locales ?? 'en-US', { timeZone: 'UTC', ...options });
      } as typeof Intl.DateTimeFormat);
    });

    afterEach(() => {
      vi.restoreAllMocks();
    });

    it.each([
      ['2026-12-02T10:15:00.123456Z', /^Dec 2, 2026, 10:15\sAM$/],
      ['2026-12-02T23:59:59.999999Z', /^Dec 2, 2026, 11:59\sPM$/],
      ['2026-01-01T00:00:00Z', /^Jan 1, 2026, 12:00\sAM$/],
    ])('shows %s to the minute in the locale of the browser', (occurred_at, expected) => {
      const { time } = toGenericTimelineEntry(entry({ occurred_at }));
      expect(time).toMatch(expected);
      expect(time).toBe(
        new RealDateTimeFormat('en-US', {
          dateStyle: 'medium',
          timeStyle: 'short',
          timeZone: 'UTC',
        }).format(new Date(occurred_at)),
      );
      expect(vi.mocked(Intl.DateTimeFormat).mock.calls[0][0]).toBeUndefined();
    });
  });

  describe('groups', () => {
    it('has the order agent, permission set, service', () => {
      expect(
        groupsOf({
          references: [
            reference('service', 'GitHub Production'),
            reference('permission_set', 'GitHub Read Access'),
            reference('agent', 'Data Analysis Assistant'),
          ],
        }),
      ).toEqual([
        { label: 'Agent', names: ['Data Analysis Assistant'] },
        { label: 'Permission set', names: ['GitHub Read Access'] },
        { label: 'Service', names: ['GitHub Production'] },
      ]);
    });

    it('uses the plural and alphabetical order for more than one name', () => {
      expect(
        groupsOf({
          references: [
            reference('agent', 'document processor'),
            reference('agent', 'Écriture'),
            reference('agent', 'Data Analysis Assistant'),
            reference('agent', 'Zebra'),
            reference('permission_set', 'Write'),
            reference('permission_set', 'Read'),
            reference('service', 'Jira'),
            reference('service', 'GitHub'),
          ],
        }),
      ).toEqual([
        {
          label: 'Agents',
          names: ['Data Analysis Assistant', 'document processor', 'Écriture', 'Zebra'],
        },
        { label: 'Permission sets', names: ['Read', 'Write'] },
        { label: 'Services', names: ['GitHub', 'Jira'] },
      ]);
    });

    it('does not change the response', () => {
      const references = [reference('agent', 'B'), reference('agent', 'A')];
      groupsOf({ references });
      expect(references.map((item) => item.display_name)).toEqual(['B', 'A']);
    });

    it.each([
      ['an unknown type', reference('team', 'Finance')],
      ['a type of the prototype', reference('constructor', 'Finance')],
      ['an absent name', { type: 'agent', id: 'x' }],
      ['an empty name', reference('agent', '')],
      ['a name that is not text', reference('agent', 42)],
      ['null', null],
      ['text', 'agent'],
    ])('ignores a reference with %s', (_name, ignored) => {
      expect(groupsOf({ references: [ignored, reference('agent', 'Kept')] })).toEqual([
        { label: 'Agent', names: ['Kept'] },
      ]);
      expect(groupsOf({ references: [ignored] })).toEqual([]);
    });

    it.each([
      ['no attributes', undefined],
      ['null attributes', null],
      ['no references', {}],
      ['null references', { references: null }],
      ['references that are not a list', { references: { type: 'agent', display_name: 'A' } }],
      ['an empty list', { references: [] }],
      [
        'other attributes only',
        { agent_id: '550e8400-e29b-41d4-a716-446655440000', granted_permission_sets: [{}] },
      ],
    ])('is empty for %s', (_name, attributes) => {
      expect(groupsOf(attributes)).toEqual([]);
    });
  });
});
