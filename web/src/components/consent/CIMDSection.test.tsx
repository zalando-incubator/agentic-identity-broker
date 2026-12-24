import { render, screen } from '@testing-library/react';
import { describe, it, expect } from 'vitest';
import { CIMDSection } from './CIMDSection';
import type { CIMDMetadata, ThirdpartyService } from '../../types/consent';

const baseMeta: CIMDMetadata = {
  client_id_url: 'https://agent.example.com/cimd.json',
  redirect_uri: 'https://agent.example.com/callback',
  verified_domain: 'agent.example.com',
  requested_scopes: ['read:email'],
};

const matchingService: ThirdpartyService = {
  kind: 'scoped',
  serviceId: 'svc-1',
  displayName: 'GitHub',
  scopes: [{ value: 'read:email', description: 'Read email' }],
};

describe('CIMDSection', () => {
  it('keeps domain, Agent name, service target and details without legacy or client artwork', () => {
    const legacyProps = { agentLogoUrl: 'https://legacy.example.com/logo.png' };
    const meta = { ...baseMeta, logo_uri: 'https://client.example.com/logo.png' };
    const { container } = render(
      <CIMDSection
        {...legacyProps}
        cimdMeta={meta}
        agentDisplayName="My Agent"
        services={[matchingService]}
      />,
    );

    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('agent.example.com')).toBeVisible();
    expect(screen.getByText('My Agent')).toBeVisible();
    expect(screen.getByText('GitHub')).toBeVisible();
    expect(screen.getByText(/wants to access/)).toBeVisible();
    expect(screen.getByRole('button', { name: /Advanced Details/i })).toBeVisible();
  });

  it('renders summary and advanced details without localhost warning when redirect_uri is not localhost', () => {
    render(
      <CIMDSection
        cimdMeta={baseMeta}
        agentDisplayName="My Agent"
        services={[]}
      />,
    );

    expect(screen.getByText('agent.example.com')).toBeInTheDocument();
    expect(screen.getByText(/Advanced Details/i)).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('renders summary, localhost warning, and advanced details when redirect_uri is localhost', () => {
    const meta = { ...baseMeta, redirect_uri: 'http://localhost:3000/callback' };

    render(
      <CIMDSection
        cimdMeta={meta}
        agentDisplayName="My Agent"
        services={[]}
      />,
    );

    expect(screen.getByText('agent.example.com')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toBeInTheDocument();
    expect(screen.getByText(/Advanced Details/i)).toBeInTheDocument();
  });

  it('derives accessTarget from a service whose scope matches requested_scopes', () => {
    render(
      <CIMDSection
        cimdMeta={baseMeta}
        agentDisplayName="My Agent"
        services={[matchingService]}
      />,
    );

    expect(screen.getByText(/GitHub/)).toBeInTheDocument();
    expect(screen.getByText(/wants to access/)).toBeInTheDocument();
  });
});
