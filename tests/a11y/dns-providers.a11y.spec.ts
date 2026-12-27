import { test, expect } from '../fixtures/a11y';
import { waitForLoadingComplete } from '../utils/wait-helpers';
import { expectNoA11yViolations } from '../utils/a11y-helpers';
import { getBaselinedRuleIds } from './a11y-baseline';
import { openAddProviderDialog, submitRefusedCloudflareProvider } from '../utils/dns-provider-form';

test.describe('Accessibility: DNS Providers', () => {

  test('DNS providers page has no critical a11y violations', async ({ page, makeAxeBuilder }) => {
    await test.step('Navigate to DNS providers', async () => {
      await page.goto('/dns/providers');
      await waitForLoadingComplete(page);
      await page.getByRole('heading', { name: 'DNS Management', level: 1 }).waitFor({
        state: 'visible',
        timeout: 10000,
      });
      await page.getByRole('button', { name: 'Add DNS Provider' }).waitFor({
        state: 'visible',
        timeout: 10000,
      });
    });

    await test.step('Run axe accessibility scan', async () => {
      const results = await makeAxeBuilder().analyze();

      await test.info().attach('a11y-results', {
        body: JSON.stringify(results.violations, null, 2),
        contentType: 'application/json',
      });

      expectNoA11yViolations(results, {
        knownViolations: getBaselinedRuleIds('/dns/providers'),
      });
    });
  });
});

// Fixme until the form shows the server's message (GitHub #2494).
test.describe.fixme('Accessibility: DNS Provider form errors', () => {
  test('provider form with a save error has no critical a11y violations', async ({
    page,
    makeAxeBuilder,
  }) => {
    const dialog = await openAddProviderDialog(page);

    await test.step('Trigger a refused save', async () => {
      const response = await submitRefusedCloudflareProvider(page, dialog, 'A11y Refused Provider');
      expect(response.status()).toBe(400);
      await expect(dialog.getByRole('alert')).toContainText(/invalid credentials/i);
      await expect(dialog).toMatchAriaSnapshot(`
        - dialog:
          - alert
          - button "Cancel"
          - button "Create"
      `);
    });

    await test.step('Run axe accessibility scan', async () => {
      const results = await makeAxeBuilder().include('[role="dialog"]').analyze();

      await test.info().attach('a11y-results', {
        body: JSON.stringify(results.violations, null, 2),
        contentType: 'application/json',
      });

      expectNoA11yViolations(results, {
        knownViolations: getBaselinedRuleIds('/dns/providers'),
      });
    });
  });
});
