---
title: Trusted Proxies
description: Tell Charon which reverse proxies to trust so it can see your visitors' real addresses.
---

# Trusted Proxies

If you reach Charon through another reverse proxy, a tunnel, or a load balancer, Charon sees that proxy's address instead of your visitors' addresses. This page shows how to tell Charon which proxies to trust.

Charon has two front doors, and each has its own trust list:

| Door | What it serves | Where you set trust |
| --- | --- | --- |
| Ports 80 and 443 | Your websites (proxy hosts) | The **Trusted proxies** card on the **Security** page |
| Charon's own port (usually 8080) | The Charon page you are reading now, and its API | The `CHARON_TRUSTED_PROXIES` setting |

## Why It Matters

A proxy passes the real visitor address along in a note attached to each request (the `X-Forwarded-For` header). Charon reads that note only from proxies you trust, and ignores a note that arrives from anywhere else.

Charon uses one visitor address for every check: access lists, IP lists, country rules, rate limits, CrowdSec, the WAF, the `X-Real-IP` header sent to your apps, and the security log. To find it, Charon starts at the connection it received and reads the note from right to left. It stops at the first address that is not a trusted proxy, and that address is the visitor. With no note, or with a visitor who connects directly, Charon uses the address of the connection itself.

Sometimes every address in the note belongs to a trusted proxy. Then Charon reads the note from the right, skips each proxy that you listed by its exact address, and takes the first address it finds that is not one of them. If the note holds only exact proxy addresses, Charon takes the leftmost one. If the address it picks is not a usable address, Charon uses the address of the connection itself.

In short: list each proxy by its exact address, and Charon skips those proxies and shows you the visitor.

If you don't list your proxy:

- Everyone appears to come from the proxy's address.
- Access lists and rate limits treat all visitors as one.
- [Login Protection](../features/login-protection.md) gives all of them one shared allowance, so a few tries can make everyone wait.
- CrowdSec and the WAF judge the proxy instead of the visitor.
- Charon can't tell whether the connection was HTTPS.

If you connect to Charon directly, with no proxy in front, leave the list empty.

## Upgrading from v0.50 or Older

Since v0.51.0, Charon trusts only proxies on its own machine (loopback) by default. Earlier versions trusted more addresses by default. Charon no longer does that, so a proxy on another machine or in another container is not trusted after the upgrade until you add it. Your saved list is not changed by the upgrade.

If your visitors now all appear to come from your proxy's address, do this once:

1. Sign in as an administrator and open **Security**.
2. In **Trusted proxies**, type your proxy's exact address, for example `172.18.0.5`. If visitors pass through more than one proxy, add each one.
3. Click **Save**.
4. Check that your visitors' addresses now show. Open Charon through your proxy's address, the same one your visitors use, and read the **Login Protection** card. Opening Charon directly shows your own address, not your visitors'. You can also check the security log for your visitors' addresses.

