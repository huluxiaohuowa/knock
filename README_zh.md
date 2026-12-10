# Knock 远程协助服务端

Knock 是自托管的远程协助中继和开发者协助台。配合
[V-Knock 设备端](https://github.com/ictrektech/v-knock)，开发者可在客户授权的
时限内用普通 SSH 和浏览器排障。

[English](README.md) · [下载](https://github.com/huluxiaohuowa/knock/releases) · [部署与 API](KNOCK.md)


## 界面截图

![开发者协助台主区显示待接单和未结束的会话，历史在左栏。截图使用测试数据。](docs/screenshots/server-zh.png)
开发者协助台主区显示待接单和未结束的会话，历史在左栏。截图使用测试数据。

## 发起与处理协助

- **客户主动发起**：客户设置工作时长（可选分钟或小时）。开发者按设备 UUID 或昵称找到请求，在 30 分钟内填入客户告知的六位配对码并提交 Ed25519 公钥。验证通过并接单后开始计时。开发者也可以拒绝待接单的请求，客户看到结果后可再次发起。
- **开发者主动发起**：开发者从自己曾协助过的设备中选目标，提交公钥并填写工作时长（可选分钟或小时）。客户在 30 分钟内批准或拒绝。设备写入获准公钥时开始计时。

客户发起的请求，其配对码显示在 V-Knock 中，开发者可以在接单表单的六格输入框中逐位输入或一次粘贴。
开发者主动发起时，协助台显示目标设备的昵称与 UUID，客户在 V-Knock 直接批准或拒绝即可。
开发者可选择 `.pub` 文件或粘贴公钥，私钥留在开发者电脑。

两条映射就绪后，协助台显示服务器地址、SSH 端口、用户名以及 VOS 管理页链接。
两个端口从 `28000–38000/TCP` 中独立分配。可以同时协助同一台设备，结束某条
会话只断开该会话，释放其端口和临时公钥。
设备在心跳窗口内恢复中继后，可用原端口重连 SSH 或刷新 VOS 页面。

在左栏选择曾协助过的设备，即可在右侧发起协助。设备上的会话结束后可以从自己的列表删除该设备，之后完成新的协助会话时会重新加入。

协助台右上角可切换简体中文与英文。登录后语言偏好保存在服务器上，换浏览器后也会按账号恢复。

在待接单详情、当前协助详情或「历史协助设备」点「改名」可设置最多 48 个字符的昵称，留空保存可清除。昵称按开发者账号保存在服务端，并跟随原来的设备登记。协助台会显示设备 UUID，同一设备再次发起请求时会显示已有昵称。

在当前浏览器标签页刷新协助台时，会沿用仍有效的密码登录会话。需要结束会话时点「退出登录」。

历史协助设备按最近成功连接时间倒序排列。侧栏右边缘可拖动调整宽度。在协助历史里点「向此设备发起」可直接向该会话对应设备发出邀请。协助台会显示 VOS 是否已读取邀请。

同一浏览器用相同 HTTPS 地址打开新标签页时，可继续使用当前登录会话。点击页头「关于」可查看 Knock 版本和当前控制服务镜像。

控制台可选中自己负责的会话并点击「结束协助」。只会撤销该会话的两个访问端口和临时公钥。

## Docker Compose 部署

从 [最新 Release](https://github.com/huluxiaohuowa/knock/releases/latest)
下载 `knock-linux.tar.gz`，用同版 `SHA256SUMS` 校验后解压。AMD64 和 ARM64
共用这一个部署包。主机需要 Docker Compose v2、Bash、curl、Python 3 和 flock。
部署脚本会识别主机架构，直接查询华为云 SWR 的最新正式标签并匿名拉取公开镜像。
部署机器无需访问 GitHub，可以在其他机器下载并校验安装包后再传过去。
可以用 `./deploy.sh image` 查看镜像地址，或设置 `KNOCK_VERSION` 固定版本。

### 准备配置

在解压目录执行以下命令，再填写 `config` 下的文件。

```bash
umask 077
mkdir -p state
cp -n config/knock.env.example config/knock.env
cp -n .env.example .env
```

- 把 `knock.env` 中的 `KNOCK_SSH_HOST` 改为开发者可访问的域名或 IP，
  放入匹配的 `tls.crt` 和 `tls.key`。协助台使用
  `https://<域名或IP>:28443/support/`。
- 创建 `devices.json`，内容是设备 ID 到令牌的 JSON 对象，例如
  `{"device-1":"<各设备独立令牌>"}`。每个令牌至少 32 个字符。
  也可用 `KNOCK_DEVELOPERS_FILE` 或 `KNOCK_PASSWORDS_FILE` 添加开发者账号。
- 在私有 `.env` 填写 `KNOCK_ADMIN_PASSWORD`。两个入口都用这个值登录
  `admin`。`KNOCK_FRP_DASHBOARD_PORT` 默认 7500，`KNOCK_CONTROL_PORT`
  默认 28443，可在同一文件中修改。发布包只含空密码模板。
- FRP TOML 中填入设备端已配置的 FRP 令牌。Compose 以只读方式挂载
  `config/`，状态保存在 `state/`。配置、TLS 私钥和状态留在部署主机。

### 修改端口和令牌

| 设置 | 修改位置 |
| --- | --- |
| FRP 管理页端口（7500）和 Knock HTTPS 端口（28443） | 在 `.env` 修改 `KNOCK_FRP_DASHBOARD_PORT` 和 `KNOCK_CONTROL_PORT`。同步更新防火墙。如果修改 HTTPS 端口，也要更新 V-Knock 的协助服务地址。 |
| 两个入口的 `admin` 密码 | 在私有 `.env` 修改 `KNOCK_ADMIN_PASSWORD`。 |
| FRP 监听端口和转发范围 | 修改相应 TOML 的 `bindPort` 和 `allowPorts`。两套协助中继的转发范围不能重叠。 |
| FRP token | 修改中继 TOML 的 `auth.token`，值保留引号。两套协助中继与 V-Knock 设备端的受管配置必须使用相同 token。普通 FRP 单独修改其 TOML 和对应的 `frpc`。 |
| 设备令牌和运维令牌 | 在 `config/devices.json` 修改对应设备的令牌。运维令牌在 `config/knock.env` 的 `KNOCK_OPERATOR_TOKEN`。轮换设备令牌时，同步更新设备端。 |

可在部署主机用 `openssl rand -hex 32` 生成新令牌。发布包只提供配置模板。
端口或凭据变更时，在维护窗口只重建受影响的容器。协助中继要先把新会话
切到另一侧，等原有会话结束后再修改。

### 选择部署方式

**需要后续升级不断开已建立的协助时，直接用下文的双中继部署。**
单容器适用于允许停机的部署。将 `config/frps.toml.example` 复制为
`config/frps.toml` 并填好配置后，可以这样启动。旧版普通 FRP 可沿用自己的
TOML、监听端口和令牌。

```bash
./deploy.sh single
docker compose logs knock
```

同一个包也包含两个原生二进制。AMD64 运行 `./frps-amd64 -c frps.toml`，
ARM64 运行 `./frps-arm64 -c frps.toml`。

### 使用自己的域名和自动 HTTPS

安装包中的可选 Caddy Compose 服务适用于两种 Compose 布局和二进制部署。
打开 `https://<你的域名>/` 即可进入 Knock 控制台，浏览器地址栏保留域名。
Caddy 在同一台服务器上通过 `127.0.0.1` 和现有控制端口访问 Knock 的 HTTPS 监听。

1. 将域名的 `A` 记录指向服务器。如果设置了 `AAAA` 记录，也要指向这台服务器可访问的 IPv6 地址。
   在防火墙和云安全组放行入站 TCP 80 和 443，确保端口可供 Caddy 使用。
   如果已有 Web 服务占用这两个端口，在现有 Web 服务中为这个域名配置 HTTPS 并反代到 Knock。
2. 将 `.https.env.example` 复制为 `.https.env`。`KNOCK_PUBLIC_DOMAIN` 只填域名，
   `KNOCK_CONTROL_PORT` 填 Knock 实际监听的控制端口。把签发 Knock 监听证书的 CA 证书放到
   `config/control-ca.pem`，也可以用 `KNOCK_UPSTREAM_CA_FILE` 指定其路径。Knock 使用自签证书时，
   使用该证书本身。如果 Knock 监听证书的 SAN 不包含 `127.0.0.1`，将 `KNOCK_UPSTREAM_TLS_NAME`
   设为 SAN 中包含的 IP 或域名。
3. 在解压目录启动独立的 HTTPS 项目。

   ```bash
   docker compose --env-file .https.env -f compose.https.yml -p knock-https up -d
   docker compose --env-file .https.env -f compose.https.yml -p knock-https logs https
   ```

Caddy 为配置中的域名签发和续期公网证书，升级时保留 `caddy-data` 卷。
未启用此服务时，Knock 继续使用原有 TLS 文件，不触发 ACME 签发。
新增或更新这个独立项目时，现有 Knock 控制服务和中继继续运行，设备原有地址和协助端口仍可使用。
实际部署的 `.https.env` 和私钥保存在部署机器上。

### 独立更新控制台前端

发布包包含独立的静态控制台。解压后运行 `./deploy-console.sh /HTTPS部署目录`，
将 `compose.console.yml` 和 `config/console.Caddyfile` 复制到 HTTPS 部署目录，
运行 `docker compose -p knock-console -f compose.console.yml up -d` 启动本机前端。
HTTPS 代理使用 `config/https.split.Caddyfile`，同一个域名下的 API 仍交给现有控制服务。
已有 Caddy 部署应先验证配置再平滑重载。后续更新前端只需再次运行 `deploy-console.sh`。

「关于」分别显示控制台和控制服务版本。执行 `deploy.sh upgrade` 时将
`KNOCK_UPGRADE_STATUS_DIR` 指向 HTTPS 部署的 `console/` 绝对路径，就能在控制台和
「关于」里看到升级进度，包括正在等待旧中继或全部协助结束。

## 升级时保留现有协助

### 用 Docker Compose 滚动升级

Knock 0.1.14 和 V-Knock 0.0.13 起，受管设备掉线时会保留协助到原授权截止
时间。界面显示「等待设备重连」。设备恢复后，继续使用原 SSH 命令和 VOS 链接。
部署要求见[会话恢复](KNOCK.md#resumable-sessions)。

从 0.1.12 开始，双中继部署可以在升级中继时保持现有的 SSH 和 VOS 通道。
设备端需要使用支持受管中继选择的 V-Knock 0.0.12 或更新版本。已有高级中继
覆盖的设备继续使用它显式配置的入口。普通 FRP 服务独立部署并继续运行，
其监听端口和映射端口必须与下例分开。

普通 FRP 可以沿用现有独立容器，也可另配 `config/legacy-frps.toml`，再用
`docker compose -f compose.rolling.yml up -d legacy-frp` 启动。普通 FRP 的
管理页使用 `KNOCK_FRP_DASHBOARD_PORT`。后续协助升级保持这个容器运行。

**首次启动双中继。** 复制两个 TOML 示例并填入相同的 FRP 令牌和 TLS 设置。
示例使用中继入口 7100、7101，转发范围 28000–32999、33000–38000。
按实际部署开放这些端口，选择与现有业务不冲突的端口。给 `knock.env` 中的
`KNOCK_OPERATOR_TOKEN` 设置独立的运维令牌，然后执行：

```bash
cp -n config/relay-a.toml.example config/relay-a.toml
cp -n config/relay-b.toml.example config/relay-b.toml
# Edit both TOMLs and config/knock.env before starting containers.
./deploy.sh
```

**一键滚动升级现有双中继部署。** 将 `deploy.sh` 和 `upgrade-rolling.sh`
复制到原 Compose 目录，保留现有 Compose 配置、项目名和共享的 `state/sessions.json`。

```bash
COMPOSE_PROJECT_NAME=knock KNOCK_CONTROL_URL=https://knock.example.com:28443 ./deploy.sh upgrade
```

控制服务使用私有 CA 时，同时指定 `KNOCK_CONTROL_CA`。项目名按实际部署填写。
脚本会锁定本次升级版本，先更新空闲中继并检查监听端口，再把新批准的会话切过去。
已有 SSH 和 VOS 连接仍由旧中继承载，直到会话结束才替换该中继。
控制服务会等全部会话结束后更新，并在重启期间暂缓新批准。
普通 FRP 和公网 HTTPS 入口独立运行。

等待时间取决于协助的授权时长。可以让命令继续等待，也可以稍后重新执行。
如果控制服务切换时命令被中断，下次执行会恢复切换。需要手动分步时仍可用
`./deploy.sh upgrade relay-b` 单独更新空闲中继。单容器部署须先暂停接入并排空，再运行
`./deploy.sh upgrade single --maintenance`。

### 从一体部署迁移

1. 下载并校验新版，用对应架构的二进制执行 `verify -c frps.toml` 检查当前配置。用独立的监听地址、测试设备和状态目录验证新版，确认 SSH 和 VOS 两条通道都可用。
2. 在现有 HTTPS 入口临时拦截[排空步骤](KNOCK.md#draining-before-an-upgrade)所列的会话创建和批准接口。旧中继继续运行，保留转发端口和心跳。等正在处理的批准请求返回，再等所有 `approved` 和 `ready` 会话自然结束或到期。
3. 保持暂停接入，再次检查线上会话。如果仍有协助，或无法暂停新会话接入，就保留线上进程并推迟切换。排空后备份配置和状态，沿用原入口启动新版，确认 HTTPS 正常并用测试设备验证 SSH 和 VOS 两条通道，再恢复接入。保留上一版供回滚。

FRP 进程重启会关闭它持有的 TCP 连接。每次原地升级或回滚前都要先排空线上协助。

Knock 基于 Apache 2.0 许可的 [FRP](https://github.com/fatedier/frp)，独立在
GitHub 发布，设备端 V-Knock 按 VOS 应用流程交付。

同一会话授权多个设备账号时，协助台分别显示每个账号的 SSH 命令。

### 新设备自动登记

在启用了会话恢复的滚动部署中，在 `config/knock.env` 设置 `KNOCK_SELF_ENROLLMENT=1`，并配置 `KNOCK_SSH_HOST`。启用前先升级协助中继和控制服务。VOS 应用包须指向这个 HTTPS 控制服务。

宿主机脚本会登记本机生成的设备凭据。中继按批准的会话发放独立凭据，只允许建立该会话的 SSH 和 VOS 两个通道。升级时保留已有登记状态。

`PUT /api/v1/sessions/device-self-enrollment` 接受设备生成的 64 位小写十六进制 Bearer 凭据，请求体为空。首次登记返回 HTTP 201，重复登记返回 200，响应均为 `{"uuid":"<设备 UUID>"}`。接口默认关闭。请求体非空返回 400，凭据无效或为保留凭据返回 401，身份冲突返回 409，限流返回 429 和 `Retry-After`，存储失败返回 500。会话恢复接口还返回 `relay_host`，供客户端连接该会话的中继。
