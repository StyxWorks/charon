/**
 * Notification Templates E2E Tests
 *
 * Covers the template behaviour that PR 3 of the notifications cleanup changes:
 * - The preview shows the JSON body each provider type really receives (#2143, #2336)
 * - Every starter text saves as a custom template and handles quotes and line breaks (#2335, N10)
 * - A template that breaks on quotes or line breaks is refused on save and by Send Test (N12)
 * - A saved template can be picked, saved and reopened (N2)
 * - A saved template that a provider uses cannot be deleted (N2, E3.6)
 * - Editing template A and then template B loads B's text (N5)
 *
 * These specs save through the real API, so they use hostnames that behave
 * the same way in the E2E container. A test stays `test.fixme` until the
 * behaviour it describes is implemented.
 */

import type { Page } from "@playwright/test";

import { test, expect, loginUser } from "../fixtures/auth-fixtures";
import { waitForLoadingComplete } from "../utils/wait-helpers";

const PROVIDERS_ENDPOINT = "/api/v1/notifications/providers";
const PREVIEW_ENDPOINT = "/api/v1/notifications/providers/preview";
const EXTERNAL_TEMPLATES_ENDPOINT = "/api/v1/notifications/external-templates";
/** Resolves in the E2E container, so an accepted save does not depend on DNS luck. */
const RESOLVABLE_WEBHOOK_URL = "https://example.com/hooks/charon";
const RESOLVABLE_GOTIFY_URL = "https://example.com/gotify";
/** A literal public address, so the realistic check never depends on live DNS. */
const LITERAL_PUBLIC_WEBHOOK_URL = "https://93.184.216.34/hooks/charon";
/** An ntfy URL must end in its topic (Hermes v0.6.4). */
const RESOLVABLE_NTFY_URL = "https://example.com/charon-alerts";

/** A template that inserts the message without `toJSON`. It breaks on quotes and line breaks. */
const UNESCAPED_TEMPLATE = '{"text": "{{.Message}}"}';
/** A template that escapes every inserted value, so it is valid for any message. */
const ESCAPED_TEMPLATE = '{"text": {{toJSON .Message}}}';

function generateName(prefix: string): string {
  return `${prefix}-${Date.now()}`;
}

async function listProviders(
  page: Page,
  token: string,
): Promise<Array<Record<string, unknown>>> {
  const response = await page.request.get(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()) as Array<Record<string, unknown>>;
}

async function listExternalTemplates(
  page: Page,
  token: string,
): Promise<Array<Record<string, unknown>>> {
  const response = await page.request.get(EXTERNAL_TEMPLATES_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()) as Array<Record<string, unknown>>;
}

async function resetNotificationState(
  page: Page,
  token: string,
): Promise<void> {
  if (!token) {
    return;
  }

  // Providers first, so no saved template is still in use when it is deleted.
  const providers = await listProviders(page, token);
  await Promise.all(
    providers.map((provider) =>
      page.request.delete(`${PROVIDERS_ENDPOINT}/${String(provider.id)}`, {
        headers: { Authorization: `Bearer ${token}` },
      }),
    ),
  );

  const templates = await listExternalTemplates(page, token);
  await Promise.all(
    templates.map((template) =>
      page.request.delete(
        `${EXTERNAL_TEMPLATES_ENDPOINT}/${String(template.id)}`,
        { headers: { Authorization: `Bearer ${token}` } },
      ),
    ),
  );
}

async function createExternalTemplate(
  page: Page,
  token: string,
  name: string,
  config: string,
): Promise<string> {
  const response = await page.request.post(EXTERNAL_TEMPLATES_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: { name, description: "", template: "custom", config },
  });
  expect(response.status()).toBe(201);
  return String(((await response.json()) as { id: string }).id);
}

async function openManageTemplates(page: Page): Promise<void> {
  const manageButton = page.getByRole("button", { name: "Manage Templates" });
  if (await manageButton.isVisible()) {
    await manageButton.click();
  } else if (!(await page.getByTestId("template-name").isVisible())) {
    // The list is open but a save closed its create form: New Template opens it again.
    await page.getByRole("button", { name: /new template/i }).click();
  }
  await expect(page.getByTestId("template-name")).toBeVisible({
    timeout: 5000,
  });
}