If your proxy reaches Charon over loopback (no container in between, or sharing Charon's network), you don't need to change anything. A proxy installed on the server outside Docker is different. See [A Proxy on the Server Itself](#a-proxy-on-the-server-itself).

## Your Websites: The Trusted Proxies Card

Administrators set this on the **Security** page, in the card called **Trusted proxies**. Other users see a note that the card is hidden for their role.

By default Charon trusts only loopback, which means the same machine (`127.0.0.1` and `::1`). Loopback is always trusted, and you can't remove it.

### Set the List

1. Sign in as an administrator and open **Security**.
2. In **Trusted proxies**, type one address or range per line, for example `172.18.0.5`.
3. Click **Save**.

Charon checks each line, saves the list, and applies it straight away. You don't need to restart. If the new list can't be applied, Charon puts the previous list back and shows an error.

To remove your saved list, click **Reset to default**. Charon then uses `CHARON_TRUSTED_PROXIES` if you set it, or loopback only if you didn't.

### What the Card Accepts

| Rule | What happens |
| --- | --- |
| One address, such as `172.18.0.5` or `fd00::5` | Accepted. Charon treats it as a single address |
| A range, such as `172.18.0.0/16` | Accepted, if it is no wider than `/8` for IPv4 or `/24` for IPv6 |
| A range wider than that, including `0.0.0.0/0` or `::/0` | Refused. Charon only accepts ranges small enough to name specific proxies |
| An IPv6 range that covers IPv4-mapped addresses (`::ffff:0:0/96`), such as `::/24` | Refused |
| A whole private network, such as `10.0.0.0/8` or `192.168.0.0/16` | Accepted with a warning. Every device in that range can then choose the visitor address Charon records |
| More than 64 entries | Refused |
| Anything that is not an address or range | Refused, and the card names the entry |

Charon also tidies the list: it removes duplicates and sorts the entries.

> **Only list your proxies.** Entries such as `0.0.0.0/0` or `::/0` would cover the whole internet, so Charon refuses them.

### Which List Is in Use

The card shows where the list in use comes from:

- **Using the list saved here.** You saved a list on this card.
- **Using CHARON_TRUSTED_PROXIES from the environment until you save a list here.** You haven't saved a list, but you set the environment setting.
- **Using the default, loopback only, until you save a list here.** Neither applies.

When Charon starts with `CHARON_TRUSTED_PROXIES`, it ignores each entry that is invalid or too wide, keeps the rest, and writes one warning to its log that names the ignored entries. The card lists them too.

## Charon's Own Port: CHARON_TRUSTED_PROXIES

Charon's own port reads its trust list from the `CHARON_TRUSTED_PROXIES` setting in your Docker Compose file. Add the proxy's address, then restart Charon:

```yaml
environment:
  - CHARON_TRUSTED_PROXIES=172.18.0.5/32
```

Separate several entries with commas.

Charon checks this list when it starts. If any single entry is not a valid address, Charon **ignores the whole list** and writes a warning to its log that names the entry. Fix the entry and restart. The card on the Security page shows this list read-only, as "Charon's own port".

Until you save a list on the Security page, this setting also applies to your websites, with the same clamping as above. Once you save a list on the card, the saved list replaces it for your websites. The setting still applies to Charon's own port.

### Use Exact Addresses

List the proxy's own address, not a whole network.

| Address type | Write it as | Example |
| --- | --- | --- |
| One IPv4 address | address plus `/32` (or just the address) | `172.18.0.5/32` |
| One IPv6 address | address plus `/128` (or just the address) | `fd00::5/128` |

Avoid ranges such as `10.0.0.0/8` or `192.168.0.0/16`. They trust every device in the range, so any of them could fake a visitor address.

Use exact addresses for these reasons:

- **Do not list a network gateway**, such as the `172.17.0.1` address Docker gives the host. Do not list it alone, and do not list a range that contains it. The one exception is described under [A Proxy on the Server Itself](#a-proxy-on-the-server-itself).
- **A range does not separate devices.** A device inside a trusted range can claim any address, including another address in that same range. Through a trusted proxy, it can also state an address outside the range. For that reason, an access list or admin allow-list entry inside a trusted range does not reliably tell devices apart.
- **List every proxy in a chain.** If visitors pass through two proxies in a row, list both exact addresses. If you list only the last one, Charon shows the address of the proxy that is not listed. A proxy that writes the address of the proxy before it in the `::ffff:` form (for example `::ffff:172.18.0.5`) is not skipped, so Charon shows that entry instead of the visitor.

## Common Setups

| Your setup | Add this |
| --- | --- |
| A proxy host inside Charon that points to `localhost:8080` (or `127.0.0.1:8080`) | Nothing. Charon recognises it (see below) |
| A proxy host inside Charon that points to `charon:8080` | Nothing. Charon recognises it (see below) |
| External nginx or Traefik in the same Docker network | That container's address on the Docker network |
| A proxy running on the server itself | See [A Proxy on the Server Itself](#a-proxy-on-the-server-itself) |
| A CDN, such as Cloudflare | The published address ranges of that CDN, copied onto the card. CDN ranges change, so check them now and then |
| A tunnel or sidecar on the same machine, such as cloudflared or gluetun | Nothing, if it reaches Charon over loopback (no container in between, or it shares Charon's network). Otherwise see [A Proxy on the Server Itself](#a-proxy-on-the-server-itself) |
| Docker's gateway address (for example `172.17.0.1`), or a range that contains it | **Do not add it** (one exception below). A visitor who reaches Charon through the gateway is not using a proxy, but trusting the gateway would let that visitor's own note be believed |

### A Proxy on the Server Itself

A proxy installed directly on your server, outside Docker, often reaches a Charon container through Docker's gateway address, such as `172.17.0.1`.

- The simplest fix is to run that proxy in the same Docker network as Charon and add its container address.
- If you cannot, add the gateway address on the **Trusted proxies** card on the **Security** page. Do this only when Charon's ports 80 and 443 can be reached from the server alone, for example published as `127.0.0.1:8081:80`. If other devices can reach those ports through the gateway, do not add it.
- Add the gateway to `CHARON_TRUSTED_PROXIES` only if Charon's own port (usually 8080) can also be reached from the server alone. That setting governs Charon's own port, which is often published to your local network.

### Find Your Proxy's Address

You can find the address Charon sees your proxy connect from in either of these ways:

- On the **Security** page, read the **Login Protection** card. It shows the address Charon sees you connecting from, and warns you when it ignores forwarded addresses from an untrusted proxy. It names the address to add.
- Run `docker network inspect your-network-name` on the server. Under `Containers`, find your proxy's container and copy its `IPv4Address`, without the `/16` (or similar) part.

### Proxy Hosts That Point Back at Charon

A proxy host whose destination is Charon's own port is recognised when it points to `localhost` or `127.0.0.1`, to an address of the Charon container or machine, or to a name that leads to it, such as `charon:8080`. Charon passes along the real visitor address that its proxy saw. You don't need to add anything for these destinations.

Other ways of reaching Charon through one of its own proxy hosts are treated as an unknown client. Examples are the Docker host's address and a published port. For these requests:

- When management access lists are set, Charon answers 403 through that host. Direct access is not affected.
- The emergency token is refused through that host.
- Turning security off from that host needs the break-glass token, even from the same machine.
- Over plain HTTP, the browser does not keep the sign-in cookie, because it is marked `Secure`. Sign-in with the Authorization header still works. Live log views and cookie-based downloads do not work through that host.
- Login protection and other rate limits count these requests against the proxy that delivered them, not against each visitor. Audit entries record that delivering address.

Point these hosts at `localhost:8080` or at the Charon container name. If another Charon or proxy sits in between, add it to the trust list that governs the port it reaches (see the Trusted Proxies Card and CHARON_TRUSTED_PROXIES sections above). Do not trust the Docker gateway address, except as described in [A Proxy on the Server Itself](#a-proxy-on-the-server-itself).

Charon sets the header `X-Charon-Relayed` on every request that a proxy host forwards, including requests to upstream servers. Its value identifies the running Charon instance, so upstream servers see this header too. Any value an advanced configuration sets for the header is removed or replaced.

If another proxy terminates HTTPS in front of Charon and is not trusted, Charon sees plain HTTP. It may then not mark the sign-in cookie `Secure`. Trust that proxy so Charon uses the original address and scheme.

### Same-Machine Tunnels

A tunnel or sidecar that runs on the same machine as Charon, such as cloudflared, gluetun, or `tailscale serve`, connects to Charon over loopback. Loopback is always trusted, so Charon reads the visitor's address from the note the tunnel adds. Make sure the tunnel adds that note. If the tunnel reaches Charon through a Docker network instead, see [A Proxy on the Server Itself](#a-proxy-on-the-server-itself).

If one of your proxies receives visitors from another program on its own machine over loopback, it records `127.0.0.1`. Charon then shows your proxy's address, unless an address outside your trusted list was also recorded.

Because Charon now sees the visitor instead of `127.0.0.1`:

- An access list limited to the local network refuses internet visitors. That is the point of the list, but check it if your sites worked by accident before.
- The same applies to Charon's own interface when you reach it through the tunnel. Its management access lists judge the visitor.
- Rate limits and country rules judge the visitor.

Reset the emergency server through a same-machine tunnel and the visitor's address is judged too. A reset sent directly to the local emergency port is not affected. See [Emergency Break Glass Protocol](emergency-setup.md).

### Keep the Address from Changing

Docker can hand out a new address when a container is recreated. Give your proxy a fixed address (a static IP in your Compose network), or put it in its own small network, so the entry stays correct.

If the address changes anyway, the entry in your list no longer matches your proxy. Visitors then appear to come from the proxy again, and Charon may show the [untrusted proxy notice](#when-charon-notices-a-proxy-it-does-not-trust) for the new address. Find the new address (see [Find Your Proxy's Address](#find-your-proxys-address)), then update the list.

## Your Proxy Must Pass the Visitor Address Along

Your proxy has to add the visitor to `X-Forwarded-For`, or replace the header with the visitor's address. For nginx:

```nginx
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
```

If your proxy only sets `X-Real-IP` and passes the visitor's own `X-Forwarded-For` through untouched, visitors can choose their own address. See [WebSocket troubleshooting](../troubleshooting/websocket.md) for a full nginx example.

## Live Views Behind a Proxy That Rewrites Host

Some proxies, such as nginx with `proxy_set_header Host $proxy_host`, replace the web address your browser used. Charon then refuses live views (the live logs and live stats) with a 403 error, because it can't match them to the page you are on. Changes you make may also show 403.

Fix it in either of these ways:

- Set the [Application URL](public-url.md) to the address you type in your browser.
- Add your proxy's address to `CHARON_TRUSTED_PROXIES`, so Charon accepts the address the proxy passes along.

## Mistakes in the List

- **On the Security card**, Charon checks each entry before saving. An invalid, too-wide, or surplus entry is refused, nothing is saved, and the message names the entry.
- **In `CHARON_TRUSTED_PROXIES`** for Charon's own port, one invalid entry makes Charon ignore the whole list. A warning in the log names the entry.
- **In `CHARON_TRUSTED_PROXIES`** for your websites, Charon ignores only the entries that are invalid or too wide, keeps the rest, and logs a warning that names them.
- **A saved list that no longer checks out**, for example one edited by hand in the database, makes Charon log a warning and trust loopback only until you save the list again.

## When Charon Notices a Proxy It Does Not Trust

Sometimes requests reach Charon with a visitor address attached, but they come through an address that is not on your list. Charon can't be sure whether that address is your proxy, so it never adds it for you. It tells you instead.

You'll see a notice in the **Trusted proxies** card on the **Security** page. The notice says what Charon found and what it means:

| What the notice says | What it means | What to do |
| --- | --- | --- |
| "Requests arrive through 172.18.0.5, which is not trusted." An **Add to list** button appears, next to a note about what adding it does | Charon thinks this address is probably your proxy | If it is your proxy, click **Add to list**, then click **Save**. The button only fills in the box. Nothing is trusted until you save |
| "Requests with a forwarded address arrive through 172.17.0.1, a network gateway." | The address is a network gateway, the route between your server and its containers | Don't add it, unless your proxy runs on the server itself and visitors cannot reach Charon another way |
| "Requests with a forwarded address arrive through 172.18.0.5. Charon could not tell whether it is a proxy." | Charon doesn't know what the address is | Find out what the address belongs to. Add it only if you know it is your proxy |

Some notices also say **Do not add it if it is a router or another device that only passes visitors on.** The address may belong to a shared device, such as a router, that passes visitors to Charon without being their proxy. If you trust that device, every visitor it passes along could choose the address Charon records. Add only the address of a proxy you run yourself.

Only the first kind gets the **Add to list** button. For that kind, Charon also shows a warning in the notification bell at the top of Charon, but only when Charon runs in Docker or Podman. The warning reads "Charon may be showing a proxy's address instead of your visitors'," and it links to this page.

Charon removes the notice when the address is on your list, or when the address has stopped sending these requests for a day.

### Your List Includes a Network Gateway

If your list contains a network gateway, the card shows a caution. Visitors who arrive through a gateway can choose the visitor address that Charon records. Keep the gateway only if your proxy runs on the server itself and visitors cannot reach Charon any other way. Otherwise, remove it and save.

## Known Limits of the Notice

The notice helps you find proxies, but it can make mistakes. On a busy or untrustworthy network, it may not show every proxy. Keep these limits in mind:

| Limit | What it means for you |
| --- | --- |
| Some network gateways look like a proxy | Charon may offer to add a gateway as if it were your proxy. Read the note next to the button before you add anything |
| NAT devices, load balancers and container software with custom settings | Charon may treat one of these as a proxy. Check that the address really is your proxy |
| Charon does not run in Docker or Podman | The bell alert does not appear. The **Trusted proxies** card still works |
| Docker Swarm's routing mesh | It can look like a proxy, and Charon may offer its address. Do not add it |
| A container gets a new address | The saved entry stops matching your proxy. See [Keep the Address from Changing](#keep-the-address-from-changing) |
| Your proxy also sends requests that have no visitor address, such as health checks | Charon may not notice the proxy on a quiet site |
| Charon restarts | Charon starts noticing from scratch. The notice can come back, or take a while to appear again |

The notice never changes your list on its own. Only saving does, and you control what you save.

## Confirm It's Working

1. Sign in as an administrator and open the **Security** page.
2. Open Charon through your proxy's address, the same one your visitors use. Then, on the **Login Protection** card, read "Charon sees your browser as".
3. If it shows your device's real address, you're done.
4. If it shows your proxy's address or an internal one, the proxy isn't trusted yet. Add it to the **Trusted proxies** card, then check again.

If the address is an internal one and no warning appears, your container setup may be hiding visitor addresses. See [Login Protection](../features/login-protection.md#situation-2-your-container-setup-hides-visitor-addresses).

## Related

- [Login Protection](../features/login-protection.md)
- [Application URL](public-url.md): set it when Charon sits behind another proxy.
- [Access Control Lists](../features/access-control.md), including the management access lists for Charon's own interface.
- [Troubleshooting proxy headers](../troubleshooting/proxy-headers.md)
