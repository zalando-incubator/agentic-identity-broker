import React from 'react';
import { NavLink } from 'react-router-dom';
import { Avatar } from '@design-system/components/primitives/Avatar';
import {
  Breadcrumb,
  type BreadcrumbItem,
} from '@design-system/components/navigation/Breadcrumb';
import { cn } from '@design-system/utils';
import {
  BotIcon,
  KeyIcon,
  LayersIcon,
  PuzzleIcon,
  ServerIcon,
  ShieldIcon,
} from './icons';

interface NavEntry {
  label: string;
  to: string;
  icon: React.ReactNode;
  disabled?: boolean;
}

const sections: { title: string; entries: NavEntry[] }[] = [
  {
    title: 'Registry',
    entries: [
      { label: 'Agents', to: '/agents', icon: <BotIcon />, disabled: true },
      {
        label: 'Services',
        to: '/services',
        icon: <ServerIcon />,
        disabled: true,
      },
      {
        label: 'Service Accounts',
        to: '/service-accounts',
        icon: <KeyIcon />,
        disabled: true,
      },
    ],
  },
  {
    title: 'Access model',
    entries: [
      { label: 'Capabilities', to: '/capability-groups', icon: <PuzzleIcon /> },
      {
        label: 'Permission Sets',
        to: '/permission-sets',
        icon: <LayersIcon />,
      },
    ],
  },
];

function Sidebar() {
  return (
    <aside className="w-64 shrink-0 bg-trust-deep text-white">
      <div className="sticky top-0 h-screen flex flex-col">
        <div className="flex items-center gap-3 px-6 h-20 border-b border-white/10">
          <div className="w-9 h-9 rounded-lg bg-white/10 flex items-center justify-center">
            <ShieldIcon className="w-5 h-5 text-white" />
          </div>
          <div>
            <div className="text-sm font-bold leading-tight text-white">
              Admin Console
            </div>
            <div className="text-xs text-white/70">Agentic Identity Broker</div>
          </div>
        </div>
        <nav aria-label="Admin" className="flex-1 px-3 py-6 space-y-8">
          {sections.map((section) => (
            <div key={section.title}>
              <div className="px-3 mb-2 text-[11px] font-semibold uppercase tracking-wider text-white/60">
                {section.title}
              </div>
              <ul className="space-y-1">
                {section.entries.map((entry) => (
                  <li key={entry.to}>
                    {entry.disabled ? (
                      <span
                        className="flex items-center gap-3 px-3 py-2 rounded-md text-sm text-white/45 cursor-not-allowed"
                        aria-disabled="true"
                      >
                        {entry.icon}
                        {entry.label}
                      </span>
                    ) : (
                      <NavLink
                        to={entry.to}
                        className={({ isActive }) =>
                          cn(
                            'flex items-center gap-3 px-3 py-2 rounded-md text-sm font-medium transition-colors duration-150 focus:outline-none focus-visible:ring-2 focus-visible:ring-white',
                            isActive
                              ? 'bg-white text-trust-deep! shadow-sm'
                              : 'text-white/85! hover:bg-white/10 hover:text-white!',
                          )
                        }
                      >
                        {entry.icon}
                        {entry.label}
                      </NavLink>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>
        <div className="px-6 py-4 border-t border-white/10 flex items-center gap-3">
          <Avatar initials="O" size="sm" shape="circle" alt="Operator" />
          <div className="min-w-0">
            <div className="text-sm font-medium text-white truncate">
              operator@example.com
            </div>
            <div className="text-xs text-white/60">Admin API 4.0.0</div>
          </div>
        </div>
      </div>
    </aside>
  );
}

interface AdminShellProps {
  breadcrumbs: BreadcrumbItem[];
  title: string;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  children: React.ReactNode;
  footer?: React.ReactNode;
}

export function AdminShell({
  breadcrumbs,
  title,
  description,
  actions,
  children,
  footer,
}: AdminShellProps) {
  return (
    <div className="flex min-h-screen bg-gradient-to-br from-cream via-sand to-taupe/20">
      <Sidebar />
      <main className="flex-1 min-w-0 flex flex-col">
        <div className="px-10 pt-8 pb-6 border-b border-neutral-200 bg-white/60 backdrop-blur">
          <Breadcrumb items={breadcrumbs} size="sm" />
          <div className="mt-3 flex items-end justify-between gap-6">
            <div className="min-w-0">
              <h1 className="font-display text-3xl font-bold tracking-tight text-trust-deep!">
                {title}
              </h1>
              {description && (
                <div className="mt-1 text-sm text-neutral-600">
                  {description}
                </div>
              )}
            </div>
            {actions && (
              <div className="flex items-center gap-3 shrink-0">{actions}</div>
            )}
          </div>
        </div>
        <div className="px-10 py-8 flex-1">{children}</div>
        {footer && (
          <div className="sticky bottom-0 border-t border-neutral-200 bg-white/95 backdrop-blur px-10 py-4 flex items-center justify-between shadow-lg">
            {footer}
          </div>
        )}
      </main>
    </div>
  );
}
