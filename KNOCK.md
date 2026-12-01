# Knock support API

Knock embeds a device consent API in the upstream 0.67.0 server. Use the
existing `frps -c frps.toml` command and configuration. To enable the API,
set `KNOCK_LISTEN=127.0.0.1:9086` and provide distinct private bearer tokens,
each at least 32 characters, as `KNOCK_DEVICE_TOKEN` and
`KNOCK_DEVELOPER_TOKEN`. For cross-machine tests, place the loopback
listener behind an HTTPS reverse proxy. The relay and dashboard continue
using the addresses declared in the existing TOML. If the optional API
listener cannot start, frps logs the error and continues serving the relay.

The current prototype has one paired device and developer per instance.
It retains the most recent request in memory and clears it on restart.
It exercises approval only and does not create or authorize relay mappings.

## HTTP contract

All requests use `Authorization: Bearer <token>`. POST requests have an
empty body. The following path suffixes are relative to `/api/v1/sessions`.

| Method | Suffix | Credential | Result |
| --- | --- | --- | --- |
| GET | empty | Device or developer | 200, array containing zero or one session |
| POST | empty | Device | 201, creates a pending session valid for 30 minutes |
| POST | `/{id}/request` | Developer | 200, pending → requested |
| POST | `/{id}/approve` | Device | 200, requested → approved |
| POST | `/{id}/deny` | Device | 200, requested → denied |
| POST | `/{id}/end` | Device | 200, pending/requested/approved → ended |

The session object contains a lowercase 32-character hex string `id`,
the `state` string and the UTC RFC 3339 `expires_at` string. Pending,
requested and approved sessions become expired at the deadline. Denied,
ended and expired sessions are terminal. An already applied transition is
idempotent while the session retains that state. A new session replaces a
terminal session.

Application errors have the JSON shape `{"error":"<code>"}`. The API returns
401 `unauthorized` for missing, invalid or wrong-role credentials, 400
`unexpected_body` for a POST with a body, 404 `session_not_found` for an
unknown session, 409 `session_active` when a device starts a second active
session, and 409 `invalid_state` for a transition from another state.
Unknown routes and HTTP methods use the router's default 404/405 response.
Responses use JSON and `Cache-Control: no-store` for all application results.

```sh
curl --fail-with-body -H "Authorization: Bearer $KNOCK_DEVELOPER_TOKEN" \
  https://support.example.com/api/v1/sessions
curl --fail-with-body -X POST -H "Authorization: Bearer $KNOCK_DEVELOPER_TOKEN" \
  "https://support.example.com/api/v1/sessions/$SESSION_ID/request"
```

## 简体中文

Knock 将协助审批 API 集成到 FRP 0.67.0 服务端。原有 TOML 与
`frps -c frps.toml` 启动方式可以沿用。设置 `KNOCK_LISTEN` 启用独立的
回环监听，跨设备访问通过 HTTPS 反向代理接入。设备端与开发者端分别使用
至少 32 字符、彼此不同的 Bearer token。

开发者查询会话列表后申请接入，设备侧可批准、拒绝或结束。本次原型每个
实例只支持一对设备和开发者，默认有效期 30 分钟，当前会话保存在内存。
上表列出接口、状态及错误码。发布版的端口分配和转发会话仍待实现。
