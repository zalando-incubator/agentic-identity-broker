import React, { useId } from 'react';
import { Badge } from '@design-system/components/primitives/Badge';
import { cn } from '@design-system/utils';
import { findService, type RequirementType } from './mockData';
import { EyeIcon, LockIcon, PencilIcon } from './icons';

export function CanonicalId({
  value,
  className,
}: {
  value: string | null;
  className?: string;
}) {
  if (!value) {
    return (
      <span className={cn('text-xs italic text-neutral-500', className)}>
        no canonical ID
      </span>
    );
  }
  return (
    <code
      className={cn(
        'font-mono text-xs font-medium text-trust bg-trust-light/70 px-1.5 py-0.5 rounded',
        className,
      )}
    >
      {value}
    </code>
  );
}

export function ScopeChip({ scope }: { scope: string }) {
  const short = scope.replace('https://www.googleapis.com/auth/', '…/auth/');
  return (
    <span
      title={scope}
      className="inline-flex items-center font-mono text-[11px] text-neutral-700 bg-neutral-100 border border-neutral-200 rounded px-1.5 py-0.5"
    >
      {short}
    </span>
  );
}

export function ServiceTag({ serviceId }: { serviceId: string }) {
  const service = findService(serviceId);
  const initials = (service?.name ?? '?')
    .split(' ')
    .map((w) => w[0])
    .join('')
    .slice(0, 2);
  return (
    <span className="inline-flex items-center gap-1.5 text-sm font-medium text-trust-deep">
      <span className="w-5 h-5 rounded bg-trust text-white text-[10px] font-bold flex items-center justify-center">
        {initials}
      </span>
      {service?.name ?? serviceId}
    </span>
  );
}

export function AccessBadge({ readOnly }: { readOnly: boolean }) {
  return readOnly ? (
    <Badge
      variant="neutral"
      size="sm"
      shape="rounded"
      iconBefore={<EyeIcon />}
      className="bg-info-light text-info-dark border-info-light whitespace-nowrap shrink-0"
    >
      Read-only
    </Badge>
  ) : (
    <Badge
      variant="neutral"
      size="sm"
      shape="rounded"
      iconBefore={<PencilIcon />}
      className="bg-warning-light text-warning-dark border-warning-light whitespace-nowrap shrink-0"
    >
      Writes
    </Badge>
  );
}

export function RequirementBadge({ type }: { type: RequirementType }) {
  return type === 'mandatory' ? (
    <Badge variant="primary" size="sm" shape="rounded">
      Mandatory
    </Badge>
  ) : (
    <Badge
      variant="neutral"
      size="sm"
      shape="rounded"
      className="bg-neutral-100 text-neutral-700 border-neutral-300"
    >
      Optional
    </Badge>
  );
}

export function LockedHint({ children }: { children: React.ReactNode }) {
  return (
    <p className="mt-1.5 flex items-center gap-1.5 text-xs text-neutral-600">
      <LockIcon className="w-3.5 h-3.5" />
      {children}
    </p>
  );
}

interface SegmentedOption<T extends string> {
  value: T;
  label: string;
}

/**
 * Two-to-four option radio group rendered as a segmented control.
 * Candidate for promotion to the design system if the admin UI is adopted.
 */
export function SegmentedControl<T extends string>({
  label,
  value,
  options,
  onChange,
  disabledValues = [],
}: {
  label: string;
  value: T;
  options: SegmentedOption<T>[];
  onChange: (value: T) => void;
  disabledValues?: T[];
}) {
  const name = useId();
  return (
    <fieldset className="inline-flex rounded-md bg-neutral-100 p-0.5 border border-neutral-200">
      <legend className="sr-only">{label}</legend>
      {options.map((option) => {
        const checked = option.value === value;
        const disabled = disabledValues.includes(option.value);
        return (
          <label
            key={option.value}
            className={cn(
              'relative px-3 py-1 text-xs font-semibold rounded transition-colors duration-150 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-trust-hover',
              checked
                ? 'bg-white text-trust-deep shadow-sm'
                : 'text-neutral-600',
              disabled
                ? 'opacity-50 cursor-not-allowed'
                : 'cursor-pointer hover:text-trust-deep',
            )}
          >
            <input
              type="radio"
              name={name}
              value={option.value}
              checked={checked}
              disabled={disabled}
              onChange={() => onChange(option.value)}
              className="sr-only"
            />
            {option.label}
          </label>
        );
      })}
    </fieldset>
  );
}

export function SectionHeading({
  title,
  description,
  action,
}: {
  title: string;
  description?: string;
  action?: React.ReactNode;
}) {
  return (
    <div className="flex items-start justify-between gap-4">
      <div>
        <h2 className="font-display text-xl font-semibold text-trust-deep">
          {title}
        </h2>
        {description && (
          <p className="mt-0.5 text-sm text-neutral-600">{description}</p>
        )}
      </div>
      {action}
    </div>
  );
}
