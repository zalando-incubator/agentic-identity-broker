import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { ConsentApiService } from './consent';
import type { CreateOrUpdateGrantRequest, UserGrant } from '../../types/consent';
import { apiCache } from './cache';

vi.mock('./client', () => ({
  apiClient: {
    get: vi.fn(),
    post: vi.fn(),
    delete: vi.fn(),
  },
}));

vi.mock('./cache', () => ({
  apiCache: {
    get: vi.fn().mockReturnValue(null),
    set: vi.fn(),
    invalidate: vi.fn(),
    invalidatePattern: vi.fn(),
  },
}));

import { apiClient } from './client';

const mockGrant: UserGrant = {
  id: 'grant-1',
  agent_id: 'agent-1',
  principal: 'user@example.com',
  delegated_oauth2_tokens: [{ thirdparty_oauth2_service_id: 'svc-1', scopes: ['read'] }],
  valid_until: null,
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-01T00:00:00Z',
};

const request: CreateOrUpdateGrantRequest = {
  delegated_oauth2_tokens: [{ thirdparty_oauth2_service_id: 'svc-1', scopes: ['read'] }],
};

describe('ConsentApiService.createOrUpdateGrant', () => {
  let service: ConsentApiService;
  let originalLocation: Location;

  beforeEach(() => {
    service = new ConsentApiService();
    vi.clearAllMocks();

    originalLocation = window.location;
    Object.defineProperty(window, 'location', {
      value: { ...originalLocation, href: '' },
      writable: true,
      configurable: true,
    });
  });

  afterEach(() => {
    Object.defineProperty(window, 'location', {
      value: originalLocation,
      writable: true,
      configurable: true,
    });
  });

  it('returns { kind: "created", grant } on 201 without redirect_url', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      status: 201,
      data: { data: mockGrant },
    });

    const result = await service.createOrUpdateGrant('agent-1', request);

    expect(result).toEqual({ kind: 'created', grant: mockGrant });
    expect(window.location.href).toBe('');
  });

  it('returns { kind: "redirect", redirectUrl } on 201 with redirect_url and does not navigate', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      status: 201,
      data: { data: mockGrant, redirect_url: '/agents/agent-1/done' },
    });

    const result = await service.createOrUpdateGrant('agent-1', request);

    expect(result).toEqual({ kind: 'redirect', redirectUrl: '/agents/agent-1/done' });
    expect(window.location.href).toBe('');
  });

  it('returns { kind: "noContent" } on 204', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      status: 204,
      data: {},
    });

    const result = await service.createOrUpdateGrant('agent-1', request);

    expect(result).toEqual({ kind: 'noContent' });
  });

  it('throws on 201 with an unsafe redirect_url', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      status: 201,
      data: { data: mockGrant, redirect_url: 'https://evil.example.com/steal' },
    });

    await expect(service.createOrUpdateGrant('agent-1', request)).rejects.toThrow(
      'Redirect URL validation failed',
    );
    expect(window.location.href).toBe('');
  });
});

describe('ConsentApiService.getAgentDetail service icon mapping', () => {
  beforeEach(() => { vi.clearAllMocks(); });

  it.each([undefined, null])('replaces previous source with fresh absence %s and preserves service filtering and cache TTL', async (iconSvg) => {
    const service = new ConsentApiService();
    const source = '<svg xmlns="http://www.w3.org/2000/svg"><text>Å &amp; 雲</text></svg>';
    const entry = {
      serviceId: 'atlas', serviceName: 'Atlas Files', requirementType: 'mandatory',
      requiredScopes: [{ name: 'files.read' }], connectionStatus: 'connected',
    };
    const response = (services: unknown[]) => ({ data: { data: {
      agent: { agentId: 'agent-1', display_name: 'Research', description: 'Research files' },
      services,
      service_requirements: [{ service_id: 'atlas', requirement_type: 'mandatory' }],
    } } });
    vi.mocked(apiClient.get)
      .mockResolvedValueOnce(response([{ ...entry, iconSvg: source }]))
      .mockResolvedValueOnce(response([iconSvg === undefined ? entry : { ...entry, iconSvg }]));
    const first = await service.getAgentDetail('agent-1');
    expect(first.services).toHaveLength(1);
    expect(first.services[0]).toMatchObject({ kind: 'requirement', serviceId: 'atlas', iconSvg: source });
    const next = await service.getAgentDetail('agent-1');
    expect(next.services).toHaveLength(1);
    const nextService = next.services[0];
    if (nextService?.kind !== 'requirement') throw new Error('Expected a service requirement');
    expect(nextService.iconSvg).toBe(iconSvg);
    expect(first.services[0]).toMatchObject({ kind: 'requirement', iconSvg: source });
    expect(apiCache.set).toHaveBeenLastCalledWith('/consent/agents/agent-1', next, 5 * 60 * 1000);
    expect(next.agent.service_requirements).toEqual([{ service_id: 'atlas', requirement_type: 'mandatory' }]);
  });
});