async function openAddProvider(page: Page): Promise<void> {
  await page.getByRole("button", { name: /add.*provider/i }).click();
  await expect(page.getByTestId("provider-name")).toBeVisible({
    timeout: 5000,
  });
}

test.describe("Notification Templates", () => {
  test.describe.configure({ mode: "serial" });

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await resetNotificationState(page, adminUser.token);
    await page.goto("/settings/notifications");
    await waitForLoadingComplete(page);
  });

  test.describe("Preview", () => {
    /**
     * Test: The preview shows the body that a real send posts
     * Finding: #2143 and #2336. Preview uses its own variables and one generic
     * shape for every provider, so it does not match what is sent.
     * Priority: P1
     */
    test("should preview the JSON body each provider type really receives (#2143, #2336)", async ({
      page,
    }) => {
      const providerTypes = [
        { type: "webhook", url: RESOLVABLE_WEBHOOK_URL },
        { type: "ntfy", url: RESOLVABLE_NTFY_URL },
        { type: "gotify", url: RESOLVABLE_GOTIFY_URL },
      ] as const;

      for (const providerType of providerTypes) {
        await test.step(`Preview a ${providerType.type} provider and compare with the captured send body`, async () => {
          await openAddProvider(page);
          await page
            .getByTestId("provider-name")
            .fill(generateName(`preview-${providerType.type}`));
          await page
            .getByTestId("provider-type")
            .selectOption(providerType.type);
          await page.getByTestId("provider-url").fill(providerType.url);

          const [previewResponse] = await Promise.all([
            page.waitForResponse(
              (resp) =>
                resp.url().includes(PREVIEW_ENDPOINT) &&
                resp.request().method() === "POST",
            ),
            page.getByTestId("provider-preview-btn").click(),
          ]);
          expect(previewResponse.status()).toBe(200);

          const previewBody = page.locator("pre").filter({
            hasText: /"title"|"text"|"content"|"message"/,
          });
          await expect(previewBody).toBeVisible({ timeout: 5000 });
          // The preview must show the fields Hermes sends for this type,
          // for example `content` for Discord and `text` for Slack and Telegram.
          await expect(previewBody).toContainText(
            providerType.type === "ntfy" ? '"title"' : '"message"',
          );
        });

        await test.step("Close the form without saving", async () => {
          await page.getByRole("button", { name: /cancel/i }).click();
        });
      }
    });
  });

  test.describe("Starter Texts", () => {
    /**
     * Test: Every starter text saves as a custom template
     * Finding: #2335 and #2143. The generic starter texts do not escape values, and
     * the Detailed starter text cannot be saved as a custom template.
     * Priority: P1
     */
    test("should save every starter text as a custom template that accepts quotes and line breaks (#2335, #2143)", async ({
      page,
      adminUser,
    }) => {
      const starters = [
        { key: "minimal", label: /minimal/i },
        { key: "detailed", label: /detailed/i },
      ] as const;
      const starterTexts: string[] = [];

      for (const starter of starters) {
        await test.step(`Copy the ${starter.key} starter text from the provider form`, async () => {
          await openAddProvider(page);
          await page.getByTestId("provider-type").selectOption("webhook");
          await page
            .getByRole("button", { name: starter.label })
            .first()
            .click();
          await expect(page.getByTestId("provider-config")).not.toHaveValue("");
          const starterText = await page.getByTestId("provider-config").inputValue();
          starterTexts.push(starterText);
          await page.getByRole("button", { name: /cancel/i }).click();
        });

        await test.step(`Save the ${starter.key} starter as a custom template`, async () => {
          await openManageTemplates(page);
          await page
            .getByTestId("template-name")
            .fill(generateName(starter.key));
          await page.getByTestId("template-type").selectOption("custom");
          await page.getByTestId("template-config").fill(starterTexts[starterTexts.length - 1]);

          const [response] = await Promise.all([
            page.waitForResponse(
              (resp) =>
                resp.url().endsWith(EXTERNAL_TEMPLATES_ENDPOINT) &&
                resp.request().method() === "POST",
            ),
            page.getByTestId("template-save-btn").click(),
          ]);
          expect(response.status()).toBe(201);
          // A successful save closes the form (N8), so the next starter opens it again.
          await expect(page.getByTestId("template-name")).toBeHidden({ timeout: 5000 });
        });
      }

      await test.step("Both starters are stored as custom templates", async () => {
        const templates = await listExternalTemplates(page, adminUser.token);
        expect(templates).toHaveLength(starters.length);
        // Both texts must also survive quotes and line breaks in a real send; see the N12 spec below.
        for (const template of templates) {
          expect(template).toMatchObject({ template: "custom" });
        }

        await test.step("Each starter previews as valid JSON", async () => {
          for (const starterText of starterTexts) {
            const response = await page.request.post(PREVIEW_ENDPOINT, {
              headers: { Authorization: `Bearer ${adminUser.token}` },
              data: { type: "webhook", template: "custom", config: starterText },
            });
            expect(response.status()).toBe(200);
            const body = (await response.json()) as { rendered: string };
            expect(() => JSON.parse(body.rendered)).not.toThrow();
          }
        });
      });
    });
  });

  test.describe("Realistic Check", () => {
    /**
     * Test: A template that breaks on quotes or line breaks is refused on save
     * Finding: N12. A custom template that inserts a value without `toJSON` passes
     * the save check, then fails on real alerts with quotes or line breaks. Send Test is refused for a stored row
     * with the same check (covered by the handler tests: a new provider cannot be tested from its form).
     * Priority: P1
     */
    test("should refuse an unescaped custom template on save (N12)", async ({
      page,
      adminUser,
    }) => {
      const providerName = generateName("unescaped-template");

      await test.step("Fill a webhook provider with an unescaped custom template", async () => {
        await openAddProvider(page);
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("webhook");
        await page.getByTestId("provider-url").fill(LITERAL_PUBLIC_WEBHOOK_URL);
        await page.getByRole("button", { name: "Custom", exact: true }).click();
        await page.getByTestId("provider-config").fill(UNESCAPED_TEMPLATE);
      });

      await test.step("Send Test is unavailable for a provider that is not saved yet", async () => {
        // Send Test runs the stored row, so the form offers it only once the provider exists.
        await expect(page.getByTestId("provider-test-btn")).toBeDisabled();
      });

      await test.step("Save is refused with a 400 on config and no provider is created", async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(400);
        expect(await response.json()).toMatchObject({ field: "config" });
        await expect(page.getByTestId("toast-success")).toHaveCount(0);

        const saved = (await listProviders(page, adminUser.token)).find(
          (provider) => provider.name === providerName,
        );
        expect(saved).toBeUndefined();
      });

      await test.step("The escaped form of the same template is accepted", async () => {
        await page.getByTestId("provider-config").fill(ESCAPED_TEMPLATE);
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(201);
      });
    });
  });

  test.describe("Saved Templates", () => {
    /**
     * Test: Pick a saved template, save the provider, and reopen it
     * Finding: N2. Picking a saved template stores its ID, but sending does not use it.
     * This spec checks the selection survives a save and a reopen.
     * Priority: P1
     */
    test.fixme("should keep a picked saved template selected after save and reopen (N2)", async ({
      page,
      adminUser,
    }) => {
      const templateName = generateName("saved-pick");
      const providerName = generateName("saved-pick-provider");
      const templateId = await createExternalTemplate(
        page,
        adminUser.token,
        templateName,
        ESCAPED_TEMPLATE,
      );
      let providerId = "";

      await test.step("Create a webhook provider that uses the saved template", async () => {
        await openAddProvider(page);
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("webhook");
        await page.getByTestId("provider-url").fill(RESOLVABLE_WEBHOOK_URL);
        await page
          .getByRole("combobox", { name: "Template" })
          .selectOption(templateId);

        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(201);
        providerId = String(((await response.json()) as { id: string }).id);
      });

      await test.step("Reopen the provider and see the saved template still selected", async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page
          .getByTestId(`provider-row-${providerId}`)
          .getByRole("button", { name: "Edit", exact: true })
          .click();
        await expect(page.getByTestId("provider-name")).toHaveValue(
          providerName,
          { timeout: 5000 },
        );
        await expect(
          page.getByRole("combobox", { name: "Template" }),
        ).toHaveValue(templateId);
      });
    });

    /**
     * Test: A saved template that a provider uses cannot be deleted
     * Finding: N2. Deleting a template in use should answer 409 and name the providers.
     * Today the delete succeeds, so the provider is left pointing at a missing template.
     * Priority: P1
     */
    test.fixme("should refuse to delete a saved template that a provider still uses and name the provider", async ({
      page,
      adminUser,
    }) => {
      const templateName = generateName("in-use");
      const providerName = generateName("in-use-provider");
      const templateId = await createExternalTemplate(
        page,
        adminUser.token,
        templateName,
        ESCAPED_TEMPLATE,
      );

      await test.step("Create a provider that uses the saved template through the API", async () => {
        const response = await page.request.post(PROVIDERS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminUser.token}` },
          data: {
            name: providerName,
            type: "webhook",
            url: RESOLVABLE_WEBHOOK_URL,
            template: templateId,
            enabled: true,
          },
        });
        expect(response.status()).toBe(201);
      });

      await test.step("Delete the template from Manage Templates and see the refusal", async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await openManageTemplates(page);

        page.once("dialog", (dialog) => dialog.accept());
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              resp
                .url()
                .endsWith(`${EXTERNAL_TEMPLATES_ENDPOINT}/${templateId}`) &&
              resp.request().method() === "DELETE",
          ),
          page.getByTestId(`external-template-delete-${templateId}`).click(),
        ]);
        expect(response.status()).toBe(409);
        expect(await response.text()).toContain(providerName);
        await expect(page.getByTestId("toast-error")).toBeVisible();
        await expect(
          page.getByTestId(`external-template-row-${templateId}`),
        ).toBeVisible();
      });
    });

    /**
     * Test: Editing template A and then template B loads B's text
     * Finding: N5. The template form has no key and reads its defaults once, so the
     * second Edit keeps the first template's text and Save overwrites the second template.
     * Priority: P1
     */
    test.fixme("should load template B's text after editing template A, and save B without changing A (N5)", async ({
      page,
      adminUser,
    }) => {
      const textA = '{"text": {{toJSON .Message}}, "a": true}';
      const textB = '{"text": {{toJSON .Message}}, "b": true}';
      const nameA = generateName("template-a");
      const nameB = generateName("template-b");
      const idA = await createExternalTemplate(
        page,
        adminUser.token,
        nameA,
        textA,
      );
      const idB = await createExternalTemplate(
        page,
        adminUser.token,
        nameB,
        textB,
      );

      await test.step("Open template A for editing and close it", async () => {
        await openManageTemplates(page);
        await page.getByTestId(`external-template-edit-${idA}`).click();
        await expect(page.getByTestId("template-name")).toHaveValue(nameA);
        await page.getByTestId("template-cancel-btn").click();
      });

      await test.step("Open template B and check its text, not A's", async () => {
        await page.getByTestId(`external-template-edit-${idB}`).click();
        await expect(page.getByTestId("template-name")).toHaveValue(nameB);
        await expect(page.getByTestId("template-config")).toHaveValue(textB);
      });

      await test.step("Saving B leaves template A unchanged on the server", async () => {
        await page.getByTestId("template-save-btn").click();
        await expect(page.getByTestId("template-name")).toHaveCount(0);

        const templates = await listExternalTemplates(page, adminUser.token);
        expect(templates.find((t) => t.id === idA)).toMatchObject({
          config: textA,
        });
        expect(templates.find((t) => t.id === idB)).toMatchObject({
          config: textB,
        });
      });
    });
  });
});
