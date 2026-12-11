# Knock remote support

Knock embeds the support API in FRP v0.72.0. The existing `frps -c frps.toml`
command and TOML remain valid. See the [Docker Compose deployment](README.md#docker-compose-deployment)
for a release setup. Set `KNOCK_LISTEN` to an IP and port. For HTTPS,
set `KNOCK_TLS_CERT_FILE` and `KNOCK_TLS_KEY_FILE` and open `/support/`.
The HTTP-only API can listen on loopback. Set `KNOCK_SSH_HOST` to the
hostname or IP that developers use to reach the relay. The original FRP
dashboard uses its own `webServer` settings in the FRP TOML.

Developers authenticate to the Knock console to see pending requests. They can
claim a customer request with its pairing code and an Ed25519 public key or request support access
with a proposed duration. Paste the public key or choose its `.pub` file.
The ready session shows the relay hostname, SSH port, username, copyable SSH
command, and the VOS Web link. The developer keeps the corresponding
private key locally and verifies the device's SSH host key through an approved
channel. Provide private JSON maps from device or developer IDs to distinct bearer
tokens with `KNOCK_DEVICES_FILE` and `KNOCK_DEVELOPERS_FILE`. The earlier
single-pair environment variables remain available for local development.
`KNOCK_STATE_FILE` stores the session history on a private writable volume.
Run one control service per state file. An all-in-one restart revokes ready
sessions. See the standalone control procedure below for rolling deployments.

The developer sidebar lists previously supported devices. To remove one, call
`DELETE /api/v1/sessions/devices/{id}` using your developer Bearer token and
the registered device ID. It returns HTTP 204 on removal, 401
`unauthorized` for invalid credentials, 404 `not_found` when the
device is absent from your list, 409 `active_session` if you still have an
active session on that device, or 500 `persist_failed` if saving fails.
Removal persists, leaves session history intact and prevents new offers
to that device until you complete another support session on it.

Developer language selection is stored per signed-in account. Use the
language button in the console header. The developer Bearer token grants
`GET /api/v1/sessions/preferences` and
`PUT /api/v1/sessions/preferences`. GET returns HTTP 200 with
`{"locale":""}` before the first choice. PUT accepts
`{"locale":"en"}` or `{"locale":"zh-CN"}` and returns the saved value
with HTTP 200. Errors are 401 `unauthorized`, 400 `invalid_locale`, and
500 `persist_failed`. With `KNOCK_STATE_FILE`, Knock saves choices in
the neighboring `<state-file>.preferences.json`.

Knock reserves relay ports from `28000–38000/TCP` for its temporary proxies.
The infrastructure operator allows the necessary inbound range and keeps
any existing rules for regular FRP traffic. If the existing FRP configuration
has an explicit `allowPorts` restriction, that restriction also applies to
Knock. The relay port is allocated dynamically per proxy and is closed when
the session stops. A custom relay for this workflow needs the Knock server's
same allocation behavior.

## Rolling relay upgrades

Run the control service with its existing HTTPS address and a persistent
state directory. Set `KNOCK_CONTROL_ONLY=1`, `KNOCK_STATE_FILE` to the
session store, `KNOCK_RELAY_PORT_FILE` to an operator-owned file containing
one decimal FRP listener port, and `KNOCK_OPERATOR_TOKEN` to a distinct
secret of at least 32 characters. Run `frps` with these and the existing
HTTPS and identity settings. Run each relay with `frps -c its-relay.toml`
without `KNOCK_LISTEN` or `KNOCK_CONTROL_ONLY`.
For containers, mount the selector's parent directory so replacement by
rename is visible inside the container.

Upgrade devices to a V-Knock version that supports `relay_port` before
enabling the selector. Configure the same hostname, FRP token and TLS on
both relays. Use different FRP listener ports and non-overlapping
`allowPorts` inside 28000–38000 for their temporary channels. Keep both
FRP listeners and both channel pools reachable during the upgrade.
Devices with an explicit custom relay keep that configuration and need
their own migration.

1. Start and test the new relay on the alternate listener. Verify both
   directions of TCP forwarding in its port pool from the intended network.
   The production control service and old relay keep running.
2. Atomically replace the selector file with the new FRP listener port.
   Preserve its ownership and permissions, then rename the temporary file
   from the same directory. The control service applies it to new approvals.
   Existing sessions reconnect through their originally assigned relay.
3. Confirm the new `selected_port` via `GET /api/v1/sessions/relay-status`
   and verify both channels of a new test session. Stop the old relay only
   once `active_by_port` omits the old port and, if using the original
   default relay, also omits the `"0"` legacy entry.
4. Roll back new approvals by putting the previous port back in the
   selector. Keep both relays running until the generation being retired
   has no active sessions.

Control-only releases can be restarted separately, with the public HTTPS
address and relay processes unchanged. Use the same state directory, one
writer and a prevalidated binary. Resume device heartbeats within the
client's approximately eight-second retry window. The server restores
only ready sessions with a recent persisted heartbeat and unexpired
authorization. If control cannot reliably resume within that window,
defer its replacement until sessions drain. Separately operated FRP
services that also carry non-Knock traffic need their own maintenance plan.

## Resumable sessions

Use a standalone control service and managed relay selection. Set
`KNOCK_RESUME_ENABLED=1` on control after updating both support relays.
Set `KNOCK_RELAY_STATE_FILE` on each support relay to the same session
snapshot that control writes. Mount the snapshot's **directory** read-only
in the relay containers so atomic replacements are visible. Keep TLS keys
and enrollment credentials outside this directory. The packaged rolling
Compose sets these options and uses `/var/lib/knock/sessions.json`.
V-Knock 0.0.13 and later opt in automatically on the managed relay.

When switching an existing deployment, move its session file and adjacent
history metadata to the shared state directory with the control writer
stopped and all support sessions drained. Use `KNOCK_RESUME_ENABLED=0`
while some support relays still use a version before 0.1.14. Leave ordinary
FRP outside the support relay pool.

An authorized session that has obtained a resume credential enters
`reconnecting` after a heartbeat gap. Its original SSH and VOS relay
ports remain reserved until the device ends the session or its
`expires_at` deadline passes. No traffic reaches an offline device.
The device reopens both channels on the original ports once it reconnects.
Existing clients and advanced relay overrides keep their current behavior.

## Draining before an upgrade

With an HTTPS ingress already in front of Knock, return HTTP 503 for the
following POST paths beneath `/api/v1/sessions` during maintenance:

- The base path itself and the `/start-ssh` and `/offer-ssh` suffixes.
- `/{id}/request-ssh`, `/{id}/approve-ssh`, and the legacy
  `/{id}/request` and `/{id}/approve` suffixes.

Keep session reads, `/{id}/key-installed`, `/{id}/ssh-ready`, and
`/{id}/end` reachable. Keep the original FRP listener and all allocated
relay ports open while sessions drain. Check all accounts through the live
server's session store for `approved` and `ready` sessions after admission
has stopped and in-flight requests have returned. A single developer's list
can omit sessions owned by another developer.

After switching the process, keep admission limited to a test device until
both a new SSH connection and a VOS HTTPS request succeed through their
mapped ports. A deployment with direct HTTPS and no way to gate new
admissions should postpone the production restart. A snapshot of the
current session list alone leaves a race with a newly approved session.

## HTTP API

Base path `/api/v1/sessions`. Every request uses `Authorization: Bearer <token>`.
Requests with fields use `Content-Type: application/json` and a single object
of at most 8192 bytes. Other POSTs take an empty body. Unknown JSON fields
are rejected.

| Method | Suffix | Role | Body and result |
| --- | --- | --- | --- |
| GET | empty | Device or developer | 200, array of visible sessions, newest first |
| GET | `/relay-status` | Operator | No body or query. Returns 200 with integer `selected_port` and object `active_by_port`. Its keys are decimal FRP listener ports and its values are positive counts of approved and ready sessions. Key `"0"` counts sessions without an assigned relay. An empty object means there are none. Returns 401 `unauthorized` for a missing or wrong operator token, 503 `relay_selection_unavailable` for an unreadable selector, and 404 when rotation is disabled. |
| POST | `/logout` | Developer | Empty body; 204, revoke the current password login session |
| GET | `/devices` | Developer | 200, array of previously supported device IDs, newest successful connection first |
| GET | `/device-uuids` | Developer | 200, JSON object mapping visible enrollment IDs to device UUIDs, or `{}` |
| POST | `/device-enrollment-grants` | Trusted enrollment issuer | Empty body. 201 with `grant` and `expires_at` |
| PUT | `/device-enrollment` | Trusted issuer or one-device grant | JSON with `uuid` (canonical UUIDv4) and `device_token` (32 random bytes encoded as 64 lowercase hex digits). 204 on success or idempotent retry |
| PUT | `/device-identity` | Device | JSON `{"uuid":"03dd382c-826d-4d14-9607-6a95d0b9e91b"}`; canonical version-4 UUID. 204 on success |
| PUT | `/device-fallback-account` | Device | JSON `{"account":"vivibit","mode":"host_account"}`; `account` is a non-root SSH account name and `mode` is `host_account` for a built-in host account or `host_agent` for a restored host agent. 204 on success or an unchanged report. 400 `invalid_fallback_account` for a malformed body or invalid account, 500 `fallback_account_store_failed` for a storage failure |
| GET | `/device-aliases` | Developer | 200, JSON object mapping visible active or previously supported device IDs to this developer’s saved nicknames, or `{}` |
| PUT | `/devices/{id}/alias` | Developer | JSON `{"alias":"Workshop"}`; up to 48 printable characters after trimming. Empty string removes the nickname. 204 on success |
| POST | `/start-ssh` | Device | `duration_minutes` positive integer, 201 `pending`; the request is claimable for 30 minutes |
| POST | `/{id}/request-ssh` | Developer | `public_key` single plain OpenSSH Ed25519 key line and `pairing_code` six-digit string supplied by the customer. 200 `approved` for a customer request, starting its work duration |
| POST | `/offer-ssh` | Developer | `device_id` of a previously supported device, `public_key`, positive integer `duration_minutes`; 201 `requested`; 30 minutes to respond |
| POST | `/{id}/approve-ssh` | Device | 200 `approved`; preserves the developer's chosen duration |
| POST | `/{id}/received` | Device | Empty body; 204, record the first time the device’s VOS view reads a developer offer while it is requested |
| POST | `/{id}/key-installed` | Device | Optional JSON `{"installed":true}`; 200 for an approved or ready session; starts the authorized work timer when the device writes the public key. The report names the credential the session accepts. 400 `invalid_key_report` for a malformed body |
| POST | `/{id}/ssh-ready` | Device | `port` 28000–38000, `user` non-root account, `web_port` distinct from SSH port in the same range, and optional `host`. 204 on first readiness and on identical heartbeat |
| POST | `/{id}/resume` | Device owning the session | Empty body and no query. Returns 200 JSON `{"token":"<64 lowercase hexadecimal characters>"}`. The same authorization returns the same credential. Use it as `knock_resume_token` metadata on the two managed FRP proxies only. Missing or wrong-role bearer returns 401, another device or unknown session returns 404, and a disabled capability, missing assigned relay, or unsupported session state returns 409. A request body returns 400 and a state write failure returns 500. |
| POST | `/{id}/deny` | Device | 200, requested → denied |
| POST | `/{id}/decline-request` | Developer | Empty body; 200, unclaimed customer request pending → denied. The device sees the declined result and may start a new request |
| POST | `/{id}/end` | Device or owning developer | Empty body. 200, active → ended and the session keys and relay authorization are revoked. 404 `session_not_found` if unowned. An already-ended owned session is idempotent. |
| POST | empty | Device | 201, legacy approval-only flow, pending for 30 minutes |
| POST | `/{id}/request` | Developer | 200, legacy pending → requested |
| POST | `/{id}/approve` | Device | 200, legacy requested → approved |

A session approved while rotation is enabled includes integer
`relay_port` in 1–65535. This is the FRP connection port, distinct from
the SSH and VOS access ports. It remains assigned for the lifetime of that
session. When omitted, the device uses its configured relay port. Approval
returns 503 `relay_selection_unavailable` if the selector is unreadable.

A session has a lowercase 32-character hex `id`, `state` and UTC RFC 3339
`created_at`, `respond_by` (30-minute response deadline), and `expires_at`
(deadline for the current phase). `access_started_at` is present only after
the work timer starts, and `ready_at` appears once both tunnels are ready.
`device_id` identifies the device and `developer_id` identifies the engineer
who claimed or offered the session when assigned. The six-digit string
`pairing_code` preserves leading zeroes. Device responses include it;
developer responses include it only for developer-initiated offers.
Customer claims return 400 `invalid_pairing_code` for a missing or malformed
code and 403 `pairing_code_mismatch` for a wrong code. Five mismatches on
the same request trigger a one-minute cooldown across developer accounts;
further attempts during the cooldown return 429 `pairing_rate_limited` with
`Retry-After` in seconds. Failed verification leaves the request pending.
Developer offers and customer approval use their existing fields and do not
require a code.
New SSH sessions include `initiator` (`customer` or `developer`) and integer
`duration_minutes`. With a claimed key, responses include the canonical
`ssh_public_key` and `ssh_key_fingerprint`. Only the developer sees the
`ssh` object (`host`, `port`, `user`) and `web_url` while ready. Device accounts only see their own device.
Developer accounts see the open unclaimed queue and their own sessions.
The developer console allows renaming a device in a visible active request or in the previously supported device list. Nicknames are private to the signed-in developer and
follow the enrolled device ID. They are stored in
`<KNOCK_STATE_FILE>.device-aliases.json` when state persistence is configured.
The nickname routes use the same developer bearer token as the device list.
The setter requires a string `alias` and rejects a malformed body or invalid
nickname with 400 `invalid_alias`. An unregistered or ineligible device returns
404 `not_found`. A storage failure returns 500 `persist_failed`.
V-Knock generates a version-4 UUID in the VOS app data volume when none is
present and reports it using its enrolled device token. The UUID is stored
by internal enrollment ID in `<KNOCK_STATE_FILE>.device-uuids.json`. 400
`invalid_uuid` rejects malformed UUIDs; 409 `device_uuid_conflict` rejects a
UUID already bound to another device. The authenticated enrollment still
owns historical sessions and nicknames when a missing UUID is generated.
Developers can see UUIDs for sessions they can access.

A device without a host agent logs in with a built-in host account and
reports it with `PUT /device-fallback-account`. The account is stored by device
ID in `<KNOCK_STATE_FILE>.device-fallback-accounts.json` and is replaced only
when the account or mode changes. Sessions of that device carry
`fallback_account` and `fallback_mode` so the console can name the account
before the relay endpoint is ready. Every session also carries `ssh_host`, the
relay address developers reach, so the console can name the server while the
per-session port is still unassigned. A session carries `key_installed` once
the device reports whether the session key reached the host account. A device
without the host agent writes that key itself from version 0.1.27 onwards, and
an older device reports nothing and keeps the password login. The console
uses the report to name the credential and the matching SSH command.

`PUT /device-enrollment` is available only when `KNOCK_ENROLLMENT_ISSUER_TOKEN`
is configured. The bearer credential is a separate 32-byte random value
encoded as 64 lowercase hex digits. Keep it in trusted provisioning
infrastructure. Device and developer credentials cannot enroll machines.
The provisioner must authenticate the device before submitting its UUID and
the credential generated for that device. Never include the issuer credential
in a public app package or share it across customer devices. A provisioner can
mint a one-device grant and pass it to a single VOS host. It is valid for
seven days and can only be retried for the same UUID and device credential
after the first successful registration. A grant cannot mint further
grants or access support sessions.

An enrolled device uses its UUID as its device ID and its own credential for
the normal device API. The server stores only the credential digest in
`<KNOCK_STATE_FILE>.device-enrollment.json`. Back up that registry with the
rest of the control state. Disabling the issuer leaves enrolled devices
working. The endpoint returns 400 for invalid fields or request body, 401
for missing or invalid issuer credentials, 409 if the UUID or credential
would replace an existing identity, and 500 if the state could not be saved.


A developer can offer support only after a previous session on that device
reached ready and ended. Each developer has a separate session and key. A developer can decline an unclaimed customer request from the queue. A concurrent claim or expiry prevents that state change.
A device may optionally report a custom relay host, which must be an IP
literal or DNS name. Omission uses `KNOCK_SSH_HOST`. No response fields
contain relay credentials.

For a developer offer, optional UTC RFC 3339 `received_at` records the first VOS receipt. The receipt alone leaves the session awaiting approval. An unavailable owned offer returns 404 `session_not_found`. A request of the wrong type or state returns 409 `invalid_state`. An empty repeat after the receipt returns 204.

Active states are `pending`, `requested`, `approved`, `ready` and
`reconnecting`. `denied`, `ended` and `expired` are terminal. The device
heartbeats while the proxy is running. After a gap of more than 10 seconds,
the next status read moves a resumed session to `reconnecting` or ends a
legacy session. A matching heartbeat reopens a reconnecting session; a
different endpoint returns 409 `invalid_state`. Eligible device-only reads
include boolean `resume_supported: true`; omission means to use legacy behavior.
The endpoint and
raw public key disappear from terminal responses.

After a relay disconnect, Knock holds each released SSH and VOS port for
the original proxy for 15 seconds. A reconnect within the client and server
heartbeat deadlines can restore both original endpoints. Existing SSH
connections may need to be reopened. The hold does not extend the session
authorization, and neither endpoint can reach a device while its relay is offline.

Application errors use `{"error":"<code>"}`. 400 covers `invalid_json`,
`invalid_ssh_public_key`, `invalid_duration`, `invalid_ssh_endpoint`,
`unexpected_fields` and `unexpected_body`. 401 `unauthorized` covers missing, wrong-role
or invalid credentials. 404 `session_not_found` covers unknown IDs.
403 `previous_support_required` rejects offers to an unassisted device.
409 covers `ssh_disabled` and `invalid_state`. 500 covers
`session_creation_failed` and `session_store_failed`.
Unknown routes and methods use the HTTP router's default 404/405 behavior.

## 简体中文

Knock 基于 FRP v0.72.0。原有 `frps.toml` 和启动命令可沿用。协助 API
独立监听回环地址，运营人员用 HTTPS 反向代理将它与管理页面发布到同一域名。
开发者进入「远程协助」菜单，页面自动刷新，凭开发者令牌查看当前会话。
设备和开发者用不同令牌。设备和开发者分别登记独立身份。启用会话存储后，协助历史可跨服务重启保留。

客户主动发起时选择工作时长（分钟或小时），把 V-Knock 上的六位配对码告知开发者。开发者按设备 UUID 或昵称找到请求，在 30 分钟内填入配对码并提交公钥，验证通过并接单后开始计时。
开发者可对自己协助过的设备提交公钥和时长。客户有 30 分钟批准或拒绝，
批准后按设备写入公钥的时间开始计时。不同开发者可同时协助同一台设备。
开发者主动发起时，客户在 V-Knock 直接批准或拒绝。开发者在连接就绪后
可复制 SSH 命令，并在启用 Web 映射时打开 VOS 页面。SSH 私钥留在开发者电脑。
中继端口在 `28000–38000/TCP` 中为本次会话分配，结束后释放。
接口方法、字段、权限、状态和错误码见上表。

## Direct HTTPS and releases

Use `KNOCK_TLS_CERT_FILE` and `KNOCK_TLS_KEY_FILE` to serve TLS directly on
`KNOCK_LISTEN`, with the developer console at `/support/#/support`. The
certificate may use an IP SAN. Plain HTTP is available only on loopback for
deployment behind an HTTPS ingress. The direct listener exposes the support
API and console assets only.

Configure developer login in `KNOCK_PASSWORDS_FILE` as a private JSON map
from username to bcrypt password hash. Keep the initial administrator
password in deployment configuration. Each login receives an independent
eight-hour bearer token. The token-file and password-file account IDs
identify developers across sessions.

The **Knock server release** workflow builds both Linux architectures
monthly and on demand. Push a `knock-vMAJOR.MINOR.PATCH` tag to publish
signed-off binaries and checksums to GitHub Releases. The server has its
own release flow and no VOS App Store packaging step.

The device readiness request may include `users` with the authorized `vos_support` account. `user` remains the first account for older clients. The developer response exposes the optional list as `ssh.users`.
