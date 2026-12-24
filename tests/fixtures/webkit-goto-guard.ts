import { errors, type Page } from '@playwright/test';

/**
 * WebKit-only guard around `page.goto`.
 *
 * Observed in CI (GitHub Actions run 51473823996, WebKit shard 2): a `page.goto`
 * issued right after `loginUser` got a 200 from the server, but WebKit never
 * committed the new document, so the previous dashboard stayed on screen until
 * the 60s test timeout. Firefox and Chromium were not affected. The root cause is
 * not confirmed and could not be reproduced locally (tracking: #2414).
 *
 * This guard bounds the first attempt and re-issues the navigation once on a
 * Playwright TimeoutError. It is a test-side workaround, not a fix for WebKit.
 */

/** Upper bound for the first navigation attempt, well under the 60s test timeout. */
export const WEBKIT_GOTO_FIRST_ATTEMPT_MS = 20_000;

/**
 * Wraps `page.goto` on this page instance when the project is WebKit.
 * Other projects, and every non-timeout error, pass through unchanged.
 */
export function guardWebkitGoto(page: Page, testTitle: string, projectName: string): void {
  if (projectName !== 'webkit') {
    return;
  }

  const originalGoto = page.goto.bind(page);
  page.goto = async (url, options) => {
    // A shorter caller timeout is honoured as-is; a longer or unset one is capped.
    const callerTimeout = options?.timeout;
    const firstAttemptTimeout =
      callerTimeout !== undefined && callerTimeout > 0 && callerTimeout < WEBKIT_GOTO_FIRST_ATTEMPT_MS
        ? callerTimeout
        : WEBKIT_GOTO_FIRST_ATTEMPT_MS;

    try {
      return await originalGoto(url, { ...options, timeout: firstAttemptTimeout });
    } catch (error) {
      if (!(error instanceof errors.TimeoutError)) {
        throw error;
      }
      console.warn(`[webkit-goto-guard] navigation to ${url} did not commit in ${firstAttemptTimeout}ms (test: "${testTitle}"); retrying once`);
      return originalGoto(url, options);
    }
  };
}
