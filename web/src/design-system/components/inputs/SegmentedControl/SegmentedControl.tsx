/**
 * SegmentedControl Component
 *
 * A compact single-choice control: a row of segments that behaves as a radio group.
 * Follows the "Refined Trust Architecture" design system.
 *
 * Accessibility (WAI-ARIA radio group pattern):
 * - `role="radiogroup"` named by `aria-label` or `aria-labelledby`; each segment is `role="radio"`
 * - Roving focus: one tab stop, on the selected segment or, with no selection, the first enabled one
 * - Arrow keys move focus and select, wrapping at the ends; Home and End jump to the ends
 * - `value={null}` leaves every segment unchecked, for a state that matches no option
 * - Disabled segments are skipped; a disabled control is announced with `aria-disabled`
 */

import React, { useRef } from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@design-system/utils';

const segmentedControlVariants = cva(
  'inline-flex items-center rounded-lg border border-neutral-300 bg-neutral-100 p-1',
  {
    variants: {
      size: {
        sm: 'gap-0.5',
        md: 'gap-1',
      },
      disabled: {
        true: 'opacity-50',
        false: '',
      },
    },
    defaultVariants: {
      size: 'md',
      disabled: false,
    },
  },
);

const segmentVariants = cva(
  'rounded-md font-medium transition-colors duration-150 motion-reduce:transition-none focus:outline-none focus-visible:ring-2 focus-visible:ring-trust focus-visible:ring-offset-2 disabled:cursor-not-allowed',
  {
    variants: {
      size: {
        sm: 'px-3 py-1 text-xs',
        md: 'px-4 py-1.5 text-sm',
      },
      selected: {
        true: 'bg-white font-semibold text-trust-deep shadow-sm ring-1 ring-trust',
        false: 'text-neutral-700 hover:text-trust-deep',
      },
    },
    defaultVariants: {
      size: 'md',
      selected: false,
    },
  },
);

export interface SegmentedControlOption<T extends string = string> {
  value: T;
  label: string;
  disabled?: boolean;
}

export interface SegmentedControlProps<T extends string = string>
  extends VariantProps<typeof segmentedControlVariants> {
  options: SegmentedControlOption<T>[];
  /** The selected value, or null when no option matches the current state */
  value: T | null;
  onChange: (value: T) => void;
  'aria-label'?: string;
  'aria-labelledby'?: string;
  'aria-describedby'?: string;
  disabled?: boolean;
  className?: string;
}

/**
 * @example
 * ```tsx
 * <SegmentedControl
 *   aria-label="Preset for Google Workspace"
 *   options={[{ value: 'read-only', label: 'Read-only' }, { value: 'full', label: 'Full' }]}
 *   value={preset}
 *   onChange={setPreset}
 * />
 * ```
 */
export function SegmentedControl<T extends string = string>({
  options,
  value,
  onChange,
  size = 'md',
  disabled = false,
  className,
  ...aria
}: SegmentedControlProps<T>) {
  const segments = useRef<Array<HTMLButtonElement | null>>([]);
  const enabled = options
    .map((option, index) => ({ option, index }))
    .filter(({ option }) => !disabled && !option.disabled);
  const selectedIndex = options.findIndex((option) => option.value === value);
  const tabStop =
    selectedIndex >= 0 && enabled.some(({ index }) => index === selectedIndex)
      ? selectedIndex
      : (enabled[0]?.index ?? -1);

  const select = (index: number) => {
    segments.current[index]?.focus();
    if (options[index].value !== value) onChange(options[index].value);
  };

  const handleKeyDown = (event: React.KeyboardEvent, index: number) => {
    if (enabled.length === 0) return;
    const position = enabled.findIndex((entry) => entry.index === index);
    let target: number;
    switch (event.key) {
      case 'ArrowRight':
      case 'ArrowDown':
        target = enabled[(position + 1) % enabled.length].index;
        break;
      case 'ArrowLeft':
      case 'ArrowUp':
        target = enabled[(position - 1 + enabled.length) % enabled.length].index;
        break;
      case 'Home':
        target = enabled[0].index;
        break;
      case 'End':
        target = enabled[enabled.length - 1].index;
        break;
      default:
        return;
    }
    event.preventDefault();
    select(target);
  };

  return (
    <div
      role="radiogroup"
      aria-disabled={disabled || undefined}
      className={cn(segmentedControlVariants({ size, disabled }), className)}
      {...aria}
    >
      {options.map((option, index) => {
        const isSelected = index === selectedIndex;
        return (
          <button
            key={option.value}
            ref={(element) => {
              segments.current[index] = element;
            }}
            type="button"
            role="radio"
            aria-checked={isSelected}
            tabIndex={index === tabStop ? 0 : -1}
            disabled={disabled || option.disabled}
            onClick={() => select(index)}
            onKeyDown={(event) => handleKeyDown(event, index)}
            className={segmentVariants({ size, selected: isSelected })}
          >
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

export default SegmentedControl;
