import { useMemo, useState, type ReactNode } from 'react';
import { cn } from '@design-system/utils';

export interface SvgIconProps {
  iconSvg?: string | null;
  fallback?: ReactNode;
  className?: string;
}

function SvgIconImage({
  iconSvg,
  fallback,
  className,
}: SvgIconProps & { iconSvg: string }) {
  const [status, setStatus] = useState<'loading' | 'loaded' | 'error'>('loading');
  const source = useMemo(
    () => `data:image/svg+xml;charset=utf-8,${encodeURIComponent(iconSvg)}`,
    [iconSvg],
  );

  if (status === 'error') return fallback;

  return (
    <span
      aria-hidden="true"
      className={cn('relative inline-flex h-8 w-8 flex-shrink-0', className)}
    >
      {status === 'loading' && fallback}
      <img
        src={source}
        alt=""
        hidden={status !== 'loaded'}
        className="absolute inset-0 h-full w-full object-contain"
        onLoad={() => setStatus('loaded')}
        onError={() => setStatus('error')}
      />
    </span>
  );
}

export function SvgIcon({ iconSvg, fallback = null, className }: SvgIconProps) {
  if (iconSvg == null) return fallback;

  return (
    <SvgIconImage
      key={iconSvg}
      iconSvg={iconSvg}
      fallback={fallback}
      className={className}
    />
  );
}
