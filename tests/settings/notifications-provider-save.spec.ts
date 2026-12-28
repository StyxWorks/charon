/**
 * Notification Provider Save Checks E2E Tests
 *
 * Covers what the backend must check when a provider is saved from the
 * Notifications settings form:
 * - Event boxes that are unticked on create stay unticked (N3)
 * - A Slack provider without its webhook URL is refused with a form error (#2334, N4)
 * - A webhook address that does not resolve is refused on save (#2363)
 * - A saved Gotify token can be removed from the edit form (#2368)
 *
 * These specs save through the real API, so they use hostnames that behave
 * the same way in the E2E container. A test stays `test.fixme` until the
 * behaviour it describes is implemented.
 */

import type { Page } from "@playwright/test";

import { test, expect, loginUser } from "../fixtures/auth-fixtures";
import type { TestUser } from "../fixtures/auth-fixtures";
import { waitForLoadingComplete } from "../utils/wait-helpers";

const PROVIDERS_ENDPOINT = "/api/v1/notifications/providers";
/** Resolves in the E2E container, so an accepted save does not depend on DNS luck. */
const RESOLVABLE_WEBHOOK_URL = "https://example.com/hooks/charon";
/** The `.invalid` top-level domain is reserved and never resolves (RFC 2606). */
const UNRESOLVABLE_WEBHOOK_URL =
  "https://charon-unresolvable.invalid/hooks/charon";

