# Tencent Cloud DNSPod DNS Provider Setup

## Overview

Tencent Cloud DNSPod hosts the DNS records for domains registered in China and around the world. This guide shows you how to connect it to Charon so Charon can get a wildcard certificate (one certificate for `*.example.com` and all its subdomains) for your domain.

Charon uses the **Tencent Cloud API key** (a SecretId and a SecretKey) for this. It does not use the older **DNSPod Token**.

## Prerequisites

- A Tencent Cloud account with your domain's DNS hosted in DNSPod
- Access to the Tencent Cloud console, at `cloud.tencent.com` or `tencentcloud.com`
- Charon with its encryption key set up (see [DNS Providers Guide](../dns-providers.md))

> **Not the same as a DNSPod Token.** A DNSPod Token looks like `12345,abcdef...` and comes from the old DNSPod console. Charon does not accept it. If you paste a Token, Charon's test will say Tencent Cloud does not accept the SecretId.

## Step 1: Create a Sub-User (Recommended)

Give Charon its own account with only the access it needs, instead of your main account's keys.

1. Sign in to the Tencent Cloud console
2. Open **Access Management (CAM)** and go to **Users** → **User List**
3. Click **Create User**, then choose the option for a sub-user with programmatic access only
4. **Name:** `charon-dns`
5. Finish the wizard, then open the new user

> **Tip:** Menu names in the Tencent console change from time to time. Look for the CAM or Access Management section if the names above have moved.

## Step 2: Create a Policy

A policy is a list of actions an account is allowed to do. Give Charon only these four:

1. In CAM, go to **Policies** → **Create Custom Policy** → **Create by Policy Syntax**
2. Paste this policy:

```json
{
  "version": "2.0",
  "statement": [
    {
      "effect": "allow",
      "action": [
        "dnspod:DescribeDomainList",
        "dnspod:DescribeRecordList",
        "dnspod:CreateRecord",
        "dnspod:DeleteRecord"
      ],
      "resource": "*"
    }
  ]
}
```

3. Name it `CharonDNSPodChallenge` and create it
4. Attach it to the `charon-dns` user

> **What each action is for:** `DescribeDomainList` lets Charon's connection test see your domains. The other three let Charon add the verification record for a certificate and remove it afterwards.

## Step 3: Create the API Key

1. Open the `charon-dns` user in CAM
2. Go to **API Keys** (sometimes listed under **Access Keys**) and click **Create Key**
3. Copy both values right away:
   - **SecretId**
   - **SecretKey**

> **Warning:** The SecretKey is only shown once. Copy it now and store it somewhere safe. If you lose it, create a new key and delete the old one.

## Step 4: Add the Provider in Charon

1. Navigate to **DNS Providers** in Charon
2. Click **Add Provider**
3. Fill in the form:
   - **Provider Type:** Select `Tencent Cloud DNSPod`
   - **Name:** A label you will recognize, such as `Tencent - Home`
   - **SecretId:** Paste the SecretId
   - **SecretKey:** Paste the SecretKey. It is hidden as you type
4. Click **Test Connection** to check the keys
5. Click **Save**

Both fields are required. This provider has no Region field. You do not need one.

## What the Connection Test Does

When you click **Test Connection**, Charon asks Tencent Cloud for the list of your domains. This is a read-only request. It does not change any of your DNS records.

The test does **not** prove:

- That the key can add records. Charon proves that when it issues a certificate.
- That the account owns the domain you want.
- That your network setup allows the request. If your server needs a proxy to reach the internet, the test can fail even though the certificate would work. Charon's test ignores proxy settings, but the certificate request does not.

The test never stops you from saving. A failed test only shows you a message.

## Troubleshooting

| Message in Charon | What to do |
| --- | --- |
| "Tencent Cloud does not accept this SecretId." | You may have pasted a DNSPod Token, or the SecretId was copied wrong. Create a new API key in Tencent Cloud and paste both values again |
| "The SecretKey does not match the SecretId." | The SecretKey does not belong to that SecretId. Paste both again from the same key |
| "Tencent Cloud refused the request time. Check the clock of the Charon server." | The clock on the computer running Charon is wrong. Turn on time sync on that computer, then test again |
| "The key is valid but is not allowed to list domains." | The policy in Step 2 is missing or not attached to the user. Add `dnspod:DescribeDomainList` and test again |
| "Tencent Cloud could not verify this key. Check both values." | Check that both the SecretId and SecretKey were copied fully, with no spaces at the start or end |
| "Tencent Cloud is limiting requests." | Wait a minute and click **Test Connection** again |
| "Tencent Cloud refused the request (`<Code>`)." | Note the code shown in brackets, check the policy in Step 2, and see the [DNS Challenges Troubleshooting](../../troubleshooting/dns-challenges.md) page |
| "Tencent Cloud sent an unexpected answer." | Try again later. If it keeps happening, report it on [GitHub](https://github.com/StyxWorks/charon/issues) with the time it happened |
| "Could not reach Tencent Cloud." | Check that the Charon server has internet access and that no firewall blocks outbound HTTPS |

## Next Steps

Once the provider is saved, you can use it for a wildcard proxy host. When you create the host, select this provider from the dropdown, and Charon will handle the rest.

## Related Documentation

- [DNS Providers Guide](../dns-providers.md)
- [DNS Challenge Feature](../../features/dns-challenge.md)
- [Multi-Credential per DNS Provider](../../features/multi-credential.md)
