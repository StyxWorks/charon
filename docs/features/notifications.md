# Notification System

Charon's notification system keeps you informed about important events in your infrastructure. With flexible JSON templates and support for multiple providers, you can customize how and where you receive alerts.

## Overview

Notifications can be triggered by various events:

- **SSL Certificate Events**: Issued, renewed, failed, or expiring soon
- **Uptime Monitoring**: Host status changes (up/down)
- **Security Events**: Requests that Charon itself refuses, such as WAF, CrowdSec, rate limit and access list blocks (see [Security Events](#security-events))
- **System Events**: Configuration changes, backup completions

## Supported Services

| Service | JSON Templates | Native API | Rich Formatting |
| --------- | ---------------- | ------------ | ----------------- |
| **Discord** | ✅ Yes | ✅ Webhooks | ✅ Embeds |
| **Slack** | ✅ Yes | ✅ Webhooks | ✅ Native Formatting |
| **Gotify** | ✅ Yes | ✅ HTTP API | ✅ Priority + Extras |
| **Pushover** | ✅ Yes | ✅ HTTP API | ✅ Priority + Sound |
| **Ntfy** | ✅ Yes | ✅ HTTP API | ✅ Priority + Tags |
| **Pinglet** | ✅ Yes | ✅ HTTP API | ✅ Priority + Level |
| **Apprise** | ✅ Yes | ✅ Your Apprise server | ✅ Type + Format + Tags |
| **Telegram** | ✅ Yes | ✅ Bot API | ✅ Rich Text |
| **Custom Webhook** | ✅ Yes | ✅ HTTP API | ✅ Template-Controlled |
| **Web Push** | ✅ Yes | ✅ Browser Push | ✅ Native OS/Browser Notifications |
| **Email** | ❌ No | ✅ SMTP | ✅ HTML Branded Templates |
| **Matrix** | ✅ Yes | ✅ Your Matrix server | ⚠️ Plain text, or optional end-to-end encryption (Experimental) |
| **MQTT** | ✅ Yes | ✅ Your MQTT broker | ✅ Template-Controlled (Experimental) |
| **Notifiarr** | ✅ Yes | ✅ Notifiarr API | ✅ Template-Controlled |
| **Trigv** | ✅ Yes | ✅ Trigv API | ✅ Template-Controlled |

Matrix, MQTT, Notifiarr and Trigv are switched **off** until an administrator turns them on. See [Matrix](#matrix), [MQTT](#mqtt), [Notifiarr](#notifiarr) and [Trigv](#trigv) for setup notes.

Additional providers are planned for later staged releases.

### How Notifications Are Sent

- **Your settings stay put.** Each provider keeps the On or Off setting you choose, across restarts and after you restore a backup. At start-up Charon turns off only providers of a type it cannot send to.
- **Sends run in the background.** A notification triggered by a proxy host, domain, certificate or remote server change still goes out if you close the page or move to another page before it finishes.
- **Each send has a time limit.** A send stops after 60 seconds if the destination does not answer. For Web Push, all browsers of one provider share a total limit of 3 minutes.
- **Sends stop at shutdown.** When Charon shuts down, any send still in progress stops.
- **Certificate expiry messages repeat daily.** Expiry and expiring-soon messages go to providers with **Certificates** ticked. Charon sends one for each certificate that is expiring or expired, once a day, for as long as that stays true. An expired certificate that is never replaced keeps sending.

### Security Events

Security events tell you when Charon itself refuses a request. Four kinds exist:

- **Web application firewall**: the firewall blocked a request to one of your sites
- **Access list**: an access list refused a request, either to one of your sites or to Charon's own page. Address blocks on your sites are reported here too.
- **Rate limit**: a rate limit refused a request because the address sent too many
- **CrowdSec**: CrowdSec blocked an address it has flagged

Only requests that Charon refuses count. If your own app answers with a `403` or `429` error, that is normal traffic from your app and no security event is sent.

**Turning them on:**

1. Go to **Settings** → **Notifications**
2. Open the provider you want to use, or click **"Add Provider"**
3. Tick the security events that provider should receive: **Web application firewall**, **Access list**, **Rate limit** and/or **CrowdSec**
4. Save

Every provider type can receive security events, including Discord, Slack, Gotify, Pushover, Ntfy, Pinglet, Apprise, Telegram, Custom Webhook, Web Push and Email. All four boxes start off. The boxes on each provider are the only control for security events.

**How alerts are grouped:** one client can cause many refusals in a short time, so Charon groups them:

- For Charon's own page, you get at most one notification per kind each minute.
- For your proxied sites, you get at most one notification per kind every 5 minutes.
- The next notification of that kind tells you how many more refusals happened since the last one, for example: "3 more of this kind since the last notification."

**Timing:** a box you tick starts working within a few seconds. If another provider already receives that kind, the new provider may wait up to one grouping period (1 minute for Charon's page, 5 minutes for proxied sites) before its first notification of that kind.

**Example message** (in the minimal template):

```text
Web application firewall blocked a request: The web application firewall blocked a request from 203.0.113.42 to example.com.
```

> **Providers that already have a box ticked:** a provider with a security event box ticked when you update Charon starts receiving that kind of notification. Nothing else needs to be set up, but review those boxes under **Settings** → **Notifications** so you know which providers will send alerts.

### Email Notifications

Email notifications send HTML-branded alerts directly to one or more email addresses using your SMTP server.

**Setup:**

1. Navigate to **Settings** → **SMTP** and configure your mail server connection
2. Go to **Settings** → **Notifications** and click **"Add Provider"**
3. Select **Email** as the service type
4. Enter one or more recipient email addresses
5. Configure notification triggers and save

Email notifications use built-in HTML templates with Charon branding — no JSON template editing is required.

### Why JSON Templates?

JSON templates give you complete control over notification formatting, allowing you to:

- **Customize appearance**: Use rich embeds, colors, and formatting
- **Add metadata**: Include custom fields, timestamps, and links
- **Optimize visibility**: Structure messages for better readability
- **Integrate seamlessly**: Match your team's existing notification styles

## Keeping Your Tokens and Passwords Safe

Anything secret you type into a notification provider is locked with your encryption key when `CHARON_ENCRYPTION_KEY` is set. That covers tokens, passwords, API keys, and the addresses that act like passwords, such as a Discord webhook address, an ntfy topic address, a plain webhook address, and a Pushover user key. The mail server password and Web Push subscription secrets are locked the same way. To learn how to set and change that key, see [Encryption Key Rotation](key-rotation.md).

Without that key, these values keep working exactly as you entered them. Charon writes one warning to its log at each start, with the number of values stored that way. Set the key and restart Charon to lock them.

**Secrets are never shown again.** Once you save a provider, Charon does not show its secret boxes again, even to an administrator. Instead, the box shows:

> **Saved. Leave blank to keep it.**

What to do when you edit a provider:

- **Leave the box empty** to keep the saved value.
- **Type a new value** to replace it.
- **Tick "Remove the saved value"**, if you see that box, to delete it.

### Changing Where a Provider Sends Alerts

If you change the server address of a provider, such as moving a self-hosted ntfy or Gotify server to a new address, Charon may ask you to enter its saved secrets again. This is on purpose. It stops a saved token or password from being sent to a new address you did not mean to trust. Charon will not save the change until you do one of these:

- Type each saved secret again, or
- Remove it with the **Remove the saved value** tick.

Changing a room, chat or channel ID does not ask again, because your secret still goes to the same server. For Gotify and ntfy, see [Server Address Checks and Saved Tokens](#server-address-checks-and-saved-tokens) for the exact messages.

### Before You Go Back to an Older Version

Charon can only read the newer protected settings with a version that knows about them. **Take a backup before you update, and keep it until you are sure you will not roll back** — if you do need to go back to an older version, restoring that backup is the quickest way to get every provider sending again, rather than re-entering each one by hand. If you update Charon and later roll back to an older version without a backup to restore, expect this:

- **Seven older provider types may stop sending.** Discord, Slack, Gotify, Custom Webhook, Telegram, Pushover and ntfy use the new protected form. The older version cannot read it, so those providers stop sending. They are not deleted. Upgrading again, or entering their details again on the older version, starts them sending.
- **Matrix, MQTT and Notifiarr providers stop sending** on the older version, because it does not know those types.
- **Encrypted Matrix providers** send nothing on the older version and can only be deleted. See [Encrypted Matrix Messages](#encrypted-matrix-messages).
- **Web Push:** have each device subscribe again after going back.
- **Mail server password:** enter it again.

> **For anyone scripting against the API:** on an older version, saving a Webhook provider with a blank address permanently erases its saved address. Always send the full address with every save. This is an edge case, and the Charon screens do not do it.

### Backups Made Before the Update

A backup taken **before** this update still stores your old addresses and passwords in the old, unprotected form. A backup made after the update stores them protected only if an encryption key is set (see [Keeping Your Tokens and Passwords Safe](#keeping-your-tokens-and-passwords-safe)) — without one, a newly saved value is stored as entered until a key is configured.

- Store old backups somewhere safe, such as an encrypted drive or a locked cabinet.
- Delete a backup you no longer need.
- If you turned on backup encryption, you still need its passphrase to open the backup.

## Configuration

### Basic Setup

1. Navigate to **Settings** → **Notifications**
2. Click **"Add Provider"**
3. Select your service type
4. Enter the webhook URL
5. Configure notification triggers
6. Save your provider

Every provider type is set up on this same page, including Gotify and its token. Charon accepts the token here and stores it locked with your encryption key when one is set.

> **Receivers on your own network:** By default, notifications cannot reach `localhost`, a home network address, or a Docker network name. A public HTTPS address works, and so does a Tailscale address over HTTPS. To reach a server on your own network over plain HTTP, an admin can turn on the switch described in [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

### Server Address Checks and Saved Tokens

Charon checks the server address of Gotify, ntfy and custom webhook providers when you save them. The check runs when you add a provider or change its address. Charon will not save the provider and shows a message if:

- The server name cannot be found, or the address is not allowed. A home network address is refused until an admin turns on the private-network switch below.
- The address has a `#` sign in it, followed by more text.
- For ntfy, the address does not end in a usable topic name. See [Ntfy](#ntfy) for the rules.
- The address has a `token`, `auth`, `apikey` or `api_key` setting after the `?` sign, such as `?token=...`. Remove that setting from the address. For Gotify and ntfy, type the token in the **Token** box instead.

Renaming a provider or turning it off does not check the address again, so you can still do those things on a provider that was saved earlier.

**Addresses are used exactly as you type them**

Charon does not change the address you enter for a webhook, Gotify, ntfy, Apprise or Pinglet provider. Gotify is the one exception when an alert is sent: if the address does not end in `/message`, Charon adds it, so `https://gotify.example.com` and `https://gotify.example.com/message` both work. The saved address stays as you typed it. Some addresses have special characters in them, such as a space. Those are written with a code that starts with `%`, such as `%20` for a space. Type that code **once**.

If you typed `%2520` instead, the code is wrong: it means a `%` sign followed by `20`, so the other server receives the text `%20` rather than a space. If you added an extra `%25` to fix a failed alert, change it back to the single code, for example from `%2520` to `%20`, then click **Send Test Notification**.

One exception: when an address also has a raw space or a non-ASCII character, a `%2F` code in it is sent as `/`. Write spaces and special characters in their encoded form too, such as `%20` for a space and `%C3%A9` for `é`.

**Changing the server address of a Gotify or ntfy provider**

- To keep the saved token, leave the **Token** box empty. Changing only the part after the server address, such as `/alerts`, keeps the token.
- To point the provider at a different server (a different `http` or `https`, host name or port), type the token again in the **Token** box, or tick **Remove the saved token**. If you do neither, Charon shows the message "Enter the token again, or remove it, when changing the server URL" and does not save.

**Removing a saved token**

1. On the edit form for a Gotify or ntfy provider, tick **Remove the saved token**.
2. Leave the **Token** box empty. It is locked while the box is ticked.
3. Click save.

### Notification Servers on Your Own Network

By default, Charon will not send notifications to addresses on your home network (such as `192.168.1.20`) or to services running in the same Docker setup as Charon. This keeps Charon from being tricked into reaching private services on your network. If you run your own notification server at home, such as Gotify, ntfy, a custom webhook receiver, a self-hosted Matrix server, an MQTT broker, a self-hosted Pinglet server, or a self-hosted Apprise server, you can allow it.

**Turn it on (admins only)**

1. Go to **Settings** → **Notifications**.
2. Find the **Private network servers** card below your providers.
3. Turn on **Allow notification servers on my private network**.

Only admins can change this switch. Other users can see it but cannot change it. Every change is saved to the audit log.

**What the switch allows**

- **Plain `http://`, `mqtt://` and `ws://` to your own network.** Once the switch is on, a server on your home network can use `http://`. This works only for addresses on your own network. Anything on the internet still needs `https://`, `mqtts://` or `wss://`.
- **Your home network ranges.** These include the `192.168.x.x`, `10.x.x.x` and `172.16.x.x` to `172.31.x.x` addresses that home routers hand out, plus Tailscale addresses (`100.64.x.x` to `100.127.x.x`).

**What stays blocked, even with the switch on**

- `localhost` and `127.0.0.1`, which point at the Charon machine itself.
- Link-local and cloud metadata addresses, such as `169.254.169.254`. Cloud providers use these for internal settings.
- Ports Charon keeps for its own internal use on this machine.
- Any other port below 1024 besides 80 and 443, such as `81`. This applies even to an address on your own network — use a higher port on your notification server if you can.
- Public internet addresses over plain `http://`.

Discord, Slack, Telegram, Pushover and Web Push are not affected by this switch.

**Examples**

- `http://192.168.1.20:8080` for a server on another computer in your home.
- `http://gotify:80` for a Gotify service in the same Docker setup as Charon, named `gotify`.
- `http://host.docker.internal:8080` for a server on the computer that runs Charon. This works only when that name points to an address on your own network.

**Self-signed certificates.** If your home server uses a self-signed certificate (one your computer does not recognize), `https://` will fail. Use `http://` for that server instead. Charon does not skip the certificate check.

**OrbStack and rootless Podman.** On these setups, `host.docker.internal` (OrbStack) or `host.containers.internal` (rootless Podman) points to an address that Charon always blocks, so it will not work. Use your host computer's own LAN IP address instead, such as `http://192.168.1.20:8080`.

### JSON Template Support

For JSON-based services (Discord, Slack, Gotify, and Custom Webhook), you can choose from three template options. Email uses its own built-in HTML templates and does not use JSON templates.

Discord, Slack and Telegram do not have a title field of their own, so Charon shows the title on the first line, with the message below it. A custom template that writes its own message text is sent exactly as written.

#### 1. Minimal Template (Default)

The essentials: message, title, time and event type.

```json
{
  "message": {{toJSON .Message}},
  "title": {{toJSON .Title}},
  "time": {{toJSON .Time}},
  "event": {{toJSON .EventType}}
}
```

**Use when:**

- You want low-noise notifications
- Space is limited (mobile notifications)
- Only essential info is needed

#### 2. Detailed Template

Everything in the minimal template, plus host and service details when the event has them:

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Message}},
  "time": {{toJSON .Time}},
  "event": {{toJSON .EventType}},
  "host": {{toJSON (index .Data "HostName")}},
  "host_ip": {{toJSON (index .Data "HostIP")}},
  "service_count": {{toJSON (index .Data "ServiceCount")}},
  "services": {{toJSON (index .Data "Services")}},
  "data": {{toJSON .Data}}
}
```

**Use when:**

- You need full event context
- Multiple team members review notifications
- Historical tracking is important

#### 3. Custom Template

Create your own template with complete control over structure and formatting.

**Use when:**

- Standard templates don't meet your needs
- You have specific formatting requirements
- Integrating with custom systems

Write your template in the box, then click **Preview** to see a sample, and **Send Test Notification** to check it. Charon checks the template when you save it, so a template that would break is refused with a message that explains the fix.

**Size and time limits for custom templates:**

- The template text may be up to **10 KB** (about 10,000 letters).
- The finished message may be up to **1 MB**.
- The template may run up to **100,000 loop steps** (repeats inside `{{range}}`).
- Each render must finish within **5 seconds**.
- Checking a template, which renders it for several sample events, must finish within **10 seconds** in total.

A template over one of these limits is refused when you save it, preview it or send a test. Charon shows this message: "The custom template is over a rendering limit. Templates may be up to 10 KB, render to at most 1 MB, run at most 100,000 loop steps, nest at most 100 levels and build at most 8 MB of text from function results. One render may take at most 5 seconds, and checking a template takes at most 10 seconds in total. Shorten the template or its loops, then try again". Most home setups never come close to these limits. If you hit one, shorten the text or remove the loop that repeats the most.

### Wrapping Values in toJSON

This rule applies to **custom** and **saved** templates for every JSON-based service on this page, including Apprise and Pinglet. Email does not use templates.

Every value you put into a template must be wrapped in `toJSON`, and you must leave out the quotes around it. `toJSON` adds the quotes for you and keeps the text safe when a message contains a quote, a backslash or a line break.

Right: the value is wrapped in `toJSON`, with no quotes around it.

```json
{
  "message": {{toJSON .Message}}
}
```

Wrong: Charon refuses this template, because a message with a quote or a line break would break the alert.

```json
{
  "message": "{{.Message}}"
}
```

Numbers need `toJSON` too, for example `{{toJSON (index .Data "ServiceCount")}}`. Charon refuses a number without it, because some alerts do not have that number.

### Saved Templates

A saved template is a template you write once and reuse. An administrator creates it under **External Templates** on the Notifications page, then chooses it in the **Template** list of any JSON-based provider. Email does not use saved templates.

- **One edit changes every provider that uses it.** Each provider always sends the saved template's current text.
- **A template in use cannot be deleted.** Charon lists the providers that use it. Change those providers to another template first, then delete it.
- **An edit that would stop a provider from sending is refused.** If your new text would break a provider that uses the template, Charon refuses the save and names those providers. Nothing is changed.
- **Every new template and every changed text is checked.** Charon refuses one that would not produce valid JSON or that breaks on a real alert, and it names the fix (see [Template Validation Errors](#template-validation-errors)).
- **A deleted template means the Minimal layout.** If a provider still points at a saved template that no longer exists, its alerts are sent with the Minimal layout until you choose another template.
- **Check your alerts after this update.** Before this update, a provider with a saved template sent the Minimal layout, or the old custom text if some was still stored on it. Now each one sends its saved template. Click **Send Test Notification** on each of those providers to see the new alert. This works for Web Push too, and reaches only your own subscribed browsers (see [Web Push](#web-push)).

## Service-Specific Examples

### Discord Webhooks

Discord supports rich embeds with colors, fields, and timestamps.

#### Basic Embed

```json
{
  "embeds": [{
    "title": {{toJSON .Title}},
    "description": {{toJSON .Message}},
    "color": 2326507,
    "timestamp": {{toJSON .Time}}
  }]
}
```

#### Advanced Embed with Fields

```json
{
  "username": "Charon Alerts",
  "avatar_url": "https://example.com/charon-icon.png",
  "embeds": [{
    "title": {{toJSON (printf "🚨 %s" .Title)}},
    "description": {{toJSON .Message}},
    "color": 2326507,
    "timestamp": {{toJSON .Time}},
    "fields": [
      {
        "name": "Event Type",
        "value": {{toJSON .EventType}},
        "inline": true
      }
    ],
    "footer": {
      "text": "Charon Notification System"
    }
  }]
}
```

**Available Discord Colors:**

- `2326507` - Blue (info)
- `15158332` - Red (error)
- `16776960` - Yellow (warning)
- `3066993` - Green (success)

### Slack Webhooks

Slack notifications send messages to a channel using an Incoming Webhook URL.

**Setup:**

1. In Slack, go to **[Your Apps](https://api.slack.com/apps)** → **Create New App** → **From scratch**
2. Under **Features**, select **Incoming Webhooks** and toggle it **on**
3. Click **"Add New Webhook to Workspace"** and choose the channel to post to
4. Copy the Webhook URL (it looks like `https://hooks.slack.com/services/T.../B.../...`)
5. In Charon, go to **Settings** → **Notifications** and click **"Add Provider"**
6. Select **Slack** as the service type
7. Paste your Webhook URL into the **Webhook URL** field. This is required. Charon will not save a Slack provider without it.
8. Optionally enter a channel display name (e.g., `#alerts`) for easy identification
9. Configure notification triggers and save

> **Security:** Your Webhook URL is stored securely and is never shown in API responses. The settings page only shows a `has_token: true` indicator, so your URL stays private even if someone gains read-only access to the API.

#### Basic Message

```json
{
  "text": {{toJSON (printf "%s: %s" .Title .Message)}}
}
```

#### Formatted Message with Context

```json
{
  "text": {{toJSON (printf "*%s*\n%s\n\n• Event: %s\n• Time: %s" .Title .Message .EventType .Time)}}
}
```

**Slack formatting tips:**

- Use `*bold*` for emphasis
- Use `\n` for line breaks
- Use `•` for bullet points
- Slack automatically linkifies URLs

### Pushover

Pushover delivers push notifications directly to your iOS, Android, or desktop devices.

**Setup:**

1. Create an account at [pushover.net](https://pushover.net) and install the Pushover app on your device
2. From your Pushover dashboard, copy your **User Key**
3. Create a new **Application/API Token** for Charon
4. In Charon, go to **Settings** → **Notifications** and click **"Add Provider"**
5. Select **Pushover** as the service type
6. Enter your **Application API Token** in the token field. This is required. Charon will not save a Pushover provider without it.
7. Enter your **User Key** in the User Key field
8. Configure notification triggers and save

> **Security:** Your Application API Token is stored securely and is never shown in API responses.

#### Basic Message

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Message}}
}
```

#### Message with Priority

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Message}},
  "priority": 1
}
```

**Pushover priority levels:**

- `-2` - Lowest (no sound or vibration)
- `-1` - Low (quiet)
- `0` - Normal (default)
- `1` - High (delivered even during quiet hours)

> **Note:** Emergency priority (`2`) is not supported and will be rejected with a clear error.

### Ntfy

Ntfy delivers push notifications to your phone or desktop, through the free ntfy app. Works with the free hosted service at [ntfy.sh](https://ntfy.sh) or your own self-hosted ntfy server.

**Setup:**

1. Pick a topic name (or use an existing one) on [ntfy.sh](https://ntfy.sh) or your self-hosted server. A topic is a channel name, such as `charon-alerts`.
2. In Charon, go to **Settings** → **Notifications** and click **"Add Provider"**
3. Select **Ntfy** as the service type
4. Enter your **Topic URL**. It must end in your topic name, for example `https://ntfy.sh/charon-alerts` or `https://ntfy.example.com/charon-alerts`
5. (Optional) Add an access token if your topic requires authentication
6. Configure notification triggers and save

If your ntfy server runs on your own network, an admin must turn on the **Private network servers** switch first. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

> **Security:** Your access token is stored securely and is never shown in API responses.

#### The Topic URL Rules

- **Easiest:** put the topic name at the end of the Topic URL, and leave `topic` out of your template. The name in the address is the one Charon uses.
- **Topic set in the template:** if your template has its own `topic` line, the Topic URL must be only the server address, such as `https://ntfy.example.com/`, or end in a `/`, such as `https://ntfy.example.com/alerts/`. Without the `/`, the last part of the address is read as the topic name. For example, with the Topic URL `https://ntfy.example.com/alerts` and a template `topic` of `charon`, the alert goes to `alerts`, not `charon`. Charon accepts this save, so check the topic in Preview.
- **Topic name rules:** letters, numbers, `-` and `_` only, up to 64 characters.
- **Old `/publish` addresses no longer work.** If your address ends in `/publish`, such as `https://ntfy.example.com/charon-alerts/publish`, delete `/publish`.

Charon checks the Topic URL when you save. It refuses a save, and Send Test, if the address does not give a usable topic. Preview uses the Topic URL you typed, so the topic it shows is the one that will be used.

#### Basic Message

Use with the Topic URL `https://ntfy.sh/charon-alerts`:

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Message}}
}
```

#### Message with Priority and Tags

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Message}},
  "priority": 4,
  "tags": ["rotating_light"]
}
```

#### Fields Ntfy Accepts

- `message` (required): the alert text. It must be text, not a number.
- `title`: the heading. Titles longer than 1024 bytes are cut short.
- `priority`: how urgent the alert is. `1` is Min, `2` Low, `3` Default, `4` High and `5` Max (urgent). Any other number is left out.
- `tags`: a list of short words, such as `["rotating_light"]`. Tags past about 512 bytes in total are left out.
- `click`: a web address to open when the alert is tapped.
- `icon`: a web address of a picture. It must start with `http://` or `https://`.
- `markdown`: `true` to show the message as formatted text.
- `topic`: used only when the Topic URL has no topic name.

Other fields, such as `time`, `event` and `data`, are not sent to ntfy. A field with the wrong kind of value, such as text where a number belongs, is left out.

**No longer sent in a custom template:** action buttons (`actions`), attachments (`attach`, `filename`), delayed delivery (`delay`), `email` and `call`. Charon does not send these any more. They did work before this update for people whose Topic URL was the server root and whose template set `topic`. If you used them, they will stop working after the update.

A `message` that is a number or an object is refused when you save. It must be plain text.

#### Detailed Is the Same as Minimal for Ntfy

For ntfy, **Detailed sends exactly the same alert as Minimal**. ntfy shows only the title and message, so the extra fields that Detailed adds are not sent. Most alerts already name the host and services in the message. Monitor IDs and links are not sent, and for a single service the host name is not sent either. To keep those details, write a custom template that adds them to `message`.

#### Long Messages

ntfy's default limit is 4,096 bytes, which is about 4,000 plain letters. Accented letters and emoji take more room. A longer alert is sent a different way, and only works if:

- The ntfy server must have **attachments turned on**. Ask whoever runs the ntfy server.
- The alert then shows as a file (`attachment.txt`) that holds the text, not as a normal message. The server deletes that file after a while, often a few hours.
- The alert's title and tags then travel inside the web address. That address can appear in the access logs of your ntfy server or of a proxy in front of it.
- To keep alerts short, use a custom template that sends only the title as the message:

```json
{
  "title": {{toJSON .Title}},
  "message": {{toJSON .Title}}
}
```

#### Settings in the Address That Are Ignored

Charon removes these settings if you add them after the `?` in the Topic URL: `message`, `m`, `x-message`, `template`, `tpl`, `x-template`, `filename`, `file`, `f` and `x-filename`. Put the message and template in your template instead. If the address turns on ntfy's templating, any setting in it that contains `{{` is ignored too.

#### Proxy or Firewall

If a proxy or firewall sits in front of ntfy, it must allow POST requests to the server address (for example `https://ntfy.example.com/`) as well as to the topic address (`https://ntfy.example.com/charon-alerts`). If your server sits under a sub-path, such as `https://example.com/ntfy/`, allow that sub-path too. A rule that allows only the topic address stops alerts from arriving.

#### After Updating Charon

Click **Send Test Notification** on each ntfy provider. A provider whose address does not give a usable topic cannot send, and Send Test shows why. Charon also writes a warning at start-up, `ntfy server URL has no usable topic`, for each such provider that is switched on. It does not turn the provider off, so fix the Topic URL and save.

If an alert is rejected with error 403 or 404 after the update, your proxy may allow only the topic address. Allow the server address too, as described in [Proxy or Firewall](#proxy-or-firewall).

### Matrix

Matrix is an open chat system. Charon can post alerts into a Matrix room, which is a chat room you or your team already use. Matrix is **off by default**. An administrator turns it on under [Provider types](#turning-a-provider-type-on-or-off).

> **Important:** Alerts sent with the basic Matrix setup below are **not** encrypted. Anyone who runs your Matrix server can read them. To lock them so only the people you choose can read them, use [Encrypted Matrix Messages](#encrypted-matrix-messages) instead.

If your Matrix server runs on your home network, an admin must first turn on the **Private network servers** switch. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

**What you need before you start**

1. A Matrix account, and the address of your Matrix server (the address you use to sign in, such as `https://matrix.example.org`).
2. An **access token** for that account. This is a long secret code your Matrix app can show you, usually in its advanced or security settings. Treat it like a password. Charon will not show it again after you save.
3. The **room ID** of the room that should receive alerts. In most Matrix apps, this is in the room's advanced settings. It starts with `!`.

**Connect Matrix in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Select **Matrix** as the service type
3. Enter a **Name**, such as "Team chat alerts"
4. Enter your Matrix server address, the access token and the room ID
5. Tick the events you want sent, then click **Save**
6. Click **Send Test Notification** to check the test message appears in your room

### Encrypted Matrix Messages

> **Experimental.** This feature is new. It has only been tried against **Synapse**, a common Matrix server program. If you run a different server, test it with a room you do not need before you rely on it.

Normally, your Matrix server can read every alert Charon posts. With encryption turned on, Charon locks each alert before it sends it. Only the people on your list, and the bot's own devices, get the key to unlock it. Your server still passes the message along, but it cannot read what is inside.

Think of it like a sealed envelope. The post office can see who sent it, who it is for, when it was sent and roughly how thick it is, but not what is written inside.

**What you need before you start**

- A Matrix server you run or manage, and an admin account on it (or a way to create accounts).
- **Element**, the Matrix app. You will use the web version in your browser.
- A terminal window, for one command. On Mac or Linux, use the Terminal app. On Windows, use Git Bash or WSL.
- An encryption key for Charon already set up. See [Encryption Key Rotation](key-rotation.md). Charon refuses to turn encryption on without one.
- Each encrypted provider needs **its own** bot account login. Two providers cannot share one login.

**Step 1: Make a bot account**

Create a new account on your Matrix server just for Charon, such as `alerts-bot`. Do not use your own account. Then, in Element signed in as your own account, invite the bot to the room that should receive alerts. Sign in to Element as the bot and accept the invitation.

The room itself must have encryption turned on. If it does not, open the room's settings in Element and turn it on there. A room that is encrypted cannot be switched back.

**Step 2: Create a recovery key**

Still in Element, signed in as the bot, click **"Create recovery key"**. Element shows you a long key. Copy it and save it in a password manager. Charon asks for it once in Step 6 and does not keep it. Element may word these buttons slightly differently, depending on its version.

**Step 3: Get a new access token**

Do not copy the token from Element. Charon needs its own token, which makes a separate device for the bot.

1. Create a file named `login.json` with this text. Replace the three placeholder values: your server address, the bot's name (without the `@` and server part), and the bot's password.

   ```json
   {
     "type": "m.login.password",
     "identifier": {"type": "m.id.user", "user": "alerts-bot"},
     "password": "the bot account's password",
     "initial_device_display_name": "Charon"
   }
   ```

2. In your terminal, run this command. Replace `https://matrix.example.org` with your server address.

   ```sh
   curl -sS https://matrix.example.org/_matrix/client/v3/login -H 'Content-Type: application/json' -d @login.json
   ```

3. The answer contains a long value named `access_token`. Copy that value, without the quote marks. This is the token you will paste into Charon.
4. **Delete the `login.json` file right away.** It holds the bot's password.

Each encrypted provider needs its own token. If you add a second encrypted provider, repeat this step with a new login.

**Step 4: Remove the Element session**

Element is the browser session you used in Steps 1 and 2. Remove it so that Element stops receiving the room keys, which would defeat the lock. Open the bot's sessions list in Element's settings (under Security or Sessions), find the Element session and click **"Remove this device"**. The bot's recovery key setup stays on its account, so Charon can still use it. Element may word these options slightly differently, depending on its version.

**Step 5: Add the provider in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**, then select **Matrix**.
2. Enter a **Name**, your server address, the room ID and the new access token from Step 3.
3. Tick **"Encrypt messages (Experimental)"**.
4. Under **"Who may read the alerts"**, type each person's Matrix ID on its own line, such as `@alice:example.org`. You need at least one person, and you can list up to 100.
5. Choose what happens when a message cannot be encrypted (see below).
6. Click **Save**. The form stays open and says **"Now set up encryption below."**

**Step 6: Set up encryption**

1. In the **Set up encryption** box, paste the recovery key from Step 2.
2. Click **"Set up"**. The status changes from **Not set up yet** to **Ready**. The button is greyed out while you have unsaved changes, so click **Save** first.
3. Click **Send Test Notification** to check a test alert reaches the room, and that the people on your list can read it.

If you change the token or the server address later, press **Set up** again. If the bot's device is unchanged, you can leave the recovery key box empty, and Charon only checks the earlier setup.

**Before a person can read alerts**

Each person on your list must **verify** their Matrix device in Element. Charon gives the key only to verified devices. Anyone who is not ready appears under **"People who did not get the last message"** in the provider's panel, with a reason:

| What the panel says | What it means | What to do |
| --- | --- | --- |
| device not verified | This person's device is not verified. | Ask them to verify their device in Element. |
| identity changed | This person's identity is different from the one Charon saw before. | Check that the change is genuine, then click **"Trust again"** and confirm. |
| device key changed | One of this person's devices has new keys. | Check that it is genuine, then click **"Trust again"** and confirm. |
| not in the list of people who may read | This person is not on your list. | Add them to the list and save, if they should read alerts. |
| too many devices | This person has more devices than Charon can handle. | Remove devices they no longer use in Element. |
| could not get the key | Charon could not get a key for this person. | Ask them to check their devices in Element, then try a test. |

**Start over.** If the panel reports a problem with the saved setup that a normal setup cannot fix, a **"Start over"** button appears. It drops every identity Charon has remembered, so Charon trusts whatever identity each person shows next. It needs the recovery key. Only use it when you understand that trade-off, and confirm the dialog.

Start over needs a bot device that has not been set up before, so get a new token first:

- **"The stored encryption data cannot be opened":** first check that Charon still has the same encryption key. If the key is right, create a new token (Step 3), save it, click **"Set up"**, then click **"Start over"**.
- **"This access token belongs to a different device":** create a new token (Step 3), save it and click **"Set up"**. If the same message appears again, click **"Start over"**.

If you click **"Start over"** with the token that is already set up, Charon refuses and keeps what it has remembered.

**If a message cannot be encrypted**

Choose one of three options for each provider. The default is the second one.

| Choice | What Charon sends | Trade-off |
| --- | --- | --- |
| **Don't send** | Nothing is posted. The alert is kept in Charon only. | Nothing reaches the room, so people may miss the alert. |
| **Send a short notice without details** (recommended) | One fixed line: "Charon has a new alert that could not be encrypted. Open Charon to read it." | Your server learns that an alert happened, but not what it says. |
| **Send the whole alert without encryption** | The full alert, in plain text. | Your server and everyone in the room can read it. Your server could also cause encryption to fail on purpose, then read the alert. This choice needs you to tick **"I understand"**. Use it only if you accept that risk. |

A few things to know:

- Until setup is confirmed with **Ready**, the full unencrypted choice sends the short notice instead. This stops a half-finished setup from leaking alert details. The same happens when the bot's security keys change later, until you click **"Set up"** again.
- If your Matrix server is down, the fallback fails too. Charon tries once and records that nothing reached the room.
- The notice is sent at most once every 5 minutes for each provider.

**Alerts that could not be encrypted**

When an alert cannot be encrypted, or is held back because the provider's settings changed while it was waiting, Charon records it in its own notification list (the bell icon), titled **"Alert not encrypted"** with the provider's name. The record shows the alert, the reason, and what was sent (nothing, the short notice, or the full alert).

- Charon keeps about **60 records per provider per hour**. After that, it adds one line saying how many more could not be recorded.
- Charon keeps only the **newest 200 records in total**, across all providers. A provider that fails often can push out records from your other providers. Older records are removed for good.
- Records of **security alerts** show client addresses, so only admins can see them.

**What your Matrix server still sees**

Encryption hides the contents of an alert, not everything about it. Your server can still see:

- who sent the message (the bot's account),
- which room it went to,
- when it was sent,
- roughly how big it was.

**Changing who can read alerts**

- **Removing a person** from the list stops them getting the key for new alerts. An alert that had already started encrypting may still reach them. This window ends within a minute.
- **Changing only the room ID** does not stop an alert that is already waiting. It goes to the **old room**, still encrypted.
- **Turning encryption off** asks you to confirm. After you save, alerts are sent without encryption, and your server can read them.
- **Deleting the provider** removes its saved setup. Charon does not log the bot's device out of Matrix. To stop that device, sign in to Element as the bot, open the sessions list and click **"Remove this device"** for the device named **Charon**.

**Backups, restores and going back to an older Charon**

- **Restoring an older backup** brings back the older setup. Anything Charon learned about people after the backup is forgotten: it trusts the identity that someone it first saw after the backup shows next, and you may need to repeat a **"Trust again"** you did since then. If the bot's device no longer exists, create a new token (Step 3), save it and click **"Set up"**. If the panel says the token belongs to a different device, click **"Start over"**.
- A backup only works with the same encryption key that was set when it was made. See [Backup & Restore](backup-restore.md).
- **Going back to an older Charon:** an older version cannot edit or turn off an encrypted Matrix provider, and it **sends nothing** for it. You can only delete it. Also, an older version ignores the admin-only setting for alert records, so **records of security alerts become visible to everyone who can sign in**. Charon has no button to delete these records, so keep this in mind before you go back.

### MQTT

> **Experimental.** This feature is new and has only been tried against **Mosquitto**, a common broker. Click **Send Test Notification** and check that the message arrives before you rely on it.

MQTT is how many smart home tools, such as Home Assistant, pass messages to each other. A program called a **broker** (Mosquitto is a common one) sits in the middle: Charon posts each alert to a **topic** on the broker, and anything listening to that topic gets it. MQTT is **off by default**. An administrator turns it on under [Provider types](#turning-a-provider-type-on-or-off).

If your broker runs on your home network, an admin must first turn on the **Private network servers** switch. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

**Connect MQTT in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Select **MQTT** as the service type
3. Enter the **Broker URL** (see below) and a **Topic**, such as `home/charon`. The topic cannot contain `+` or `#`.
4. Enter the user name and password, if your broker needs them
5. Tick the events you want sent, then click **Save**
6. Click **Send Test Notification** and check that the message arrives

**The broker URL**

| Starts with | What it is | Port when you leave it out | Where it works |
| --- | --- | --- | --- |
| `mqtts://` | Secure MQTT | 8883 | Anywhere |
| `wss://` | Secure MQTT over WebSocket | 443 | Anywhere |
| `mqtt://` | MQTT without protection | 1883 | Your private network only |
| `ws://` | WebSocket without protection | 80 | Your private network only |

For example, `mqtt://192.168.1.20` reaches a broker in your home. A WebSocket address often needs a path at the end, such as `ws://192.168.1.20:9001/mqtt`. With `mqtt://` and `ws://`, anyone on your network who can watch the traffic can read the password and the alerts, so use `mqtts://` if your broker offers it.

**Advanced options**

- **Quality of service:** `1` (the default) waits until the broker confirms the alert. `0` sends it without waiting.
- **Retain:** the broker keeps the last alert and gives it to anything that starts listening later.
- **Client ID:** leave this empty unless your broker asks for one. With a fixed one, two alerts sent at the same moment can disconnect each other.
- **CA certificate:** paste your broker's CA certificate here if it uses one you made yourself. Charon then trusts only that one for this provider.

If you change the broker or its CA certificate, Charon asks for the saved password again. Changing only the topic does not.

If a test succeeds but nothing arrives, check that the user may publish to that topic. Some brokers, Mosquitto included, confirm a message they are not allowed to pass on. Others close the connection, and the test then says the broker did not confirm the message.

### Notifiarr

Notifiarr is a third-party notification service with its own account. Charon can send alerts to it.

> **Note:** Notifiarr is a newer, less battle-tested option. The Charon team has not yet confirmed its delivery against a live Notifiarr account. If your alerts do not arrive, click **Send Test Notification** first, and check your Notifiarr account for any problems. Notifiarr is also **off by default** until an administrator turns it on.

**What you need before you start**

1. A Notifiarr account.
2. Your Notifiarr **API key**, from your account's settings page. Treat it like a password.
3. The **channel ID** where alerts should appear, from Notifiarr.

**Connect Notifiarr in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Select **Notifiarr** as the service type
3. Enter a **Name**, then the API key and channel ID
4. Tick the events you want sent, then click **Save**
5. Click **Send Test Notification** on the Notifiarr row

### Trigv

Trigv is a third-party push notification service with its own account. Trigv is **off by default**. An administrator turns it on under [Provider types](#turning-a-provider-type-on-or-off).

**What you need first**

1. A Trigv account and a channel for your alerts.
2. The channel's **slug** (its short name). Capital and small letters matter.
3. A Trigv **API key** that is allowed to publish (the `events:write` scope). Treat it like a password.

**Connect Trigv in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Select **Trigv** as the service type
3. Enter the channel slug and the API key
4. Save, then click **Send Test Notification** on the Trigv row

### Pinglet

Pinglet sends alerts to your phone through the Pinglet service at [pinglet.dev](https://pinglet.dev). Think of it as a mailbox: Charon drops each alert into a **topic** (a named mailbox you choose), and Pinglet delivers it to you.

**Step 1: Get your Pinglet details**

1. Go to [pinglet.dev](https://pinglet.dev) and create an account.
2. Choose a **namespace**. This is your account's name on Pinglet, like `acme` in `pinglet.dev/acme/alerts`.
3. Choose a **topic**. This is the mailbox name for these alerts, like `alerts`. Use only lower-case letters, numbers, `-` or `_`, up to 32 characters. The first letter and the last letter must be a letter or number. Pinglet creates the topic the first time Charon sends an alert.
4. Create an **API key** in your Pinglet account. An API key is a password that lets Charon post to your topic. Copy it before you leave the page.

**Step 2: Connect Pinglet in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Under **Provider Type**, select **Pinglet**
3. Enter a **Name** (any label, such as "Phone alerts")
4. Enter your **Namespace** and **Topic**
5. Paste your **API key** into the **API key** box. Charon keeps it hidden and never shows it again.
6. Tick the events you want sent to Pinglet, then click **Save**

**Step 3: Send a test**

Click **Send Test Notification** on the Pinglet row. If the test message reaches your phone, you're all set.

#### Advanced options

Open the closed **Advanced** section on the form to change these. You can leave them alone to start.

- **Priority:** how urgent the alert feels. Choose **Default**, **Silent**, **Normal** or **Urgent**.
- **Level:** the kind of alert. Choose **Default**, **Info**, **Success**, **Warning** or **Error**.
- **Custom server URL:** leave this blank to use pinglet.dev. Only fill it in if Pinglet tells you to. If your own Pinglet server is on your home network, an admin must first turn on the switch described in [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

> **Important:** If you change the Custom server URL, Charon asks you to enter the API key again before you can save. This keeps your key from being sent to an address you didn't type in on purpose.

#### Message templates

For Pinglet, Charon offers two built-in templates, **Minimal** and **Detailed**. Minimal sends the title and message. Detailed also adds the host name, host IP address and service count.

> **Note:** Detailed puts its extra details in a `data` field. That field may need a Pinglet Pro account. Free accounts may ignore it or reject the message. If you write your own **custom** template, it must include `"message"`. It may also set `"priority"` or `"level"`, using lower-case values such as `"urgent"` or `"warning"`.

Charon checks a custom Pinglet template before every alert. If the message would not be one that Pinglet accepts, Charon does not send that alert, and it writes an error to the log with the provider's name. Use **Send Test Notification** after you change a custom template, so you know it works before a real alert needs it.

#### Pinglet troubleshooting

**Message:** `Provider rejected authentication. Verify your credentials`

**Solution:** Your API key is wrong, or it was deleted in Pinglet. Create a new API key in your Pinglet account, then edit the provider in Charon and enter the new key.

**Message:** `Pinglet settings are invalid. Edit the provider and check the namespace, topic, API key, server URL and template`

**Solution:** Check each field against the rules in Step 1. A topic must follow the lower-case rule, and a namespace may not contain spaces. If you use a custom template, make sure it includes `"message"`.

#### Going back to an older version of Charon

If you go back to a Charon version that doesn't know about Pinglet, your Pinglet providers stop sending and show as not supported. They are not deleted. Upgrading again usually restarts sending on its own. If a provider shows as disabled after you upgrade, turn it back on yourself.

#### Pinglet notes for administrators

An administrator can turn Pinglet off for everyone on the Provider types screen. See [Turning a Provider Type On or Off](#turning-a-provider-type-on-or-off). Charon checks the switch before every send, so no restart is needed. While it is off, **Send Test** refuses to send too.

### Apprise

Apprise is not built into Charon. You need your own **Apprise API server**, a free program you run yourself that forwards messages to many services, such as Discord, email and Matrix. Think of it as a post office: Charon hands each alert to your Apprise server, and the server delivers it to the destinations you saved there. Find the program at [github.com/caronc/apprise-api](https://github.com/caronc/apprise-api).

**Step 1: Set up your Apprise server**

1. Run your Apprise API server. It listens on port `8000` by default.
2. Open the server's page and save your destinations (for example, your Discord channel or your email address) under a **config key**. A config key is a short name for that saved set of destinations, such as `alerts`. Use only letters, numbers, `_` or `-`, up to 128 characters.
3. Optional: turn on **Basic Auth** on the server, which asks for a username and password. See [Basic Auth](#basic-auth-for-apprise) below.
4. Write down the server's address, such as `http://192.168.1.20:8000`, and your config key.

| On your Apprise server | In Charon |
| --- | --- |
| The running server and its address | **Server URL** |
| Your destinations, their logins and their tags, saved under one config key | **Config key** |
| Which destinations carry which tag | Optional **Tag** filter |
| Basic Auth username and password, if you turned it on | Optional **Basic Auth** username and password |
| Nothing else | Message type, format and template, and which Charon events go to this provider |

**Step 2: Connect Apprise in Charon**

1. Go to **Settings** → **Notifications** and click **"Add Provider"**
2. Under **Provider Type**, select **Apprise**
3. Enter a **Name** (any label, such as "Home alerts")
4. Enter your **Server URL** and **Config key**
5. Optional: enter a **Tag** (see [Tags](#tags-for-apprise) below) and your Basic Auth username and password
6. Tick the events you want sent to Apprise, then click **Save**

**Step 3: Send a test**

Click **Send Test Notification** on the Apprise row. If the test message reaches your destination, you're all set.

> **Your server must be reachable from Charon.** If your Apprise server runs on your home network or in the same Docker setup as Charon, an admin must first turn on the switch described in [Notification Servers on Your Own Network](#notification-servers-on-your-own-network). Charon uses plain `http://` only for addresses on your own network. Anything on the internet needs `https://`.

#### Tags for Apprise

A **tag** is a label you attach to destinations on your Apprise server, such as `dev` or `after-hours`. The tag in Charon chooses which of those destinations receive the message.

- **A comma means OR.** `dev, qa` notifies destinations tagged `dev` **or** `qa`.
- **A space means AND.** `devops after-hours` notifies only destinations tagged **both** `devops` **and** `after-hours`. A `+` works the same way as a space.
- **No tag means only untagged destinations.** If you leave the tag blank, only destinations that have no tag are notified. This holds unless a custom template sets a tag (see below).

A tag you enter in Charon **replaces** any `tag` set in a custom template. Leave the tag blank if you want the template to choose.

If no destination matches your tag, your Apprise server reports an error. See [Apprise troubleshooting](#apprise-troubleshooting).

#### Basic Auth for Apprise

Basic Auth is a username and password that your Apprise server checks before it accepts a message. Turn it on in your Apprise server's settings, then enter the same username and password in Charon.

> **Important:** Charon sends Basic Auth details over plain `http://` **without encryption**. Anyone on the same network who can see the traffic could read them. Use Basic Auth over `http://` only on a network you trust. For a server on the internet, use an `https://` address.

> **Treat the config key like a password.** When Basic Auth is turned off on your Apprise server, anyone who can reach that server and knows the config key can send messages through it. They can also read the destinations saved under that key, including their passwords. Don't share the config key, and turn on Basic Auth if other people can reach your server.

#### Advanced options

Open the closed **Advanced** section on the form to change these. You can leave them alone to start.

- **Message type:** the kind of message. Choose **Info**, **Success**, **Warning** or **Failure**. Leave it blank to let your Apprise server decide.
- **Format:** how the text is shown. Choose **Text**, **Markdown** or **HTML**. Leave it blank to let your Apprise server decide.
- **Template:** how the message is built. See [Message templates](#message-templates-for-apprise) below.

#### Message templates for Apprise

Apprise has three template choices. **Minimal** and **Detailed** send the same thing: the message and the title. Apprise then shows it however each destination likes. Choose **Custom** to write your own.

A custom template must include `"body"`, which is the text of the message. It may also include `"title"`, `"type"`, `"format"`, `"tag"` and `"template"`. Charon refuses any other field.

`"template"` fills in `${NAME}` markers in a configuration saved on the Apprise server. Most people do not need it.

**Every value you insert must use `toJSON`.** This keeps the text safe inside the message, so a stray quote or brace cannot break the message or add extra fields. See [Wrapping Values in toJSON](#wrapping-values-in-tojson).

Right:

```json
"body": {{toJSON .Message}}
```

Wrong (Charon refuses this, so do not copy it):

```json
"body": "{{.Message}}"
```

Charon checks each custom message right before it is sent. If the template would produce anything other than the allowed fields, Charon refuses to send that message and logs only the provider's name.

#### Apprise troubleshooting

**Message:** `Provider rejected authentication. Verify your credentials`

**Solution:** Your Basic Auth username or password is wrong, or Basic Auth is turned on and you left it blank in Charon. Check both on your Apprise server, then edit the provider in Charon and enter them again.

**Message:** `Your Apprise server has no configuration saved under this key. Check the config key`

**Solution:** Nothing is saved on your Apprise server under the config key you entered. Open your Apprise server, check the spelling and capitals of the key, then edit the provider in Charon.

**Message:** `Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag`

**Solution:** Either one of your destinations failed (for example, a wrong password for Discord or email), or no destination has the tag you entered. Check the Apprise server's logs. Then check the tag against the tags on your destinations, or leave the tag blank to test with only untagged destinations.

**Message:** `This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.`

**Solution:** An admin must turn on the **Private network servers** switch on the Notifications page. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

**Message:** `The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template`

**Solution:** Edit your custom template. Make sure every inserted value uses `toJSON`, and that the template has only the allowed fields. Compare it with the right example above.

**Message:** `Apprise settings are invalid. Edit the provider and check the server URL, config key, type, format and template`

**Solution:** Check each field against Step 1. The config key may use only letters, numbers, `_` or `-`. Type and format must be one of the choices in the Advanced section, and the template must be Minimal, Detailed or Custom.

#### Going back to an older version of Charon

If you go back to a Charon version that doesn't know about Apprise, your Apprise providers stop sending and show as not supported. They are not deleted. Upgrading again usually restarts sending on its own. If a provider shows as disabled after you upgrade, turn it back on yourself.

#### Apprise notes for administrators

An administrator can turn Apprise off for everyone on the Provider types screen. See [Turning a Provider Type On or Off](#turning-a-provider-type-on-or-off). Charon checks the switch before every real alert it sends, so no restart is needed. While it is off, **Send Test Notification** refuses to send too, so a test will not reach your Apprise server.

Charon waits up to 30 seconds for your Apprise server to answer. It tries again, up to three times in total, only if it could not connect or the server said it was too busy. It does not repeat a send that timed out or failed on the server, because that could deliver the alert twice.

### Web Push

Web Push sends alerts straight to your phone or computer as a native notification — the same kind of pop-up you get from any app — with nothing to install and no third-party account to sign up for. It works right in your browser.

Web Push has two steps: an administrator turns it on for the whole Charon instance (once), and then each person subscribes their own individual devices.

#### Step 1: Turn on Web Push (admin, once)

1. Go to **Settings** → **Notifications**
2. Find the **Web Push** card
3. Enter a **Name** (any label you like, e.g. "Browser Push")
4. Enter a **Contact URI** — this is just a contact address (an email like `mailto:admin@example.com`, or a webpage like `https://example.com`) that the browser's push service may use to reach you if something goes wrong. It's not shown to anyone else.
5. Click **Provision Web Push**

That's it — Web Push is now available for everyone who can manage Charon (administrators and regular users) to subscribe to.

> **Note:** This only needs to happen once. There's currently no way to regenerate these keys later — doing so would silently disconnect every device that has already subscribed — so treat this as a one-time setup step rather than something to redo.

#### Step 2: Subscribe your device (every user, on every device)

Once Web Push is turned on, anyone who can manage Charon — administrators and regular users, but not accounts that only get access to your sites through Charon — can subscribe their own browser:

1. Go to **Settings** → **Notifications**
2. In the **Web Push** card, click **Enable push notifications on this device**
3. Your browser will show a permission prompt — click **Allow**
4. Your device now appears in the **Subscribed devices** list, and you'll start receiving alerts there

Alerts go only to accounts that are currently active and can manage Charon. If an account is turned off and later turned back on, it starts receiving alerts again on the devices it had saved.

**What "per-device" means:** each browser you enable this on is its own independent subscription. If you enable it on your phone's browser and your laptop's browser, both receive alerts — turning one off doesn't affect the other. If you switch to a different browser, or clear your browser's site data, that subscription is gone and you'll need to click **Enable push notifications on this device** again from the new browser.

To stop receiving alerts on a device, find it in the **Subscribed devices** list and click the trash icon next to it.

#### Send a test to your devices

An administrator can click **Send Test** on the Web Push row of the provider list (the paper-plane button on the right). The test goes only to the browsers subscribed under the account that clicked it. Other people's devices receive nothing.

If that account has no subscribed browser, Charon answers `No Web Push device is subscribed for your account`. To fix it, open Charon in the browser you want to test, click **Enable push notifications on this device**, and then click **Send Test** again.

#### Troubleshooting: no permission prompt appeared

If clicking **Enable push notifications on this device** doesn't show a permission prompt, your browser or operating system is blocking notifications at the system level — this happens outside Charon and isn't something Charon controls. Check your browser's site settings and your operating system's notification settings to make sure notifications aren't already blocked for this site.

## Turning a Provider Type On or Off

A **provider type** is a kind of service you can send alerts to, such as Discord, Slack or Matrix. Each type has an on/off switch for your whole Charon. Only administrators can change these switches.

### Where to Find It

1. Go to **Settings** → **Notifications**
2. Click **"Manage provider types"**
3. Use the search box to find a type by its name, its type, or its category, such as **Chat** or **DevOps**. The list may grow over time, so search is the quickest way to find one.
4. Click the switch next to a type to turn it on or off

The screen also shows how many saved providers use each type. A new type that arrives with an update always starts **off**, so nothing starts sending without you choosing it. Matrix, MQTT and Notifiarr start off for this reason.

### What Happens When You Switch a Type Off

If the type has saved providers, Charon first asks you to confirm. The question names the type and says how many saved providers will stop sending, for example: "Switch off Discord? 2 saved providers will stop sending. They are kept and can send again when you switch this back on."

- **Your providers are kept.** Their names, addresses and secrets stay saved. Nothing is deleted.
- **They stop sending.** No alerts go to any provider of that type, including its **Send Test Notification** button, which refuses to send and tells you the type is switched off.
- **You cannot add a new provider** of that type while it is off. Charon tells you to switch it on first.
- **Switching it back on resumes sending** with nothing lost. You do not need to enter anything again.

No update turns a type on or off for you.

**Not getting alerts?** Check this screen first. If the type's switch is off, its providers send nothing. See also [Notification Not Received](#notification-not-received).

**Who can use this screen:** only administrators.

## Planned Provider Expansion

Additional providers are planned for later staged
releases. This page will be expanded as each provider is validated and released.

A service Charon does not support directly can usually still be reached through your own Apprise server, which already knows how to send to many popular services. See [Apprise](#apprise).

## Template Variables

JSON templates can use these variables:

| Variable | Description | Example |
| ---------- | ------------- | --------- |
| `{{toJSON .Title}}` | Event title | "Proxy Host Created" |
| `{{toJSON .Message}}` | Event message and details | "A new proxy host was successfully created." |
| `{{toJSON .EventType}}` | Type of event | `proxy_host`, `remote_server`, `domain`, `cert`, `cert_expiry`, `uptime` |
| `{{toJSON .Time}}` | When the notification was sent | "2025-12-24T10:30:00Z" |

Wrap a value in `toJSON`, as in `{{toJSON .Message}}`, and leave out the surrounding quotes. `toJSON` adds them and keeps the result valid when a message contains quotes or several lines.

Use only the names listed on this page. Charon checks a custom template against sample alerts when you save it or test it, so a template that would break is refused.

### Uptime "Down" Details

Uptime alerts about services going down also carry these details. Other events leave them empty (`null`).

| Variable | Description |
| ---------- | ------------- |
| `{{toJSON (index .Data "HostName")}}` | Name of the affected host |
| `{{toJSON (index .Data "HostIP")}}` | Address of the affected host (not included in every alert) |
| `{{toJSON (index .Data "ServiceCount")}}` | Number of services that are down |
| `{{toJSON (index .Data "Services")}}` | List of the services that are down |

Each entry in the list of services has a `Name`, `URL`, `Message`, `PreviousUptime` and `ID`.

Pinglet templates cannot loop over the list. Pinglet gets the service names as one comma-separated text value instead, so use `{{toJSON (index .Data "ServiceNames")}}`, for example `{"message": {{toJSON .Message}}, "data": {"services": {{toJSON (index .Data "ServiceNames")}}}}`.

> **Note:** **Preview** fills these details with sample values, such as an example host name, so you can see how they will look before you save. **Send Test Notification** sends a real test message to your provider.

### Security Events

- `{{toJSON .Title}}` and `{{toJSON .Message}}` - A short title, and a sentence naming the client address and the site it tried to reach
- `{{toJSON .EventType}}` - `security_waf`, `security_acl`, `security_rate_limit` or `security_crowdsec`
- `{{toJSON .Time}}` - When the notification was sent, for example `2025-12-24T10:30:00Z`

## Webhook and Service Providers

Each service has its own provider type with matching templates. A Discord channel, for example, is set up like this:

```text
Type: discord
URL: https://discord.com/api/webhooks/...
Template: minimal, detailed, or custom
```

To move a provider that uses the generic `webhook` type to a service type:

1. Add a new provider of the service type (for example `discord`)
2. Select a template (minimal, detailed, or custom)
3. Send a test notification
4. Save the new provider, then delete the old one

Every provider type listed in the table above can send notifications, including Gotify and Custom Webhook.

### Review Security Event Boxes

Providers with security event boxes ticked receive security notifications. Open **Settings** → **Notifications** to review those boxes.

## Validation Coverage

Charon's test suite includes payload-focused notification tests to catch
formatting and delivery problems across provider types before release.

### Testing Your Template

Save the provider first, then test your template. Send Test Notification is greyed out for a new provider until you save it (Email is the exception):

1. Click **"Send Test Notification"** in the provider form
2. Check your Discord channel
3. Verify formatting, colors, and all fields appear correctly
4. Adjust template if needed
5. Test again until satisfied

Send Test Notification also tries your template with tricky sample text, such as quotes, a backslash and line breaks, and with and without event details. If the template would break on a real alert, the test stops with a message and sends nothing.

## Troubleshooting

### Template Validation Errors

**Message:** `The template does not produce valid JSON. Check the commas, braces and quotes, and wrap each inserted value in toJSON`

**Meaning:** The text of your template is not valid JSON even before a real message is added. Common causes:

- A trailing comma, such as a `,` right before a `}`
- A missing `{` or `}`
- A missing or extra quote mark

**Solution:** Fix the commas, braces and quotes. Then check that every value uses `toJSON`, as in [Wrapping Values in toJSON](#wrapping-values-in-tojson). Save again.

**Message:** `The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value`

**Meaning:** The template looks right with simple text, but breaks when a message has quotes, a backslash or a line break. A value that is not wrapped in `toJSON` is the usual cause. For example, `"message": "{{.Message}}"` gets this message.

**Solution:** Find each `{{.Something}}` or `"{{...}}"` in your template, change it to `{{toJSON .Something}}` with no quotes around it. Save again. See [Wrapping Values in toJSON](#wrapping-values-in-tojson).

**Message:** `Notification provider validation failed`

**Meaning:** Charon could not read the `{{ }}` parts of your template at all.

**Solution:** Look for a `{{` with no matching `}}`, or a misspelled word inside `{{ }}`, such as `toJSN` instead of `toJSON`. Use only the [template variables](#template-variables) listed above. Save again.

**Symptom:** A message shows `<no value>`

**Solution:** A variable name is wrong. Use only the [template variables](#template-variables) listed above.

**Message:** `The custom template is over a rendering limit. Templates may be up to 10 KB, render to at most 1 MB, run at most 100,000 loop steps, nest at most 100 levels and build at most 8 MB of text from function results. One render may take at most 5 seconds, and checking a template takes at most 10 seconds in total. Shorten the template or its loops, then try again`

**Meaning:** The template is too long, makes too much text, repeats too many times, nests too deeply, or takes too long to render or check.

**Solution:** Remove parts you do not need, or shorten any `{{range}}` loop. The limits are listed in [Custom Template](#3-custom-template). Save, preview or test again.

### Template Warnings at Start-Up

Shortly after Charon starts, it checks the template of every provider that is turned on. The check runs in the background, so Charon is ready to use straight away. If a provider's template would not be sent, Charon writes a warning to its log and does not change the provider. The warning names the provider and gives the reason in a few words:

- `custom template cannot be sent`
- `saved template cannot be sent`
- `saved template no longer exists`
- `ntfy server URL has no usable topic`

To find the warnings, run this command and look at the lines it prints:

```bash
docker logs charon 2>&1 | grep -i template
```

**Solution:** Open the provider in **Settings** → **Notifications**. For a custom template, fix it as described in [Template Validation Errors](#template-validation-errors). For a saved template that no longer exists, choose another template. For `ntfy server URL has no usable topic`, edit the Topic URL so it ends in your topic name (see [Ntfy](#ntfy)). Save, then click **Send Test Notification**. Send Test runs the same template check, so it shows the problem for Web Push too. Start-up warnings only appear after a restart.

### Notification Not Received

**Checklist:**

1. ✅ Provider is enabled
2. ✅ Event type is configured for notifications
3. ✅ Webhook URL is correct
4. ✅ Discord is online
5. ✅ Test notification succeeds
6. ✅ Check Charon logs for errors: `docker logs charon | grep notification`

### Discord Embed Not Showing

**Cause:** Embeds require specific structure.

**Solution:** Ensure your template includes the `embeds` array:

```json
{
  "embeds": [
    {
      "title": {{toJSON .Title}},
      "description": {{toJSON .Message}}
    }
  ]
}
```

### Private Network Server Refused

**Message:** `This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.`

**Symptom:** The **Send Test** button shows this message and nothing is delivered.

**Solution:** An admin must turn on the **Private network servers** switch on the Notifications page. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network). If the switch is already on, check that the address is on your own network and not `localhost`.

### Server Answered With a Redirect

**Message:** `The server answered with a redirect (HTTP 302), which Charon did not follow. Enter the address that answers directly, not a sign-in page, then test again`

The number in brackets is the code the server sent, such as 301, 302, 307 or 308.

**Symptom:** The **Send Test** button shows this message and nothing is delivered.

**Why:** The address you entered points somewhere that forwards to another address. For example, `http://` may forward to `https://`, or an old name may forward to a new one. Charon does not follow forwarding, for safety. Earlier versions of Charon marked these alerts as sent even though they usually never arrived.

**Fix, if the server moved:** Enter the address the server really uses, such as the `https://` form or the new name. Check the server's own settings or documentation for it.

**Fix, if the server is behind a login page:** A single sign-on or login page in front of the server redirects Charon to sign in. **Do not enter the sign-in page's address.** Use the server's direct address on your own network instead, or tell your login tool to let the notification path through without a sign-in. The direct address may need the **Private network servers** switch. See [Notification Servers on Your Own Network](#notification-servers-on-your-own-network).

**Do not paste a webhook address into a browser to test it.** Many webhook addresses contain a secret, which would stay in the browser's history.

**Apprise and Pinglet:** Changing the server address, even from `http://` to `https://`, counts as a new address. The saved credential must be entered again when the form asks for it: the Basic Auth username and password for Apprise, or the API key for Pinglet.

**Exception:** A few custom webhook services accept the alert and then redirect. If alerts arrive but Charon reports a failure, use an address that answers directly.

## Best Practices

### 1. Start Simple

Begin with the **minimal** template and only customize if you need more information.

### 2. Test Thoroughly

Always test notifications before relying on them for critical alerts.

### 3. Use Color Coding

Consistent colors help quickly identify severity:

- 🔴 Red: Errors, outages
- 🟡 Yellow: Warnings
- 🟢 Green: Success, recovery
- 🔵 Blue: Informational

### 4. Group Related Events

Use separate providers, of any type, for different kinds of events:

- Critical alerts → one provider (with mentions)
- Info notifications → another provider (general channel)
- Security events → a provider for your security channel

### 5. Rate Limit Awareness

Be mindful of service limits:

- **Discord**: 5 requests per 2 seconds per webhook
- **Slack**: 1 request per second per webhook
- **Email**: Subject to your SMTP server's sending limits

### 6. Keep Templates Maintainable

- Document custom templates
- Version control your templates
- Test after service updates

## Advanced Use Cases

### Routing by Event

Create separate providers for different kinds of events:

```text
Provider: Discord Critical
Events: uptime, security
Template: custom, with an @everyone mention

Provider: Discord Info
Events: proxy hosts, certificates
Template: minimal
```

### Conditional Formatting

Use template logic to change the message by event type:

```json
{
  "embeds": [{
    "title": {{toJSON .Title}},
    "description": {{toJSON .Message}},
    "color": {{if eq .EventType "cert_expiry"}}16776960{{else}}2326507{{end}}
  }]
}
```

### Integration with Automation

Forward notifications to automation tools:

```json
{
  "webhook_type": "charon_notification",
  "trigger_workflow": true,
  "data": {
    "event": {{toJSON .EventType}},
    "host": {{toJSON (index .Data "HostName")}},
    "summary": {{toJSON .Message}}
  }
}
```

## Additional Resources

- [Discord Webhook Documentation](https://discord.com/developers/docs/resources/webhook)
- [Charon Security Guide](../security.md)

## Need Help?

- 💬 [Ask in Discussions](https://github.com/StyxWorks/charon/discussions)
- 🐛 [Report Issues](https://github.com/StyxWorks/charon/issues)
- 📖 [View Full Documentation](https://styxworks.github.io/charon/)
