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
| Customer | An engineer claims the request within 30 minutes and supplies their Ed25519 public key | When the engineer submits the key |
| Engineer | On a previously supported device, a customer administrator approves or declines within 30 minutes | When the device installs the approved key |

The initiator sets a work duration in minutes or hours. Both sides see the same requested duration. Both parties see one session ID and
the same six-digit pairing code. The code is for confirmation and takes
no input. The developer console accepts a pasted public key or a `.pub`
file. The engineer keeps the private key on their own computer.

When both relay bindings are ready, the console shows the server address,
SSH port and username, a copyable SSH command, and a VOS management link.
The SSH and HTTPS bindings have separate ports in `28000–38000/TCP`.
After a brief relay disconnect, reconnect to SSH or reload the VOS page
using the same ports once the device reconnects within the heartbeat window.
A device can have multiple concurrent support sessions. Closing a session
releases its two ports and its key without interrupting another engineer.

Select a previously supported device in the left sidebar to offer support. You can remove a device from your list after its active sessions end. A later completed session adds the device again.

The language button in the console header switches between English and Simplified Chinese. The signed-in account retains its selection on the server across browsers.

In a request’s details or **Supported devices**, choose **Rename** to assign a nickname of up to 48 characters. Leave it blank to show the device ID again. Nicknames are saved on the server for your developer account and follow the existing device enrollment. The console displays the device UUID and applies the nickname to later requests from that device.

Password sign-in survives refreshing the current browser tab for the lifetime of the login session. Use **Sign out** to end it.

Supported devices are sorted by the most recent successful connection. Drag the sidebar’s right edge to resize it. In session history, choose **Offer support to this device** to target the same device. The console indicates when VOS has read an offer.

## Install and operate

1. Download the Linux AMD64 or ARM64 archive and verify it against
   `SHA256SUMS` on the same release.
2. Run the included `frps -c frps.toml`. Existing relay configuration,
   clients and the original dashboard continue to work.
3. Configure the optional support listener, TLS files and device/developer
   identities. This setup supports an IP certificate as well as a domain
   certificate. Put password hashes and bearer tokens in protected
   deployment files. See the [operator and API reference](KNOCK.md).
4. Open the **Remote support** page, sign in with an individual account,
   and choose an unclaimed request or a device in your own support history.

## Upgrade without interrupting support

With [separate control and relay processes](KNOCK.md#rolling-relay-upgrades),
start the new relay alongside the old one and switch only new approvals to it.
Existing SSH and VOS channels stay on their original relay, including after a
short reconnect. Retire the old relay after the operator status confirms it
has no active sessions.

An existing all-in-one installation needs this one-time migration:

1. Download and check the new release, then run its `frps verify -c frps.toml`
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
