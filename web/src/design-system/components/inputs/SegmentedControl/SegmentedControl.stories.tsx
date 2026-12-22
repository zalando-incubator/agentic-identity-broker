/**
 * SegmentedControl Component Stories
 */

import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { SegmentedControl } from './SegmentedControl';
import { Badge } from '../../primitives/Badge';

const presets = [
  { value: 'read-only', label: 'Read-only' },
  { value: 'full', label: 'Full' },
];

const meta = {
  title: 'Design System/Inputs/SegmentedControl',
  component: SegmentedControl,
  parameters: {
    layout: 'centered',
    docs: {
      description: {
        component: [
          'Single choice among two to four short, equal options, shown side by side. Use it for a mode or preset that applies at once.',
          'Use `Tabs` to switch views, `Radio` in a fieldset for long labels or descriptions, and `Switch` for one on/off setting.',
          '',
          '**Semantics**: `role="radiogroup"` named by `aria-label` or `aria-labelledby`, one `role="radio"` per option with `aria-checked`.',
          '**Keyboard**: one tab stop on the selected option, or on the first enabled option when none is selected. Arrow keys move focus and select, wrapping at the ends; Home and End jump to the ends. Disabled options are skipped.',
          '**No selection**: `value={null}` checks no option. Pair it with a visible `Badge` (for example "Custom") when the state matches no option.',
          '**Variants**: `size` `sm` or `md`; `disabled` dims the group and sets `aria-disabled`.',
          '**Tokens**: container `bg-neutral-100` and `border-neutral-300`; selected `bg-white`, `text-trust-deep` and a `ring-trust` outline (3:1 against the container); unselected `text-neutral-700`; focus `ring-trust` at 2px offset. Colour changes use 150ms and stop under reduced motion.',
        ].join('\n\n'),
      },
    },
  },
  tags: ['autodocs'],
  args: {
    'aria-label': 'Preset for Google Workspace',
    options: presets,
    value: 'full',
    onChange: () => {},
  },
} satisfies Meta<typeof SegmentedControl>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {
  render: (args) => {
    const [value, setValue] = useState<string | null>('full');
    return <SegmentedControl {...args} value={value} onChange={setValue} />;
  },
};

export const Sizes: Story = {
  render: (args) => {
    const [small, setSmall] = useState<string | null>('read-only');
    const [medium, setMedium] = useState<string | null>('full');
    return (
      <div className="space-y-4">
        <SegmentedControl {...args} aria-label="Small preset" size="sm" value={small} onChange={setSmall} />
        <SegmentedControl {...args} aria-label="Medium preset" size="md" value={medium} onChange={setMedium} />
      </div>
    );
  },
};

export const NoMatchingOption: Story = {
  render: (args) => (
    <div className="flex items-center gap-3">
      <SegmentedControl {...args} value={null} />
      <Badge variant="warning" size="sm" shape="rounded">
        Custom
      </Badge>
    </div>
  ),
};

export const Disabled: Story = {
  args: { disabled: true },
};

export const DisabledOption: Story = {
  render: (args) => {
    const [value, setValue] = useState<string | null>('day');
    return (
      <SegmentedControl
        {...args}
        aria-label="Period"
        options={[
          { value: 'day', label: 'Day' },
          { value: 'week', label: 'Week' },
          { value: 'month', label: 'Month', disabled: true },
        ]}
        value={value}
        onChange={setValue}
      />
    );
  },
};
