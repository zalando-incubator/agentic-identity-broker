import { OpenFeature } from '@openfeature/web-sdk';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { startPreviewFlags } from './bootstrap';

const KEY = 'feature.activity';

const flagValue = () =>
  OpenFeature.getClient().getBooleanValue('activity', false);

const address = () =>
  window.location.pathname + window.location.search + window.location.hash;

describe('startPreviewFlags', () => {
  beforeEach(() => {
    localStorage.clear();
    window.history.replaceState(null, '', '/delegations');
  });

  afterEach(async () => {
    vi.restoreAllMocks();
    localStorage.clear();
    await OpenFeature.clearProviders();
    window.history.replaceState(null, '', '/');
  });

  it('stores the choice for "on" and removes it for "off"', () => {
    window.history.replaceState(null, '', '/delegations?feature.activity=on');
    startPreviewFlags();
    expect({ ...localStorage }).toEqual({ [KEY]: 'true' });
    expect(flagValue()).toBe(true);

    window.history.replaceState(null, '', '/activity?feature.activity=off');
    startPreviewFlags();
    expect({ ...localStorage }).toEqual({});
    expect(flagValue()).toBe(false);
  });

  it.each([
    ['on', 'true', true],
    ['off', null, false],
  ])(
    'keeps the entry and cleans the address when the flag is already %s',
    (value, stored, expected) => {
      if (stored !== null) localStorage.setItem(KEY, stored);
      window.history.replaceState(null, '', `/sessions?feature.activity=${value}`);

      startPreviewFlags();

      expect(localStorage.getItem(KEY)).toBe(stored);
      expect(flagValue()).toBe(expected);
      expect(address()).toBe('/sessions');
    },
  );

  it.each([
    '?feature.activity=yes',
    '?feature.activity=ON',
    '?feature.activity=on&feature.activity=off',
    '?feature.other=on',
    '?ref=mail',
    '',
  ])('writes nothing and keeps the address for "%s"', (search) => {
    window.history.replaceState(null, '', `/delegations${search}`);
    const setItem = vi.spyOn(Storage.prototype, 'setItem');
    const removeItem = vi.spyOn(Storage.prototype, 'removeItem');
    const replaceState = vi.spyOn(window.history, 'replaceState');

    startPreviewFlags();

    expect(setItem).not.toHaveBeenCalled();
    expect(removeItem).not.toHaveBeenCalled();
    expect(replaceState).not.toHaveBeenCalled();
    expect(flagValue()).toBe(false);
  });

  it('changes the address in place and keeps the rest of it', () => {
    const state = { key: 'router-state' };
    window.history.replaceState(
      state,
      '',
      '/agents/42?session_token=a%2Bb&feature.activity=on#grants',
    );
    const replaceState = vi.spyOn(window.history, 'replaceState');
    const pushState = vi.spyOn(window.history, 'pushState');

    startPreviewFlags();

    expect(replaceState.mock.calls).toEqual([
      [state, '', `${window.location.origin}/agents/42?session_token=a%2Bb#grants`],
    ]);
    expect(pushState).not.toHaveBeenCalled();
    expect(address()).toBe('/agents/42?session_token=a%2Bb#grants');
  });

  it('keeps the origin when the path starts with two slashes', () => {
    const { origin } = window.location;
    window.history.replaceState(
      null,
      '',
      `${origin}//other.example/activity?feature.activity=on`,
    );

    startPreviewFlags();

    expect(window.location.href).toBe(`${origin}//other.example/activity`);
  });

  it('keeps an empty fragment when it removes the parameter', () => {
    window.history.replaceState(
      null,
      '',
      '/delegations?feature.activity=on&ref=mail#',
    );
    const replaceState = vi.spyOn(window.history, 'replaceState');

    startPreviewFlags();

    expect(replaceState.mock.calls).toEqual([
      [null, '', `${window.location.origin}/delegations?ref=mail#`],
    ]);
    expect(window.location.href).toMatch(/\/delegations\?ref=mail#$/);
  });

  it.each([
    [null, false],
    ['true', true],
    ['false', false],
    ['on', false],
    ['TRUE', false],
    ['1', false],
    ['', false],
  ])('reads the stored text %j as %s', (stored, expected) => {
    if (stored !== null) localStorage.setItem(KEY, stored);
    startPreviewFlags();
    expect(flagValue()).toBe(expected);
  });

  it('is off when the browser refuses to read the storage', () => {
    localStorage.setItem(KEY, 'true');
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    expect(startPreviewFlags).not.toThrow();
    expect(flagValue()).toBe(false);
  });

  it.each(['on', 'off'])(
    'cleans the address and is off when the browser refuses all storage access for "%s"',
    (value) => {
      window.history.replaceState(null, '', `/delegations?feature.activity=${value}`);
      vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
        throw new DOMException('denied', 'SecurityError');
      });
      expect(startPreviewFlags).not.toThrow();
      expect(flagValue()).toBe(false);
      expect(address()).toBe('/delegations');
    },
  );

  it('is off and cleans the address when the browser rejects the write', () => {
    window.history.replaceState(null, '', '/delegations?feature.activity=on');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    expect(startPreviewFlags).not.toThrow();
    expect(flagValue()).toBe(false);
    expect(address()).toBe('/delegations');
  });

  it('is off and cleans the address when removing a stored choice fails', () => {
    localStorage.setItem(KEY, 'true');
    window.history.replaceState(null, '', '/activity?feature.activity=off');
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });

    expect(startPreviewFlags).not.toThrow();
    expect(flagValue()).toBe(false);
    expect(address()).toBe('/activity');
  });
});
