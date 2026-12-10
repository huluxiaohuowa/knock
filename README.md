# Knock

Knock is a self-hosted remote support relay and developer console. It lets
engineers respond to requests from enrolled devices, then use ordinary SSH
and a browser during an authorized window. Knock contains the server part
of [V-Knock](https://github.com/ictrektech/v-knock).

[简体中文](README_zh.md) · [Downloads](https://github.com/huluxiaohuowa/knock/releases) · [Deployment and API](KNOCK.md)


## Screenshot

![Developer console with customer requests and open sessions in the workspace, and history in the sidebar. The screenshot uses test data.](docs/screenshots/server-en.png)
Developer console with customer requests and open sessions in the workspace, and history in the sidebar. The screenshot uses test data.

## How support works

| Who starts | What the other party does | When the work timer starts |
| --- | --- | --- |
| Customer | An engineer matches the device UUID or nickname, enters the six-digit code supplied by the customer, and submits their Ed25519 public key within 30 minutes | When the verified claim succeeds |
| Engineer | On a previously supported device, a customer administrator approves or declines within 30 minutes | When the device installs the approved key |

The initiator sets a work duration in minutes or hours. Both sides see the same requested duration.
When a customer starts a request, the six-digit code appears in V-Knock.
The engineer can type or paste the code into the six boxes on the selected request.
For an engineer's offer, the console shows the target nickname and UUID, and the customer responds with **Approve** or **Decline** in V-Knock.
The developer console accepts a pasted public key or a `.pub` file.
The engineer keeps the private key on their own computer.

When both relay bindings are ready, the console shows the server address,
SSH port and username, a copyable SSH command, and a VOS management link.
The SSH and HTTPS bindings have separate ports in `28000–38000/TCP`.
After a brief relay disconnect, reconnect to SSH or reload the VOS page
using the same ports once the device reconnects within the heartbeat window.
A device can have multiple concurrent support sessions. In the console,
select an owned session and choose **End support** to release its two ports
and key. The customer sees the session as ended.

Select a previously supported device in the left sidebar to offer support. You can remove a device from your list after its active sessions end. A later completed session adds the device again.

The language button in the console header switches between English and Simplified Chinese. The signed-in account retains its selection on the server across browsers.

In a request’s details or **Supported devices**, choose **Rename** to assign a nickname of up to 48 characters. Leave it blank to show the device ID again. Nicknames are saved on the server for your developer account and follow the existing device enrollment. The console displays the device UUID and applies the nickname to later requests from that device.

Password sign-in is shared across tabs opened at the same HTTPS address until the session expires. **Sign out** revokes it. Open **About** in the header for the Knock release number and running control image.

Supported devices are sorted by the most recent successful connection. Drag the sidebar’s right edge to resize it. In session history, choose **Offer support to this device** to target the same device. The console indicates when VOS has read an offer.

## Docker Compose deployment

Download `knock-linux.tar.gz` from the [latest release](https://github.com/huluxiaohuowa/knock/releases/latest)
and verify it against its `SHA256SUMS`. This bundle contains both Linux binaries and the same deployment files for
AMD64 and ARM64. It requires Docker Compose v2, Bash, curl, Python 3,
and flock. The deployment script detects the host architecture, queries Huawei SWR
for the latest stable image tag, and pulls that public image without
a registry login or a GitHub connection on the deployment host. Use `./deploy.sh image` to print the image
or set `KNOCK_VERSION` to select a specific release.

### Prepare the configuration

From the extracted directory, prepare the files under `config/`.

```bash
umask 077
mkdir -p state
cp -n config/knock.env.example config/knock.env
cp -n .env.example .env
```

- Set `KNOCK_SSH_HOST` in `knock.env` to a hostname or IP developers can
  reach. Install the matching `tls.crt` and `tls.key`. The console is at
  `https://<host>:28443/support/`.
- Create `devices.json` as an object mapping device IDs to distinct tokens
  of at least 32 characters, such as `{"device-1":"<unique-device-token>"}`.
  Use `KNOCK_DEVELOPERS_FILE` or `KNOCK_PASSWORDS_FILE` for developer accounts.
- Set `KNOCK_ADMIN_PASSWORD` in the private `.env` file for the `admin`
  account on both interfaces. Set `KNOCK_FRP_DASHBOARD_PORT` and
  `KNOCK_CONTROL_PORT` there to change their defaults of 7500 and 28443.
  The release ships an empty password field.
- Put the FRP token already configured on the devices in each relay's TOML.
  Compose mounts `config/` read-only and persists data in `state/`.
  Configuration, TLS keys, and session data stay on the deployment host.

### Change ports and credentials

| Setting | Where to change it |
| --- | --- |
| FRP dashboard port (7500) and Knock HTTPS port (28443) | Set `KNOCK_FRP_DASHBOARD_PORT` and `KNOCK_CONTROL_PORT` in `.env`. Update the firewall and point V-Knock to the new HTTPS port if it changes. |
| Password for both `admin` logins | Set `KNOCK_ADMIN_PASSWORD` in the private `.env`. |
| FRP listener port and forwarded port pool | Set `bindPort` and `allowPorts` in the applicable TOML. Keep the two support pools separate. |
| FRP token | Replace `auth.token` in the relay TOML with a quoted value. Both support relays and their V-Knock managed client settings must use the same token. For ordinary FRP, use its own TOML and corresponding `frpc` settings. |
| Device tokens and operator token | Edit the device ID’s entry in `config/devices.json` or set `KNOCK_OPERATOR_TOKEN` in `config/knock.env`. Update the matching device credential when rotating a device token. |

Generate new tokens privately, for example with `openssl rand -hex 32`.
There is no shared token in the release. Apply changes by recreating
only the affected container in a maintenance window. For a support relay,
switch new sessions away from it and wait for existing sessions to finish
before changing its listener, port pool, or token.

### Choose a deployment layout

**Use the dual-relay layout below for uninterrupted upgrades.** To run a
single container on a deployment that can tolerate downtime, copy
`config/frps.toml.example` to `config/frps.toml`, fill it in, and start it
as follows. Existing FRP installations can keep their TOML, ports, and tokens.

```bash
./deploy.sh single
docker compose logs knock
```

For a native installation, run `./frps-amd64 -c frps.toml` on AMD64 or
`./frps-arm64 -c frps.toml` on ARM64.

### Use your own domain with automatic HTTPS

The release includes an optional Caddy Compose service for both layouts and
native installs. Open `https://<your-domain>/` to reach the Knock console. The
browser keeps the domain in its address bar. Knock's HTTPS listener must be
reachable from the same host at `127.0.0.1` on its configured control port.

1. Point your domain's `A` record at the server. If you publish an `AAAA`
   record, point it at the same server's reachable IPv6 address. Allow inbound
   TCP 80 and 443 in the firewall and cloud security group, and keep those
   ports free for Caddy. If another web server already owns those ports, add
   this host and an HTTPS proxy to Knock in that server instead.
2. Copy `.https.env.example` to `.https.env`. Set `KNOCK_PUBLIC_DOMAIN` to the
   hostname alone and `KNOCK_CONTROL_PORT` to the actual control port. Put
   the CA certificate that signed Knock's listener certificate at
   `config/control-ca.pem`, or set `KNOCK_UPSTREAM_CA_FILE` to its path. For a
   self-signed listener, use its certificate. If the listener certificate
   does not cover `127.0.0.1`, set `KNOCK_UPSTREAM_TLS_NAME` to an IP or DNS
   name listed in the certificate's Subject Alternative Name.
3. Start the separate HTTPS project from the extracted directory.

   ```bash
   docker compose --env-file .https.env -f compose.https.yml -p knock-https up -d
   docker compose --env-file .https.env -f compose.https.yml -p knock-https logs https
   ```

Caddy issues and renews a public certificate for the configured hostname.
Keep its `caddy-data` volume across upgrades. With the optional service
omitted, Knock uses its existing TLS files and there is no ACME issuance.
Starting or updating this separate project leaves the Knock control and
relay containers running. Existing device URLs and support ports continue
to work. Keep the production `.https.env` and TLS keys local to the deployment.

### Update the console independently

The release includes static console files. From the extracted release, run
`./deploy-console.sh /path/to/https-deployment`. Copy `compose.console.yml`
and `config/console.Caddyfile` to that HTTPS deployment and start the
loopback console with `docker compose -p knock-console -f compose.console.yml up -d`.
Use `config/https.split.Caddyfile` for the HTTPS proxy. It serves the console
through the same public address and sends API requests to the current control
service. For an existing Caddy deployment, validate and gracefully reload the
proxy configuration. Later console releases only require rerunning
`deploy-console.sh`.

In **About**, compare the console and control versions. To display the
rolling-upgrade progress there and in the console, set
`KNOCK_UPGRADE_STATUS_DIR` to the absolute path of that deployment's
`console/` directory when running `deploy.sh upgrade`.

## Upgrade without interrupting support

### Rolling upgrades with Docker

With Knock 0.1.14 and V-Knock 0.0.13 or later, a managed session stays
authorized through a device outage until the original deadline. The console
shows **Waiting for the device to reconnect**. Reuse the original SSH
command and VOS link after the device reconnects. See
[resumable sessions](KNOCK.md#resumable-sessions) for deployment requirements.

With the dual-relay layout in 0.1.12 and later, active SSH and VOS channels
stay up during a relay upgrade. Use V-Knock 0.0.12 or later for managed
relay selection. Devices with an explicit advanced override keep that relay
configuration. Run ordinary FRP traffic separately on its current relay
with its own ports.

For ordinary FRP, keep the existing separate container, or configure
`config/legacy-frps.toml` and start it with
`docker compose -f compose.rolling.yml up -d legacy-frp`. Its dashboard
uses `KNOCK_FRP_DASHBOARD_PORT`. Leave this service running during support upgrades.

**Start the rolling layout.** Copy both example TOMLs and configure the
same FRP token and TLS policy. The examples use FRP listener ports 7100
and 7101 and relay pools 28000–32999 and 33000–38000. Allow the chosen
listeners and pools through the firewall and keep them separate from other
services. Set a separate operator token in `knock.env` and run:

```bash
cp -n config/relay-a.toml.example config/relay-a.toml
cp -n config/relay-b.toml.example config/relay-b.toml
# Edit both TOMLs and config/knock.env before starting containers.
./deploy.sh
```

**Update an existing dual-relay deployment.** Copy `deploy.sh` and
`upgrade-rolling.sh` into the existing Compose directory. Keep the current
Compose files, project name, settings and shared `state/sessions.json`.

```bash
COMPOSE_PROJECT_NAME=knock KNOCK_CONTROL_URL=https://knock.example.com:28443 ./deploy.sh upgrade
```

For a private control certificate, also specify `KNOCK_CONTROL_CA`. Replace
`knock` with the actual Compose project name. The script downloads one target
version, starts the idle relay and checks its listener, then routes new
approvals to it. The original relay continues carrying its established SSH
and VOS connections. Once its sessions have ended, the script replaces it.
It waits for all remaining sessions before replacing control, and briefly
blocks new approvals during that restart. Ordinary FRP and any public
HTTPS proxy run separately and are outside this rotation.

The command can wait for the full authorized session duration. Leave it
running or run it again later. An interrupted control cutover is recovered
on the next invocation. For manual staging, `./deploy.sh upgrade relay-b`
still updates only that idle relay. Single-container installations require
manual admission pause and drain before `./deploy.sh upgrade single --maintenance`.

### Migrate an all-in-one installation

1. Download and check the new release, then run the bundled binary’s `verify -c frps.toml`
   against your current configuration. Test the new server separately with
   separate listeners, test devices, and a separate state directory. Verify
   both SSH and VOS access before touching the live relay.
2. At the existing HTTPS ingress, temporarily block the session creation and
   approval POST routes listed in [the drain procedure](KNOCK.md#draining-before-an-upgrade).
   Keep the old relay running and leave its TCP listeners and session heartbeats
   reachable. Wait for in-flight approvals to finish, then let every
   `approved` or `ready` session end or expire naturally.
3. While admission is still blocked, check the live session state again.
   If any support session is still active, or you cannot block new admissions,
   leave the production process running and postpone the cutover. Once drained,
   back up the configuration and state, start the new version on the same
   endpoints, verify HTTPS and both relay paths with a test device, and reopen
   general admission. Keep the previous build ready for rollback.

Restarting an FRP process closes the TCP connections it owns. Drain the old
process before every in-place upgrade, including rollback.

Knock follows upstream [FRP](https://github.com/fatedier/frp) under the
Apache 2.0 license. Server releases are independent of VOS App packages.

The developer console lists a separate SSH command for every eligible device account authorized by the session.

### Automatic enrollment of new devices

Set `KNOCK_SELF_ENROLLMENT=1` in `config/knock.env` on a rolling deployment with session resumption enabled and `KNOCK_SSH_HOST` configured. Upgrade the support relay and control service before enabling enrollment. The VOS app package must point to this HTTPS control service.

The host installer registers a locally generated device credential. The relay accepts a separate credential for each approved session, scoped to that session’s SSH and VOS ports. Keep the existing enrollment state across upgrades.

`PUT /api/v1/sessions/device-self-enrollment` uses a 64-character lowercase hexadecimal bearer credential generated on the device and an empty request body. A successful response contains `{"uuid":"<device-uuid>"}` with HTTP 201 for a new device or 200 on a retry. The endpoint is disabled by default. It returns 400 for a nonempty body, 401 for an invalid or reserved credential, 409 for a conflicting identity, 429 with `Retry-After` when enrollment is throttled, or 500 if the registration cannot be saved. The session resume response also includes `relay_host`, the host for the session-scoped relay connection.
