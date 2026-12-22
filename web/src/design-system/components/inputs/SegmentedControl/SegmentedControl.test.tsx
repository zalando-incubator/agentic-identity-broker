import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { SegmentedControl } from './SegmentedControl';

const options = [
  { value: 'read-only', label: 'Read-only' },
  { value: 'full', label: 'Full' },
];

function Controlled({ initial = 'full' as string | null, onChange = vi.fn() }) {
  const [value, setValue] = useState<string | null>(initial);
  return (
    <SegmentedControl
      aria-label="Preset for Google Workspace"
      options={options}
      value={value}
      onChange={(next) => {
        setValue(next);
        onChange(next);
      }}
    />
  );
}

describe('SegmentedControl', () => {
  it('renders a named radiogroup with one radio per option', () => {
    render(<Controlled />);
    const group = screen.getByRole('radiogroup', { name: 'Preset for Google Workspace' });
    expect(group).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Full' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('radio', { name: 'Read-only' })).toHaveAttribute('aria-checked', 'false');
  });

  it('keeps one tab stop on the selected option', () => {
    render(<Controlled />);
    expect(screen.getByRole('radio', { name: 'Full' })).toHaveAttribute('tabindex', '0');
    expect(screen.getByRole('radio', { name: 'Read-only' })).toHaveAttribute('tabindex', '-1');
  });

  it('puts the tab stop on the first option when nothing is selected', () => {
    render(<Controlled initial={null} />);
    expect(screen.getByRole('radio', { name: 'Read-only' })).toHaveAttribute('tabindex', '0');
    expect(screen.getByRole('radio', { name: 'Full' })).toHaveAttribute('tabindex', '-1');
    expect(screen.queryAllByRole('radio', { checked: true })).toHaveLength(0);
  });

  it('selects on click', () => {
    const onChange = vi.fn();
    render(<Controlled onChange={onChange} />);
    fireEvent.click(screen.getByRole('radio', { name: 'Read-only' }));
    expect(onChange).toHaveBeenCalledWith('read-only');
    expect(screen.getByRole('radio', { name: 'Read-only' })).toHaveAttribute('aria-checked', 'true');
  });

  it.each([
    ['ArrowLeft', 'Read-only'],
    ['ArrowUp', 'Read-only'],
    ['ArrowRight', 'Read-only'],
    ['Home', 'Read-only'],
    ['End', 'Full'],
  ])('moves focus and selection with %s, wrapping at the ends', (key, expected) => {
    const onChange = vi.fn();
    render(<Controlled onChange={onChange} />);
    const full = screen.getByRole('radio', { name: 'Full' });
    full.focus();
    fireEvent.keyDown(full, { key });
    const target = screen.getByRole('radio', { name: expected });
    expect(target).toHaveFocus();
    expect(target).toHaveAttribute('aria-checked', 'true');
    expect(target).toHaveAttribute('tabindex', '0');
    if (expected === 'Full') {
      expect(onChange).not.toHaveBeenCalled();
    } else {
      expect(onChange).toHaveBeenCalledWith('read-only');
    }
  });

  it('does not select or focus a disabled control', () => {
    const onChange = vi.fn();
    render(
      <SegmentedControl
        aria-label="Preset"
        options={options}
        value="full"
        onChange={onChange}
        disabled
      />,
    );
    const radios = screen.getAllByRole('radio');
    radios.forEach((radio) => expect(radio).toBeDisabled());
    fireEvent.click(radios[0]);
    fireEvent.keyDown(radios[1], { key: 'ArrowLeft' });
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.getByRole('radiogroup')).toHaveAttribute('aria-disabled', 'true');
  });

  it('skips a disabled option with arrow keys', () => {
    const onChange = vi.fn();
    render(
      <SegmentedControl
        aria-label="Preset"
        options={[...options, { value: 'custom', label: 'Custom', disabled: true }]}
        value="full"
        onChange={onChange}
      />,
    );
    const full = screen.getByRole('radio', { name: 'Full' });
    full.focus();
    fireEvent.keyDown(full, { key: 'ArrowRight' });
    expect(onChange).toHaveBeenCalledWith('read-only');
    expect(screen.getByRole('radio', { name: 'Read-only' })).toHaveFocus();
  });
});
