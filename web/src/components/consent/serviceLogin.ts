/**
 * Starts a third-party account login that returns to the current page.
 *
 * Without unsaved selections or query state the browser goes straight to the authorize endpoint.
 * Otherwise the selection and return URL are kept in session storage under a UUID reference,
 * which is posted with the login so that the page can restore them after the callback.
 */

import {
  saveConsentSelections,
  type CapabilityConsentSelections,
  type ConsentSelections,
} from '@services/storage/session';

export interface PreservedSelection {
  selections?: ConsentSelections;
  capabilitySelections?: CapabilityConsentSelections;
  capabilityReadOnly?: boolean;
}

/** Returns false when the selection or return page could not be preserved. */
export function startServiceLogin(serviceId: string, preserved?: PreservedSelection): boolean {
  const currentUrl = new URL(window.location.href);
  currentUrl.searchParams.delete('consent_state');
  currentUrl.searchParams.delete('consent_state_id');
  currentUrl.searchParams.delete('success');
  currentUrl.searchParams.delete('service_id');
  const redirectURI = `${currentUrl.origin}${currentUrl.pathname}`;

  if (!preserved && !currentUrl.search && !currentUrl.hash) {
    window.location.href = `/api/third-party/${serviceId}/oauth2/authorize?redirect_uri=${encodeURIComponent(redirectURI)}`;
    return true;
  }

  const stateID = saveConsentSelections(
    preserved?.selections,
    serviceId,
    currentUrl.toString(),
    preserved?.capabilitySelections,
    preserved?.capabilityReadOnly,
  );
  if (!stateID) {
    return false;
  }

  const form = document.createElement('form');
  form.method = 'post';
  form.action = `/api/third-party/${serviceId}/oauth2/authorize`;
  form.style.display = 'none';
  for (const [name, value] of Object.entries({
    redirect_uri: redirectURI,
    consent_state_id: stateID,
  })) {
    const input = document.createElement('input');
    input.name = name;
    input.value = value;
    form.appendChild(input);
  }
  document.body.appendChild(form);
  form.submit();
  return true;
}
