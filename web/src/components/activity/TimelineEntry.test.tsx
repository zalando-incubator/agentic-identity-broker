import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { ActivityEntry } from '../../types/activity';
import { TimelineEntry } from './TimelineEntry';

const UUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i;

const reference = (type: string, display_name: string) => ({
  type,
  id: '550e8400-e29b-41d4-a716-446655440000',
  display_name,
});

const renderEntry = (attributes: ActivityEntry['attributes']) => {
  render(
    <ol>
      <TimelineEntry
        entry={{
          id: '01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f',
          event: 'consent.grant.revoked',
          occurred_at: '2026-12-02T10:15:00.123456Z',
          attributes,
        }}
      />
    </ol>,
  );
  return screen.getByRole('listitem');
};

const groupsOf = (item: HTMLElement) =>
  within(item)
    .queryAllByRole('term')
    .map((term) => [term.textContent, term.nextElementSibling?.textContent]);

describe('TimelineEntry', () => {
  it('is a list item with the title, the time, and the names', () => {
    const item = renderEntry({
      references: [
        reference('service', 'GitHub Production'),
        reference('agent', 'Document Processor'),
        reference('agent', 'Data Analysis Assistant'),
      ],
    });

    expect(item).toHaveAttribute('data-testid', 'activity-entry');
    expect(item).toHaveAttribute('tabindex', '-1');
    expect(within(item).getByText('Consent grant revoked')).toBeInTheDocument();
    expect(within(item).queryByRole('heading')).not.toBeInTheDocument();

    const time = item.querySelector('time');
    expect(time).toHaveAttribute('datetime', '2026-12-02T10:15:00.123456Z');
    expect(time?.textContent).toContain('2026');

    expect(item.querySelectorAll('dl')).toHaveLength(1);
    expect(groupsOf(item)).toEqual([
      ['Agents', 'Data Analysis Assistant, Document Processor'],
      ['Service', 'GitHub Production'],
    ]);
  });

  it('has a title and a time only without references', () => {
    const item = renderEntry({});
    const time = item.querySelector('time')?.textContent;
    expect(time).toBeTruthy();
    expect(item.textContent).toBe(`Consent grant revoked${time}`);
    expect(item.querySelector('dl')).toBeNull();
  });

  it('shows markup characters in a name as text', () => {
    const name = '<img src=x onerror=alert(1)>Analyst';
    const item = renderEntry({ references: [reference('agent', name)] });
    expect(groupsOf(item)).toEqual([['Agent', name]]);
    expect(item.querySelector('img')).toBeNull();
  });

  it('shows no identifier and has no control', () => {
    const item = renderEntry({
      agent_id: '550e8400-e29b-41d4-a716-446655440000',
      grant_id: '990e8400-e29b-41d4-a716-446655440020',
      references: [reference('agent', 'Data Analysis Assistant')],
    });
    expect(groupsOf(item)).toHaveLength(1);
    expect(item.outerHTML).not.toMatch(UUID);
    expect(item.querySelectorAll('a, button, input, [role="button"]')).toHaveLength(0);
  });
});
