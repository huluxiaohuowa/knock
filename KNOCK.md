# Knock remote support

Knock embeds the support API in FRP v0.72.0. The existing `frps -c frps.toml`
command and TOML remain valid. Existing FRP client traffic stays on its
current listener. Set `KNOCK_LISTEN=127.0.0.1:9086` and supply distinct private
`KNOCK_DEVICE_TOKEN` and `KNOCK_DEVELOPER_TOKEN` values, each at least 32
characters. Set `KNOCK_SSH_HOST` to the hostname or IP reachable by developers
to enable the SSH workflow. The API listener must bind to a loopback IP.

Place the existing dashboard and the Knock API behind the same HTTPS
reverse proxy. Route `/api/v1/sessions` and its subpaths to the Knock listener
and preserve bearer authentication. Developers open `/static/#/support`, authenticate
with the developer token, and see pending requests automatically. They can
claim a customer request with an Ed25519 public key or request support access
with a proposed duration. Paste the public key or choose its `.pub` file.
The ready session shows a copyable SSH command and,
when configured, the VOS Web link. The developer keeps the corresponding
private key locally and verifies the device's SSH host key through an approved
channel. The prototype pairs one device and one developer identity per
instance and holds the current session in memory.

Knock reserves relay ports from `28000–38000/TCP` for its temporary proxies.
The infrastructure operator allows the necessary inbound range and keeps
any existing rules for regular FRP traffic. If the existing FRP configuration
has an explicit `allowPorts` restriction, that restriction also applies to
Knock. The relay port is allocated dynamically per proxy and is closed when
the session stops. A custom relay for this workflow needs the Knock server's
same allocation behavior.

## HTTP API

Base path `/api/v1/sessions`. Every request uses `Authorization: Bearer <token>`.
Requests with fields use `Content-Type: application/json` and a single object
of at most 8192 bytes. Other POSTs take an empty body. Unknown JSON fields
are rejected.

| Method | Suffix | Role | Body and result |
| --- | --- | --- | --- |
| GET | empty | Device or developer | 200, array containing zero or one session |
| POST | `/start-ssh` | Device | `duration_minutes` integer 1–120, 201 `pending`; the window starts now |
| POST | `/{id}/request-ssh` | Developer | `public_key` single plain OpenSSH Ed25519 key line, 200 `approved` for a customer request |
| POST | `/offer-ssh` | Developer | `public_key`, `duration_minutes` 1–120; 201 `requested`; 30 minutes to respond |
| POST | `/{id}/approve-ssh` | Device | `duration_minutes` 1–requested limit, 200 `approved`; the authorized window starts now |
| POST | `/{id}/ssh-ready` | Device | `port` 28000–38000, `user` non-root account, optional `host` and `web_port` distinct from SSH port in the same range. 204 on first readiness and on identical heartbeat |
| POST | `/{id}/deny` | Device | 200, requested → denied |
| POST | `/{id}/end` | Device | 200, active → ended |
| POST | empty | Device | 201, legacy approval-only flow, pending for 30 minutes |
| POST | `/{id}/request` | Developer | 200, legacy pending → requested |
| POST | `/{id}/approve` | Device | 200, legacy requested → approved |

A session has a lowercase 32-character hex `id`, six-digit string
`pairing_code` (leading zeroes preserved), `state` and UTC RFC 3339
`expires_at`. The pairing code is for visual identity confirmation only.
New SSH sessions include `initiator` (`customer` or `developer`) and integer
`duration_minutes`. With a claimed key, responses include the canonical
`ssh_public_key` and `ssh_key_fingerprint`. Only the developer sees the
`ssh` object (`host`, `port`, `user`) and optional `web_url` while ready.
A device may optionally report a custom relay host, which must be an IP
literal or DNS name. Omission uses `KNOCK_SSH_HOST`. No response fields
contain relay credentials.

Active states are `pending`, `requested`, `approved` and `ready`.
`denied`, `ended` and `expired` are terminal. The device heartbeats
`ready` while the proxy is running. If no heartbeat is received for more
than 10 seconds, the next status read ends the session. The endpoint and
raw public key disappear from terminal responses.

Application errors use `{"error":"<code>"}`. 400 covers `invalid_json`,
`invalid_ssh_public_key`, `invalid_duration`, `invalid_ssh_endpoint`
and `unexpected_body`. 401 `unauthorized` covers missing, wrong-role
or invalid credentials. 404 `session_not_found` covers unknown IDs.
409 covers `session_active`, `ssh_disabled` and `invalid_state`.
500 `session_creation_failed` indicates an internal ID allocation failure.
Unknown routes and methods use the HTTP router's default 404/405 behavior.

## 简体中文

Knock 基于 FRP v0.72.0。原有 `frps.toml` 和启动命令可沿用。协助 API
独立监听回环地址，运营人员用 HTTPS 反向代理将它与管理页面发布到同一域名。
开发者进入「远程协助」菜单，页面自动刷新，凭开发者令牌查看当前会话。
设备和开发者用不同令牌。当前开发版每实例支持一对设备和开发者，会话保存在内存。

客户主动发起时选择 1–120 分钟，同一设备的开发者接单并提交公钥后自动批准。
开发者主动发起时提交公钥和期望时长，客户批准并选定时长后开始计时。
两种方式都有会话 ID 和六位配对码，配对码仅供双方核对。开发者在连接就绪后
可复制 SSH 命令，并在启用 Web 映射时打开 VOS 页面。SSH 私钥留在开发者电脑。
中继端口在 `28000–38000/TCP` 中为本次会话分配，结束后释放。
接口方法、字段、权限、状态和错误码见上表。
