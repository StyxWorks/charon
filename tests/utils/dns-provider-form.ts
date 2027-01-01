import type { Locator, Page, Response } from '@playwright/test';
import { expect } from '../fixtures/test';
import { waitForDialog, waitForLoadingComplete } from './wait-helpers';

/** A token Caddy's Cloudflare module rejects on format, so the server refuses the save. */
const MALFORMED_CLOUDFLARE_TOKEN = 'not-a-valid-token';

/** A fake token that passes the Cloudflare module's format check (35-50 characters). */
export const WELL_FORMED_CLOUDFLARE_TOKEN = 'e2e-test-cloudflare-fake-api-token-1234';

/** Opens the DNS providers page and the Add Provider dialog. */
export async function openAddProviderDialog(page: Page): Promise<Locator> {
  await page.goto('/dns/providers');
  await waitForLoadingComplete(page);
  await page.getByRole('button', { name: /add.*provider/i }).first().click();
  await waitForDialog(page);
  return page.getByRole('dialog');
}

/** Waits for finite animations on locator to settle so popovers measure the final layout. */
async function waitForFiniteAnimations(locator: Locator): Promise<void> {
  await locator.evaluate((el) => {
    const finite = el
      .getAnimations()
      .filter((anim) => anim.effect?.getComputedTiming().iterations !== Infinity);
    return Promise.all(finite.map((anim) => anim.finished.catch(() => undefined)));
  });
}

/** Picks a provider type in the open provider dialog. */
export async function selectProviderType(page: Page, dialog: Locator, type: RegExp): Promise<void> {
  // DialogContent animates scale/position on open; wait so Radix Popper anchors to the settled trigger.
  await waitForFiniteAnimations(dialog);
  await dialog.getByRole('combobox', { name: /provider type/i }).click();

  const listbox = page.getByRole('listbox');
  await expect(listbox).toBeVisible();
  await waitForFiniteAnimations(listbox);

  const option = listbox.getByRole('option', { name: type });
  await option.scrollIntoViewIfNeeded();
  await expect(option).toBeVisible();
  // Let Radix SelectScrollUpButton/ScrollDownButton mount/unmount after scrolling before clicking.
  await page.evaluate(
    () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve())))
  );

  await option.click();
  await expect(listbox).toBeHidden();
}

/**
 * Submits a new Cloudflare provider that the server must refuse, and returns the
 * refusal so callers can compare it with what the dialog shows.
 */
export async function submitRefusedCloudflareProvider(
  page: Page,
  dialog: Locator,
  name: string
): Promise<Response> {
  await selectProviderType(page, dialog, /cloudflare/i);
  await dialog.locator('#provider-name').fill(name);
  await dialog.getByLabel(/^api token/i).fill(MALFORMED_CLOUDFLARE_TOKEN);

  const responsePromise = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/v1/dns-providers') && response.request().method() === 'POST'
  );
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  return responsePromise;
}
