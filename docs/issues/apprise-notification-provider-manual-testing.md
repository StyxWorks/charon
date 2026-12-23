# Apprise Notification Provider: Manual Test Checklist

This is the live smoke test that must pass before the Apprise provider merges. Hermes's Apprise sender has only been tested against fake servers. The risky parts are behaviour of the real Apprise API server: the 404 and 424 codes, tag matching, Basic Auth, and fan-out timing. Write down what you see in each step; the results go in `docs/reports/qa_report.md`.

## Setup

- Use a throwaway `caronc/apprise` container. Do not add it to Charon's image or compose files.
- Run Charon in **production mode** with its normal settings. Do not set a `CHARON_ENV` development override.
- Attach the Apprise container to the same Docker network as the Charon container, so its server address is `http://apprise:8000`:

  ```bash
  docker run -d --name apprise -p 8000:8000 caronc/apprise:latest
  docker network connect <charon-network> apprise
  ```

  Replace `<charon-network>` with the network the Charon container uses. Check it with `docker inspect <charon-container> --format '{{json .NetworkSettings.Networks}}'`.
- Save a config under the key `charon` on the Apprise server. Its destination should be a `json://` or `form://` receiver that you control, so each message can be seen in a log. Example: `json://<receiver-host>/hook`.
- Sign in to Charon as an admin. Turn on **Allow notification servers on my private network** before the primary test cases.
- Remove the Apprise container and its saved config when the checklist is done.
- Never paste the config key, the Basic Auth password or a receiver URL that contains a secret into an issue, a commit or a chat.

## Checklist

1. **Minimal send.** Add an Apprise provider with the Minimal template and press **Send Test Notification**. The message should reach the receiver. **Record** the Charon result and the HTTP status that the Apprise server returns.
2. **Detailed matches Minimal.** Switch to the Detailed template and send a test. **Record** that the receiver gets the same body and title as in step 1.
3. **Type, format and template override.** Set Type to `warning` and Format to `markdown`. Send a test. **Record** that both arrive on the receiver. Then use a custom template that sets its own `"type"`. **Record** that the template value wins over the form value.
   - Enter a **Tag** in the provider and use a custom template that sets its own `"tag"`. **Record** that the provider's Tag replaces the template's tag. Leave the provider's Tag blank and **record** that the template's tag is used.
4. **Tag matching.**
   - Tag `dev` on a destination that is tagged `dev`: the message is delivered.
   - Tag `nomatch` with no destination carrying it: Charon reports the Apprise 424 message ("Your Apprise server could not deliver to at least one destination, or no destination matched the tag"). **Record** the exact text.
   - Blank tag with only tagged destinations: **record** the result. Charon should send to untagged destinations only.
5. **Wrong config key.** Enter the config key `does-not-exist`. Send a test. Charon should show the Apprise 404 message ("Your Apprise server has no configuration saved under this key. Check the config key"). **Record** the text.
6. **Basic Auth.** Set `APPRISE_AUTH_REQUIRED=yes`, `APPRISE_USER` and `APPRISE_PASSWORD` on the Apprise container.
   - No credentials in Charon: expect 401 and the auth message ("Provider rejected authentication. Verify your credentials").
   - Correct credentials in Charon: the message is delivered.
   - Set the password to one that contains `:` (for example `pa:ss`). Correct credentials: **record** that the message is delivered.
7. **Slow fan-out timing (30 s timeout).** Set one destination on the receiver to sleep.
   - A destination that sleeps for more than 10 s but less than 30 s: the message is delivered exactly once.
   - A destination that sleeps for more than 30 s: the receiver sees exactly one delivery attempt. Charon must not retry.
   - **Record** the count of attempts at the receiver for each case.
   - Stop the Apprise container (`docker stop apprise`) and send a test with the provider still on `http://apprise:8000`. Charon rejects the container name at once (internally `destination URL validation failed`; the test send answers `PROVIDER_TEST_URL_INVALID`, "Provider URL is invalid or blocked. Verify the URL and try again"). That is expected: a DNS failure is not retried. **Record** that result and the time it takes to fail, but do not count it as a retry check.
   - Retry check. With the container still stopped, edit the provider's URL to `http://<lan-ip>:8000` (the private-network setting stays on, as in step 12) and send a test. The address resolves, but nothing listens on the published port, so each try fails at the dial. Charon should try up to three times in total (the first try and two retries) before it reports a failure, rather than giving up after one. **Record** the result Charon shows and the time it takes to fail. Start the Apprise container again, then set the address back to `http://apprise:8000` (re-entering Basic Auth if the form asks for it) — saving while the container is still stopped fails, because the name does not resolve.
8. **Security event end to end.** Trigger a real security event (for example, a blocked request on a host with the rate limit or access list enabled). Tick **Security events** on the Apprise provider. **Record** that the receiver gets the event message.
9. **Log redaction.** Run `docker logs <charon-container>` and search for the Basic Auth password, the text `Basic`, and the config key. **Record** that none of the three appear.
10. **Backup and restore.** Create a backup with an Apprise provider saved. Restore it on the same instance. **Record** that the provider is still there and that a test send still works.
11. **Kill switch.** As an admin, send `PUT /api/v1/feature-flags` with `{"feature.notifications.service.apprise.enabled": false}`, signed in with your password (steps in the features guide, Turning a Provider Type On or Off). Then list the switches and confirm the Apprise switch now shows `false`, since a misspelt name still answers `ok`. Trigger an event and click **Send Test**: **record** that nothing reaches the receiver and that Send Test answers `Test not sent`. Send the same request with `true`: **record** that sends resume with no change to the provider.
12. **Private-network opt-in.**
    - **(Primary)** With the setting **on**, `http://apprise:8000` and `http://<lan-ip>:8000` (the host's LAN address) both save, pass a test send, and deliver. **Record** each result.
    - **(Secondary)** With the setting **off**, saving a new Apprise provider on `http://apprise:8000` is refused. **Record** the field message, which names the setting. A test send on the already-saved provider answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`. An event send is refused and logged by provider name only. Turn the setting back on: **record** that delivery resumes without editing the provider.
    - With the setting **on**, an `http://` address on the public internet is still refused on save. **Record** the message.
13. **Send-time template guard (canary).** Save a custom template that adds `"attach": "http://<receiver-host>/canary"` only when `.EventType` is `"test"`.
    - The template should save.
    - A test send should answer `PROVIDER_TEST_VALIDATION_FAILED` with the template message ("The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template").
    - **Record** that the Apprise server logs no request for the test and that the canary URL is never fetched (check the receiver's and the Apprise container's logs).
    - **Record** that the Charon log line names only the provider and the fixed text, with no template content and no URL.

## After the test

- Record each result next to its step number in `docs/reports/qa_report.md`. Mark each step as pass, fail or **recorded**, and include the exact message text Charon showed.
- Any step that fails blocks the merge. Open a private security advisory for anything that leaks a secret or lets a template fetch an unexpected URL, as `SECURITY.md` describes.
- Remove the throwaway Apprise container, its network connection and the saved config.
