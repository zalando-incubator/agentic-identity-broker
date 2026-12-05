import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Switch } from './Switch';

describe('Switch', () => {
  it.each([
    ['primary', true, 'bg-trust-deep'],
    ['primary', false, 'bg-neutral-300'],
    ['success', true, 'bg-success-primary'],
    ['success', false, 'bg-neutral-300'],
  ] as const)(
    'gives a %s track checked=%s the %s background',
    (variant, checked, background) => {
      render(
        <Switch
          checked={checked}
          onChange={() => {}}
          label="Read-only mode"
          variant={variant}
        />,
      );
      const control = screen.getByRole('switch', { name: 'Read-only mode' });
      expect(control).toHaveAttribute('aria-checked', String(checked));
      expect(control).toHaveClass(background);
    },
  );
});