describe('ConsentApiService Agent icon mapping', () => {
  const source = '<svg xmlns="http://www.w3.org/2000/svg"><text>Å &amp; 雲 #1</text></svg>';
  const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';
  const response = (agentId: string, icon_svg?: string | null) => ({ data: { data: {
    agent: {
      agentId, display_name: agentId, description: 'Research',
      ...(icon_svg === undefined ? {} : { icon_svg }),
    },
    services: [],
  } } });

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(apiCache.get).mockReturnValue(null);
  });

  it.each([undefined, null, source])('maps optional nullable detail icon source exactly: %s', async (icon_svg) => {
    vi.mocked(apiClient.get).mockResolvedValueOnce(response('agent-1', icon_svg));
    const result = await new ConsentApiService().getAgentDetail('agent-1');

    expect(result.agent.iconSvg).toBe(icon_svg);
    expect(result.agent.displayName).toBe('agent-1');
    expect(apiCache.set).toHaveBeenCalledWith('/consent/agents/agent-1', result, 5 * 60 * 1000);
  });

  it.each([undefined, null, replacement])('replaces earlier detail source on fresh reads and leaves a peer untouched: %s', async (nextSource) => {
    vi.mocked(apiClient.get)
      .mockResolvedValueOnce(response('agent-1', source))
      .mockResolvedValueOnce(response('peer', source))
      .mockResolvedValueOnce(response('agent-1', nextSource));
    const service = new ConsentApiService();
    const initial = await service.getAgentDetail('agent-1');
    const peer = await service.getAgentDetail('peer');
    const next = await service.getAgentDetail('agent-1');

    expect(initial.agent.iconSvg).toBe(source);
    expect(next.agent.iconSvg).toBe(nextSource);
    expect(next.agent).not.toBe(initial.agent);
    expect(peer.agent).toMatchObject({ agentId: 'peer', iconSvg: source });
    expect(apiCache.set).toHaveBeenLastCalledWith('/consent/agents/agent-1', next, 5 * 60 * 1000);
  });

  it('keeps exact overview sources and optional/null values per Agent without changing the cache TTL', async () => {
    const entries = [
      { agentId: 'agent-1', displayName: 'Research', iconSvg: source },
      { agentId: 'peer', displayName: 'Peer', iconSvg: replacement },
      { agentId: 'unset', displayName: 'Unset' },
      { agentId: 'null', displayName: 'Null', iconSvg: null },
    ];
    vi.mocked(apiClient.get).mockResolvedValueOnce({ data: { data: entries } });
    const result = await new ConsentApiService().getAgentDelegations();

    expect(result).toEqual(entries);
    expect(result.map((entry) => entry.iconSvg)).toEqual([source, replacement, undefined, null]);
    expect(apiCache.set).toHaveBeenCalledWith('/consent/agents', result, 5 * 60 * 1000);
  });

  it('maps detail artwork for a session continuation without populating the cache', async () => {
    vi.mocked(apiClient.get).mockResolvedValueOnce(response('agent-1', source));
    const result = await new ConsentApiService().getAgentDetail('agent-1', { sessionToken: 'continuation' });

    expect(result.agent.iconSvg).toBe(source);
    expect(apiClient.get).toHaveBeenCalledWith('/consent/agents/agent-1?session_token=continuation');
    expect(apiCache.set).not.toHaveBeenCalled();
  });
});

describe('ConsentApiService.getUserInfo', () => {
  const alice = { principal: 'alice@example.com', displayName: 'Alice Smith' };
  const bob = { principal: 'bob@example.com', displayName: 'Bob Jones' };
  let service: ConsentApiService;

  beforeEach(() => {
    vi.clearAllMocks();
    service = new ConsentApiService();
    vi.mocked(apiCache.get).mockReturnValue(null);
  });

  afterEach(() => {
    vi.mocked(apiCache.get).mockReturnValue(null);
  });

  it('reads the user from the broker when "fresh" is set, also with a valid cache entry', async () => {
    vi.mocked(apiCache.get).mockReturnValue(alice);
    vi.mocked(apiClient.get).mockResolvedValue({ data: { data: bob } });
    const { signal } = new AbortController();

    await expect(service.getUserInfo({ fresh: true, signal })).resolves.toEqual(bob);

    expect(apiClient.get).toHaveBeenCalledExactlyOnceWith('/me', {
      headers: { 'Cache-Control': 'no-cache' },
      signal,
    });
    expect(apiCache.set).not.toHaveBeenCalled();
    expect(apiCache.invalidate).not.toHaveBeenCalled();
  });

  it('keeps the cached read without options', async () => {
    vi.mocked(apiClient.get).mockResolvedValue({ data: { data: alice } });

    await expect(service.getUserInfo()).resolves.toEqual(alice);
    const [, config] = vi.mocked(apiClient.get).mock.calls[0];
    expect(config?.headers).toBeUndefined();
    expect(apiCache.set).toHaveBeenCalledExactlyOnceWith('/me', alice, 5 * 60 * 1000);

    vi.mocked(apiCache.get).mockReturnValue(alice);
    await expect(service.getUserInfo()).resolves.toEqual(alice);
    expect(apiClient.get).toHaveBeenCalledOnce();
  });
});
