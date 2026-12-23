import { render, screen } from '@testing-library/react';
import { describe, it, expect } from 'vitest';
import { CIMDConsentSummary } from './CIMDConsentSummary';

describe('CIMDConsentSummary', () => {
  const baseProps = {
    domain: 'agent.example.com',
    agentName: 'My Agent',
    accessTarget: 'GitHub',
  };

  it('renders domain as the primary identifier', () => {
    render(<CIMDConsentSummary {...baseProps} />);
    expect(screen.getByText('agent.example.com')).toBeInTheDocument();
  });

  it('renders client name and access target in the secondary sentence', () => {
    render(<CIMDConsentSummary {...baseProps} />);
    expect(screen.getByText(/My Agent/)).toBeInTheDocument();
    expect(screen.getByText(/GitHub/)).toBeInTheDocument();
    expect(screen.getByText(/wants to access/)).toBeInTheDocument();
  });

  it('renders only non-artwork information even with legacy and client logo inputs', () => {
    const legacyProps = {
      agentLogoUrl: 'https://legacy.example.com/logo.png',
      logo_uri: 'https://client.example.com/logo.png',
    };
    const { container } = render(<CIMDConsentSummary {...baseProps} {...legacyProps} />);

    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByText('agent.example.com')).toBeVisible();
    expect(screen.getByText('My Agent')).toBeVisible();
    expect(screen.getByText('GitHub')).toBeVisible();
    expect(screen.getByText(/wants to access/)).toBeVisible();
  });

  it('renders without logo when agentLogoUrl is not provided', () => {
    render(<CIMDConsentSummary {...baseProps} />);
    expect(screen.queryByRole('img')).toBeNull();
  });
});
