---
title: Automatic HTTPS Certificates
description: Automatic SSL certificate provisioning and renewal via Let's Encrypt or ZeroSSL
---

# Automatic HTTPS Certificates

Charon automatically obtains free SSL certificates from Let's Encrypt or ZeroSSL, installs them, and renews them before they expire—all without you lifting a finger.

## Overview

When you create a proxy host with HTTPS enabled, Charon handles the entire certificate lifecycle:

1. **Automatic Provisioning** — Requests a certificate from your chosen provider
2. **Domain Validation** — Completes the ACME challenge automatically
3. **Installation** — Configures Caddy to use the new certificate
4. **Renewal** — Renews certificates before they expire (typically 30 days before)
5. **Smart Cleanup** — Removes certificates when you delete hosts

## Why Use This

- **Zero Configuration** — Works out of the box with sensible defaults
- **Free Certificates** — Both Let's Encrypt and ZeroSSL provide certificates at no cost (ZeroSSL's free plan has limits, see below)
- **Always Valid** — Automatic renewal prevents certificate expiration
- **No Downtime** — Certificate updates happen seamlessly

## SSL Provider Selection

Navigate to **Settings → System** and find the **SSL Provider** dropdown in the **General Configuration** card:

| Provider | Best For | Rate Limits |
| ---------- | ---------- | ------------- |
| **Auto (Recommended)** | Most users | Let's Encrypt limits, then ZeroSSL as a backup |
| **Let's Encrypt (Prod)** | Production sites | 50 certs/domain/week |
| **Let's Encrypt (Staging)** | Testing & development | Unlimited (untrusted certs) |
| **ZeroSSL** | Alternative to LE, or if rate-limited | Free plan from 1 January 2027: 3 certificates in total, no wildcards (see below) |

### When to Use Each Provider

- **Auto (Recommended)**: Recommended for most users. Charon asks Let's Encrypt first, and falls back to ZeroSSL if Let's Encrypt cannot issue the certificate.
- **Let's Encrypt (Prod)**: When you need trusted certificates and are within rate limits. Choose this if you never want ZeroSSL used.
- **Let's Encrypt (Staging)**: When testing your setup—certificates are not trusted by browsers but have no rate limits.
- **ZeroSSL**: When you've hit Let's Encrypt rate limits or prefer an alternative CA. ZeroSSL needs an email address (see below).

## Your ACME Email Address

Certificate authorities use this email address to send you notices. Don't count on an expiry warning: Let's Encrypt no longer sends one, so check the certificate list in Charon.

- **Where to change it:** Go to **Settings → System**. Type the address in the **ACME Email** box, which sits directly under **SSL Provider**, then click **Save Settings**. Only administrators can change it.
- **It takes effect right away.** Charon uses the new address for the next certificate it asks for. Charon does not reissue the certificates you already have.
- **You can change it, but not remove it.** If an address is already saved, an empty box is refused, and Charon tells you why. Your certificate authority keeps the old account, and Charon does not delete it.
- **Use a real address you check.** Some certificate authorities refuse made-up addresses such as `admin@example.com`. Type only the address itself, with no name in front and no `{` or `}` characters.

If you have no email address saved, Charon still gets certificates:

- **Auto (Recommended) and Let's Encrypt (Prod)** use Let's Encrypt. There is no ZeroSSL backup.
- **ZeroSSL** cannot be used without an email, so Charon uses Let's Encrypt instead. Settings → System shows a warning next to the setting.
- **Let's Encrypt (Staging)** gives you untrusted staging certificates, as described in [Testing SSL Certificates](../acme-staging.md). Before this change, Charon quietly ignored this choice when no email was set and asked for real certificates. If you want trusted certificates, choose **Let's Encrypt (Prod)** before you upgrade.

## How the ZeroSSL Backup Works

In **Auto (Recommended)** mode, if Let's Encrypt cannot issue a certificate for a domain, Charon asks ZeroSSL instead. ZeroSSL only works if these two things are in place:

