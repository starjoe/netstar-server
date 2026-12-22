<img src="netstar.png" width="64" alt="NetStar">

# NetStar Server & Events

**简体中文** · [English](README.md) · [发行版](https://github.com/starjoe/netstar-server/releases) · [部署、迁移和回滚](SELFHOST.md) · [控制台](https://github.com/starjoe/netstar-dashboard/blob/selfhost-traffic/README.zh-CN.md)

NetStar 为自托管的 NetBird 网络增加新设备审批、流量查询和事件推送。starjoe 基于 [NetBird](https://github.com/netbirdio/netbird) 独立维护此分支。已有部署可以沿用官方客户端、原域名、登录方式和 Management 数据。

适用范围为**单组织、单 Management 实例**。Server 与 Events 必须来自同一次构建，运行在同一台主机上。发行版提供 Linux amd64 镜像。

## 与 NetBird 社区自托管版的差异

| 场景 | 上游社区版 | NetStar 的变化 |
| --- | --- | --- |
| 设备入网 | 通过 SSO 或 Setup Key 注册，按策略访问资源 | 可增加人工审批。开启后新设备在获批前仅连接 Management，已有设备继续按原策略访问。 |
| 排查连接 | 管理设备、网络和访问策略，查看管理审计记录 | 可按设备组开启客户端流量上报，按时间、源、目的、方向、协议和事件类型筛选，流量记录保留七天。 |
| 对接日志平台 | 通过控制台或 API 查看审计事件 | 可分别开启审计和流量事件的 HTTPS Webhook，接收端按 `Idempotency-Key` 去重。 |
| 部署与存储 | 合并式 `netbird-server` 配合控制台 | 增加独立 `netbird-events` 进程、事件卷和两条入口路由。控制台可单独替换。 |

上游仍负责官方客户端和协议的演进。NetStar 在 Management 内处理审批、下发采集配置并校验控制台请求。Events 接收客户端报告、写入 SQLite 并推送记录。两个进程通过 `events_data` 卷共享事件库和 Unix socket。Management 的主数据卷仅挂载给 Server。[服务端改动](management/server/selfhosted/) · [事件进程](management/cmd/events/) · [上游版本说明](https://docs.netbird.io/selfhosted/enterprise)

## 重置本地用户密码

请使用下文示例中的配套 NetStar Server 和 Dashboard，启用内置身份提供方和本地登录，无需单独部署 Events。拥有用户更新权限的所有者或管理员可为同一账户中的正常普通本地用户重置密码。本人、特权角色、服务用户、待审批或已封禁用户、外部身份均不适用。禁止跨子账户操作和使用个人访问令牌调用。

`GET /api/selfhost/capabilities` 按当前登录身份返回 `local_password_reset`。控制台在确认时复查。`POST /api/selfhost/users/{userId}/reset-password` 独立校验权限，仅在本次响应中返回 `temporary_password` 与 `expires_at`，并设置 `Cache-Control: private, no-store`。使用 HTTPS，禁止在代理和日志中记录请求或响应正文。用户须在有效期内（默认 30 分钟）从本地登录页设置新密码，然后重新登录。重复重置会使上一次临时密码失效。临时密码过期后，请重新发起重置，旧密码不会恢复。

服务端清除本地登录会话与刷新令牌，拒绝重置前的 JWT。MFA、个人访问令牌和已建立的设备隧道保留。审计事件为 `user.password.reset` 和 `user.password.change`。外部身份的密码仍在原身份提供方管理。升级前请同步备份 Management 和 Dex 数据。回滚前应完成所有待改密流程，包括已经过期的重置。旧版不识别临时密码，也不会执行新增的 JWT 撤销检查。

## 可选邮件找回

默认关闭，适用于单个 Management 实例和内置本地登录页。请通过独立渠道核实邮箱归属，从登录后的 `/api/users?service_user=false` 响应读取成员的 `id` 和邮箱。创建用户时填写的邮箱本身不能证明归属。仅允许正常的普通本地用户使用。所有者、管理员、外部身份、服务用户、已封禁或待审批用户均不适用。

在 Management 服务配置以下环境变量，使用部署环境的密钥管理工具注入凭据并重启。显式启用后配置无效或不完整会阻止服务启动。

| 环境变量 | 配置 |
| --- | --- |
| `NB_SELFHOST_EMAIL_RECOVERY` | 设为 `true` 启用，设为 `false` 或不设置即关闭 |
| `NB_SELFHOST_RECOVERY_USERS` | 以 Management 用户 ID 为键、已核实邮箱为值的 JSON 对象，例如 `{"<本地用户ID>":"member@example.org"}`。将占位符替换为实际 ID |
| `NB_SELFHOST_SMTP_ADDR` | SMTP 主机名和端口，例如 `smtp.example.org:465`。要求隐式 TLS、可信证书和 AUTH PLAIN 认证 |
| `NB_SELFHOST_SMTP_FROM` | 发件邮箱，不带显示名称 |
| `NB_SELFHOST_SMTP_USERNAME`、`NB_SELFHOST_SMTP_PASSWORD` | 专用 SMTP 账号和凭据 |

请使用 HTTPS，将 `/oauth2/` 转发给 Server 并保留原始主机名。避免记录表单正文。在本地登录页点击 **Forgot password?**，只在自己的同一站点输入验证码，完成后返回原标签页重新登录。所有邮箱的申请提示相同。验证码 10 分钟有效，输错 5 次后失效。有效期内重复申请不会替换验证码，可通过 **已有验证码** 重新打开表单。服务端仅在内存中保留摘要，重启会使所有未用验证码失效。服务端按实例限流，建议在可信反向代理上增加按客户端限流。

提交时会复查用户 ID、角色、两边存储的邮箱及密码状态。管理员发起的未完成重置优先。更换邮箱后需移除旧配置，重新核实归属。申请验证码不会影响已有登录，成功改密后才会结束会话，保留原 MFA 并要求正常登录。审计事件为 `user.local.recovery.sent` 和 `user.local.password.recovered`，前者表示 SMTP 中继已接收邮件。关闭开关并重启即可停用，已修改的密码继续有效。

当控制台与登录页同源且控制台在 `/licenses/server-source.tar.gz` 提供本次构建对应的完整服务端源码时，可用 `--build-arg NETSTAR_BUNDLED_SOURCE=1` 让登录页指向该归档。

## 本地用户管理

操作者和目标用户沿用上面的限制。每项操作均单独声明能力。请求使用 POST，路径为 `/api/selfhost/users/{userId}/` 加上表中的操作名。提交时携带界面显示的 `expected_email`，邮箱已变更时返回 HTTP 409。旧版控制台仍可用空请求重置密码。

| 操作 | 能力字段 | 额外条件 | 审计事件 |
| --- | --- | --- | --- |
| `profile` | `local_profile_edit` | 提交 `expected_name`、`name` 和 `email`，内置 Dex 需使用 SQL 存储 | `user.local.profile.update` |
| `profile` 修改登录邮箱 | `local_email_edit` | 本地所有者用自己的 `current_password` 确认。先处理未完成的重置、重名邮箱和冲突邀请 | `user.local.profile.update` |
| `reset-mfa` | `local_mfa_reset` | 本地所有者用自己的 `current_password` 确认。已启用本地 MFA，用户已绑定 TOTP | `user.local.mfa.reset` |
| `revoke-sessions` | `local_session_revoke` | 每次请求处理一人，保留未完成的密码重置 | `user.local.sessions.revoke` |

重置 MFA 前请核实用户身份，下次登录时该用户须重新绑定验证器。更改登录邮箱后新邮箱标记为未验证。这两项操作都会结束原本地登录会话，保留密码、个人令牌和设备连接。仅改姓名不会结束会话。Management 和 Dex 分别提交数据，出错后请先核对两个存储和审计日志。补偿写入无法恢复已结束的会话。回滚镜像不会撤销资料及验证器变更。

在 Management 服务设置环境变量并重启。无效配置会阻止本地用户管理服务启动。

| 环境变量 | 默认值 | 范围 |
| --- | --- | --- |
| `NB_SELFHOST_PASSWORD_MIN_LENGTH` | `8` | 新密码至少 8–64 个 Unicode 字符，可按需设定。初始化、邀请接受和新建账号也适用，上限均为 72 个 UTF-8 字节 |
| `NB_SELFHOST_RESET_TTL` | `30m` | 新签发的临时密码有效期，`5m` 至 `1h`，精确到整秒 |

改密和接受邀请时需要大写字母、数字和特殊字符。已有密码继续有效。能力接口向本地用户返回 `local_password_min_length`，向符合条件的管理员返回 `local_reset_ttl_seconds`。

## 接入已有部署

首次安装请先按[官方自托管指南](https://docs.netbird.io/selfhosted/selfhosted-quickstart)建好合并式环境。以下命令在原 Compose 项目目录执行，要求已有 `docker-compose.yml`、服务 `netbird-server`、`dashboard` 和网络 `netbird`。自有反向代理、旧版分离部署和已有流量数据库请先看[迁移步骤](SELFHOST.md#从官方自托管覆盖升级)。

### 1. 下载并核验

下例使用 GitHub CLI，示例组合为 Server `v0.85.1-netstar.1` 与 Dashboard `v2.101.0-netstar.1`。两个项目独立编号。升级时先核对现网版本，备份配置、Management 数据库和已有事件卷，记录原镜像摘要。将两个仓库的附件分别保存，避免同名源码和校验文件相互覆盖。

```sh
gh release download v0.85.1-netstar.1 -R starjoe/netstar-server -D server
gh release download v2.101.0-netstar.1 -R starjoe/netstar-dashboard -D dashboard
(cd server && sha256sum -c SHA256SUMS && docker load -i netbird-server-images-linux-amd64.tar.gz)
(cd dashboard && sha256sum -c SHA256SUMS && docker load -i netbird-dashboard-linux-amd64.tar.gz)
tar -xzf server/source.tar.gz --strip-components=1 --wildcards '*/compose.events.split.yaml'
awk -F/ '/^Source / {print "NETSTAR_SERVER_REVISION=" $NF}' server/BUILD.txt
```

### 2. 配置与启动

将上一步输出的 `NETSTAR_SERVER_REVISION` 写入 `.env`，用于指向运行版本的后端源码。`NETBIRD_DOMAIN` 填原域名。首次开通事件服务时用 `openssl rand -base64 32` 生成 `NB_SELFHOST_FLOW_SECRET`，升级时沿用原值。自有反向代理需把 `/flow.FlowService/`（h2c）和 `/ws-proxy/flow`（WebSocket）转发到 `netbird-events:8080`。[覆盖文件](compose.events.split.yaml) · [自有反向代理](SELFHOST.md#自有反向代理)

```sh
docker compose -f docker-compose.yml -f compose.events.split.yaml config --quiet
docker compose -f docker-compose.yml -f compose.events.split.yaml up -d --pull never netbird-server netbird-events dashboard
docker compose -f docker-compose.yml -f compose.events.split.yaml ps
```

### 3. 验证功能

- 登录后先核对设备、策略和原有连接。在 **设置 → 身份验证** 启用审批，用测试设备注册，再到 **设备** 列表批准。
- 在 **设置 → 网络资源** 启用流量事件，选择设备组。发起一次连接后，在 **流量事件** 或设备详情中查找记录。
- 推送需要在 `.env` 中设置 `NB_SELFHOST_FLOW_WEBHOOK`（HTTPS）、`NB_SELFHOST_FLOW_WEBHOOK_ACCOUNT`（账户 ID）和可选的 `NB_SELFHOST_FLOW_WEBHOOK_TOKEN`。重新应用 Compose 配置后，分别在 **审计事件** 和 **流量事件** 开启推送。记录可能含用户标识、设备和网络地址，接收端独立设置保留期。

回滚时先处理待审批设备，备份事件库并停掉扩展服务。恢复原配置和镜像，发生数据库迁移时一并恢复匹配的数据快照。[验证和回滚](SELFHOST.md#验证和回滚)

## 构建与版本跟踪

[官方 main 预检](https://github.com/starjoe/netstar-server/actions/workflows/selfhost-preview.yml)每天北京时间 06:23 运行，也可手动触发。它只读模拟合并，列出双方独有提交数、稳定版缺失提交数和冲突文件。遇到未解决的冲突，预检会报错。请从当前 `selfhost-traffic` 新建 `upstream-preview/*` 分支，合并官方 `main` 并解决冲突。测试后推送适配分支，将双亲合并提交的完整编号在 `.github/upstream-preview` 中新增一行，单独提审。旧编号保留到包含新改动的稳定版合入之后，因为较早切出的稳定版可能仍需要它。请勿丢弃二开提交或把适配分支直接合入正式分支。

每小时检查 NetBird 最新稳定版。只有当正式分支包含适配时的二开基线、官方稳定标签包含适配时的上游提交，且全部冲突文件的三方版本完全一致，才会把审核过的冲突文件用于稳定版合并。适配分支的历史和其他改动不会带入。自动升级 PR 构建两个进程并验证注册、审批、上报和推送。必需测试通过且目标分支仍匹配时自动合并。冲突或测试失败会保留 PR，处理后可在 **Sync official releases** 输入编号重跑。确认已合入官方最新稳定版并校验附件后正式发布。单独维护预检、同步工作流和说明文档不会触发新版本。[同步记录](https://github.com/starjoe/netstar-server/actions/workflows/selfhost-upstream.yml) · [源码构建](SELFHOST.md#从源码构建)

GitHub Release 和两个镜像的标签都保留官方 `vX.Y.Z`，只追加 `-netstar.N`。每个官方版本从 `1` 开始，同一版本下发布新提交时递增，重跑已发布的提交会保留原有标签和附件。程序内部用 `+netstar.N` 标记构建信息。`BUILD.txt` 记录上游提交、NetStar 提交、构建链接和镜像摘要。`source.tar.gz` 包含两个进程的对应源码与构建脚本。

每个发行版都提供完整变更和官方版本链接。维护者可[按版本撰写更新说明](.github/release-notes/README.md)。未单独撰写时，发布流程会自动列出自上一版以来的主要变更。

## 版权与许可

NetBird GmbH 和[原作者](AUTHORS)保留上游版权。NetStar 由 starjoe 独立维护，使用自己的图标。NetBird 名称用于说明来源与兼容性。WireGuard® 及其标志归各自权利人所有。[WireGuard 商标政策](https://www.wireguard.com/trademark-policy/) · [注明日期的修改和第三方声明](NETSTAR-NOTICE.md)

| 适用范围 | 许可与交付要求 |
| --- | --- |
| 仓库默认 | [BSD-3-Clause](LICENSE)。保留版权、许可条件和免责声明。使用原作者或贡献者名义为产品背书需要事先获得书面许可。 |
| [Combined](combined/LICENSE)、[Management 和 Events](management/LICENSE)、[Signal](signal/LICENSE)、[Relay](relay/LICENSE)、[Proxy](proxy/LICENSE)、[身份迁移工具](tools/idp-migrate/LICENSE) | AGPLv3。修改时保留声明并注明修改日期。分发二进制时提供完整对应源码与构建脚本。运行修改版时向所有远程用户显著提供免费源码入口。 |
| `wireguard-go`、`wgctrl` 及其他依赖 | 上述两个 Go 模块采用 MIT。具体编入的依赖和版权文本见镜像内 `/licenses/`。 |

部署后在控制台 **源码与许可** 核对 Server 和 Dashboard 的源码链接。自行修改构建或接入外部登录时，请向用户提供实际运行版本的完整源码，包括本地修改。[许可全文和第 5、6、13 条](management/LICENSE)