function generateProviderName(prefix: string): string {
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

async function resetNotificationProviders(
  page: Page,
  token: string,
): Promise<void> {
  if (!token) {
    return;
  }

  const providers = await listProviders(page, token);
  await Promise.all(
    providers.map((provider) =>
      page.request.delete(`${PROVIDERS_ENDPOINT}/${String(provider.id)}`, {
        headers: { Authorization: `Bearer ${token}` },
      }),
    ),
  );
}

async function enableServiceFlag(
  page: Page,
  adminUser: TestUser,
  key: string,
): Promise<void> {
  const response = await page.request.post("/api/v1/settings", {
    headers: { Authorization: `Bearer ${adminUser.token}` },
    data: { key, value: "true", category: "feature", type: "bool" },
  });
  expect(response.ok()).toBeTruthy();
}

test.describe("Notification Provider Save Checks", () => {
  test.describe.configure({ mode: "serial" });

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await resetNotificationProviders(page, adminUser.token);
    await page.goto("/settings/notifications");
    await waitForLoadingComplete(page);
  });

  test.describe("Event Boxes", () => {
    /**
     * Test: Unticked event boxes stay unticked after a provider is created
     * Finding: N3 (the notification part of #1963). On create, GORM replaces
     * `false` with the column default `true`, so every unticked box comes back ticked.
     * Priority: P1
     */
    test("should keep unticked event boxes unticked after a webhook provider is created (N3)", async ({
      page,
      adminUser,
    }) => {
      const providerName = generateProviderName("events-unticked");
      const unticked = [
        "notify-proxy-hosts",
        "notify-remote-servers",
        "notify-domains",
        "notify-certs",
        "notify-uptime",
      ] as const;

      await test.step("Open the add form and fill a webhook provider", async () => {
        await page.getByRole("button", { name: /add.*provider/i }).click();
        await expect(page.getByTestId("provider-name")).toBeVisible({
          timeout: 5000,
        });
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("webhook");
        await page.getByTestId("provider-setting-url").fill(RESOLVABLE_WEBHOOK_URL);
      });

      await test.step("Untick several event boxes", async () => {
        for (const testId of unticked) {
          await page.getByTestId(testId).uncheck();
        }
        // The WAF box is off by default on a new form, so tick it to act as the control that must stay ticked.
        await page.getByTestId("notify-security-waf-blocks").check();
        await expect(
          page.getByTestId("notify-security-waf-blocks"),
        ).toBeChecked();
      });

      let createdId = "";
      await test.step("Save and capture the created provider id", async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(201);
        createdId = String(((await response.json()) as { id: string }).id);
      });

      await test.step("Reopen the saved provider from the server", async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page
          .getByTestId(`provider-row-${createdId}`)
          .getByRole("button", { name: "Edit", exact: true })
          .click();
        await expect(page.getByTestId("provider-name")).toHaveValue(
          providerName,
          { timeout: 5000 },
        );
      });

      await test.step("Every box that was unticked is still unticked", async () => {
        for (const testId of unticked) {
          await expect(page.getByTestId(testId)).not.toBeChecked();
        }
        // The form labels are not linked to their inputs, so the checkbox has no accessible name to match on.
        await expect(page.getByTestId("notify-proxy-hosts")).toMatchAriaSnapshot(
          "- checkbox",
        );
      });

      await test.step("The stored flags match the form", async () => {
        const saved = (await listProviders(page, adminUser.token)).find(
          (provider) => provider.id === createdId,
        );
        expect(saved).toMatchObject({
          notify_proxy_hosts: false,
          notify_remote_servers: false,
          notify_domains: false,
          notify_certs: false,
          notify_uptime: false,
        });
      });
    });
  });

  test.describe("Required Credentials", () => {
    /**
     * Test: A Slack provider without its webhook URL is refused with a form error
     * Finding: #2334 and N4. The save returns a 500 today, and Telegram and Pushover can
     * be stored without their required token.
     * Priority: P1
     */
    test("should refuse a Slack provider saved without its webhook URL and create nothing (#2334, N4)", async ({
      page,
      adminUser,
    }) => {
      const providerName = generateProviderName("slack-no-url");

      await test.step("Open the add form, choose Slack and leave the webhook URL blank", async () => {
        await page.getByRole("button", { name: /add.*provider/i }).click();
        await expect(page.getByTestId("provider-name")).toBeVisible({
          timeout: 5000,
        });
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("slack");
        await page.getByTestId("provider-setting-webhook_url").fill("");
      });

      await test.step("Save is refused on the webhook URL field, with no request and no success toast", async () => {
        let createRequests = 0;
        page.on("request", (request) => {
          if (
            request.method() === "POST" &&
            new RegExp(`${PROVIDERS_ENDPOINT}$`).test(request.url())
          ) {
            createRequests += 1;
          }
        });
        await page.getByTestId("provider-save-btn").click();
        await expect(
          page.getByTestId("provider-setting-webhook_url-error"),
        ).toBeVisible();
        await expect(
          page.getByTestId("provider-setting-webhook_url"),
        ).toHaveAttribute("aria-invalid", "true");
        expect(createRequests).toBe(0);
        await expect(page.getByTestId("toast-success")).toHaveCount(0);
      });

      await test.step("The server refuses the same provider with a 400 that names the setting", async () => {
        const response = await page.request.post(PROVIDERS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminUser.token}` },
          data: {
            name: providerName,
            type: "slack",
            enabled: true,
            settings: {},
          },
        });
        expect(response.status()).toBe(400);
        expect(await response.json()).toMatchObject({
          code: "PROVIDER_VALIDATION_FAILED",
          field: "settings.webhook_url",
        });
      });

      await test.step("No provider with that name exists on the server or in the list", async () => {
        const saved = (await listProviders(page, adminUser.token)).find(
          (provider) => provider.name === providerName,
        );
        expect(saved).toBeUndefined();
        await expect(page.getByText(providerName)).toHaveCount(0);
      });
    });
  });

  test.describe("Destination Address", () => {
    /**
     * Test: A webhook address that does not resolve is refused on save
     * Finding: #2363. Gotify, ntfy and webhook URLs are checked only when a send runs.
     * Pinglet and Apprise already check on save.
     * Priority: P2
     */
    test("should refuse a webhook address that does not resolve and save nothing (#2363)", async ({
      page,
      adminUser,
    }) => {
      const providerName = generateProviderName("unresolvable-url");

      await test.step("Open the add form and fill a webhook with an unresolvable address", async () => {
        await page.getByRole("button", { name: /add.*provider/i }).click();
        await expect(page.getByTestId("provider-name")).toBeVisible({
          timeout: 5000,
        });
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("webhook");
        await page.getByTestId("provider-setting-url").fill(UNRESOLVABLE_WEBHOOK_URL);
      });

      await test.step("Save is rejected with a 400 that names the url setting", async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(400);
        expect(await response.json()).toMatchObject({
          code: "PROVIDER_VALIDATION_FAILED",
          field: "settings.url",
        });
      });

      await test.step("The error shows on the address field and the provider is not listed", async () => {
        await expect(page.getByTestId("provider-setting-url-error")).toBeVisible({
          timeout: 5000,
        });
        await expect(page.getByTestId("toast-success")).toHaveCount(0);
        const saved = (await listProviders(page, adminUser.token)).find(
          (provider) => provider.name === providerName,
        );
        expect(saved).toBeUndefined();
      });
    });
  });

  test.describe("Stored Token Removal", () => {
    /**
     * Test: A saved Gotify token can be removed from the edit form
     * Finding: #2368. A stored Gotify or ntfy token can never be cleared. Apprise already has
     * a "Remove" checkbox that clears its credential.
     * Priority: P2
     */
    test('should remove a saved Gotify token when "Remove the saved value" is ticked (#2368)', async ({
      page,
      adminUser,
    }) => {
      const providerName = generateProviderName("gotify-clear-token");
      let createdId = "";

      await test.step("Enable the Gotify dispatch flag", async () => {
        await enableServiceFlag(
          page,
          adminUser,
          "feature.notifications.service.gotify.enabled",
        );
      });

      await test.step("Create a Gotify provider with a token through the form", async () => {
        await page.getByRole("button", { name: /add.*provider/i }).click();
        await expect(page.getByTestId("provider-name")).toBeVisible({
          timeout: 5000,
        });
        await page.getByTestId("provider-name").fill(providerName);
        await page.getByTestId("provider-type").selectOption("gotify");
        await page.getByTestId("provider-setting-base_url").fill(RESOLVABLE_WEBHOOK_URL);
        await page
          .getByTestId("provider-setting-token")
          .fill("fixture-gotify-token-clear");

        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              new RegExp(`${PROVIDERS_ENDPOINT}$`).test(resp.url()) &&
              resp.request().method() === "POST",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(response.status()).toBe(201);
        createdId = String(((await response.json()) as { id: string }).id);
      });

      await test.step("Open the edit form and tick Remove the saved value", async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page
          .getByTestId(`provider-row-${createdId}`)
          .getByRole("button", { name: "Edit", exact: true })
          .click();
        await expect(
          page.getByTestId("provider-setting-token-stored"),
        ).toBeVisible({ timeout: 5000 });

        const removeBox = page.getByRole("checkbox", {
          name: "Remove the saved value",
        });
        await removeBox.check();
        await expect(page.getByTestId("provider-setting-token")).toBeDisabled();
      });

      await test.step("Save and verify the request asks the server to clear the token", async () => {
        const [request] = await Promise.all([
          page.waitForRequest(
            (req) =>
              req.url().includes(`${PROVIDERS_ENDPOINT}/${createdId}`) &&
              req.method() === "PUT",
          ),
          page.getByTestId("provider-save-btn").click(),
        ]);
        expect(request.postDataJSON()).toMatchObject({
          clear_settings: ["token"],
        });
        expect(request.postDataJSON().settings ?? {}).not.toHaveProperty(
          "token",
        );
      });

      await test.step("Reopen the provider and see that no token is stored", async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page
          .getByTestId(`provider-row-${createdId}`)
          .getByRole("button", { name: "Edit", exact: true })
          .click();
        await expect(page.getByTestId("provider-name")).toHaveValue(
          providerName,
          { timeout: 5000 },
        );
        await expect(
          page.getByTestId("provider-setting-token-stored"),
        ).toHaveCount(0);
        await expect(page.getByTestId("provider-setting-token")).toBeEnabled();

        const saved = (await listProviders(page, adminUser.token)).find(
          (provider) => provider.id === createdId,
        );
        expect(saved?.has_token).toBe(false);
      });
    });
  });
});