- **An email address is set in Charon.** Charon asks for one during setup, and you can change it in **Settings → System** (see [Your ACME Email Address](#your-acme-email-address)). Charon uses it to create your ZeroSSL account and to send certificate notices. Without an email, ZeroSSL cannot issue a certificate.
- **Your domain allows ZeroSSL.** Some domains have a DNS setting called a **CAA record**. It lists which certificate companies may issue certificates for the domain. If your domain has one, add `sectigo.com` to its list. ZeroSSL's certificates come from Sectigo. If you have never set a CAA record, you can skip this step.

**ZeroSSL's free plan has limits.** From 1 January 2027, a free ZeroSSL account can hold 3 certificates in total (across all of your domains, not 3 per domain), and it cannot issue wildcard certificates. This means the ZeroSSL backup will not cover a wildcard certificate, or a fourth certificate on a free account. Check [ZeroSSL's plans page](https://zerossl.com/p/plans-2027) for the current details.

Want Let's Encrypt only? Go to **Settings → System** and choose **Let's Encrypt (Prod)** instead of Auto (Recommended). Charon will then never use ZeroSSL.

Settings save as soon as you click **Save Settings**, and Charon applies them right away. If a certificate or connection setting cannot be applied, none of the changes on the page are saved, and Charon shows you why.

If you switch to **ZeroSSL** on a running system, Charon does not reissue your certificates right away. Existing hosts keep their Let's Encrypt certificate until Charon restarts or that certificate is due for renewal.

## Home Network Names (such as nas.local)

Many people give their home devices names like `nas.local` or `router.internal`. These names only work inside your home network, so the public companies that issue certificates will not issue one for them. Charon handles this for you:

- **Charon makes the certificate itself.** It uses its own built-in local certificate authority, which is a private stamp of approval that only your Charon server holds.
- **These endings get a local certificate:** `.local`, `.internal`, `.home.arpa`, `.localhost`, and the plain name `localhost`. A wildcard with one dot, such as `*.lan`, works the same way.
- **Other names are unchanged.** A name such as `nas` or `nas.lan` is treated as a public name, as before.
- **Your browser shows a warning at first.** Browsers do not trust Charon's local stamp until you install it. To remove the warning, install Charon's local certificate on each computer or phone you browse from. Until then, the warning is expected, and you should only click past it on your own home network.
- **A wildcard you already have covers its names.** If you have a certificate for `*.home.arpa` set up in Charon, a name such as `nas.home.arpa` is covered by that certificate, and Charon does not make a separate one.
- **Public IP addresses on a host that also has a name.** If one host lists a name and an IP address, Charon gives the IP address a local certificate too, in the same way as home names. This does not give HTTPS to a host that has only an IP address. Those hosts are not covered by this change.

**How to get Charon's local certificate:** The file is called `root.crt`. Open a terminal in the folder where you want to save it and run this command (replace `charon` with your container's name if you named it differently):

```bash
docker cp charon:/app/data/caddy/data/pki/authorities/local/root.crt .
```

Then add the `root.crt` file to the trusted certificates on each device, using that device's settings. Never install a certificate copied from the certificate list for a single host, and never copy or share the file named `root.key`. That file is the secret key, and it must stay inside your Charon container.

The Certificates list may show these home-name certificates as "Expiring Soon" and label them "Let's Encrypt." This is expected: they are short-lived, and Charon renews them automatically.

## Dashboard Certificate Status

The **Certificate Status Card** on your dashboard shows:

- Total certificates managed
- Certificates expiring soon (within 30 days)
- Any failed certificate requests

Click on any certificate to view details including expiration date, domains covered, and issuer information.

## Smart Certificate Cleanup

When you delete a proxy host, Charon automatically:

1. Removes the certificate from Caddy's configuration
2. Cleans up any associated ACME data
3. Frees up rate limit quota for new certificates

This prevents certificate accumulation and keeps your system tidy.

## Manual Certificate Deletion

Over time, expired or unused certificates can pile up in the Certificates list. You can remove them manually:

| Certificate Type | When You Can Delete It |
| ------------------ | ---------------------- |
| **Expired Let's Encrypt** | When it's not attached to any proxy host |
| **Custom (uploaded)** | When it's not attached to any proxy host |
| **Staging** | When it's not attached to any proxy host |
| **Valid Let's Encrypt** | Managed automatically — no delete button shown |

If a certificate is still attached to a proxy host, the delete button is disabled and a tooltip explains which host is using it. Remove the certificate from the proxy host first, then come back to delete it.

A confirmation dialog appears before anything is removed. Charon creates a backup before deleting, so you have a safety net.

## Uploading Your Own Certificate

You can upload your own certificate file, including its private key. Charon locks the private key with your encryption key, so uploads that include a private key need a working key first:

1. Set `CHARON_ENCRYPTION_KEY` in your Docker Compose file or container settings.
2. Restart Charon.
3. Upload the certificate.

If no key is set, Charon refuses the upload and saves nothing. Set the key and try again.

**Older certificates**: Some private keys saved by an earlier version of Charon may not be locked yet. Once you set `CHARON_ENCRYPTION_KEY` and restart Charon, those keys are locked automatically. Until then, Charon writes a warning to its log at each start with the number of unlocked keys.

**Backups made before the lock**: Charon's backups copy its database as it was at that time. A backup made before these keys were locked still contains them unlocked, even after you set `CHARON_ENCRYPTION_KEY`. Keep those backups private, and delete them once you no longer need them.

## Exporting a Certificate

You can download a certificate from the Certificates list. Exports that contain a private key, including PFX/P12, always ask for your password. The private key is the secret half that must never be shared, so Charon asks you to confirm it's really you first. Only admins can do this, and the emergency access token cannot be used for it.

## Troubleshooting

| Issue | Solution |
| ------- | ---------- |
| Certificate not issued | Ensure ports 80/443 are accessible from the internet |
| Rate limit exceeded | Wait for Let's Encrypt's limit to reset, or, if it is rate-limited, switch to ZeroSSL (mind its free-plan limits above) |
| Domain validation failed | Verify DNS points to your Charon server |
| Browser warns about a home name like `nas.local` | Copy Charon's local certificate out with `docker cp charon:/app/data/caddy/data/pki/authorities/local/root.crt .`, then install the `root.crt` file on that device. See the Home Network Names section above |

## Related

- Proxy Hosts — Configure HTTPS for your services (guide not yet published)
- [DNS Providers](./dns-providers.md) — Use DNS challenge for wildcard certificates
- [Back to Features](../features.md)
