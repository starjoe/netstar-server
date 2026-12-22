# NetStar Server & Events

NetStar is an independent modification of NetBird maintained by starjoe.
NetBird GmbH and the upstream contributors retain their copyrights.
The upstream marks identify the original project and compatible clients.

2026-12-14 · Added optional email recovery for approved local members,
TLS mail delivery, single-use codes, localized forms and recovery audit events.
Release and image tags now append a numbered NetStar revision to the official version.
2026-12-14 · Added daily merge previews and restricted resolution reuse to matching stable releases.

2026-12-22 · Allowed several reviewed conflict resolutions so main and a pending stable release can each use their own.

2026-12-13 · Added capability and permission checks for administrator resets
of local passwords, single-use recovery, session revocation, sign-in prompts
and audit events. Offline builds can link to the bundled Server source.
Added local profile and email editing, TOTP reset, session revocation,
owner confirmation, password length and expiration settings, and audit events.

2026-12-12 · Changes include peer approval, traffic ingestion and storage,
event webhooks, the separate Events process, NetStar sign-in, concurrent
registration fixes, and versioned image packaging. See the source tree and its history for the changes in each build.

| Scope | Terms |
| --- | --- |
| Repository default, including the embedded sign-in templates | BSD-3-Clause, subject to individual file notices |
| `combined/`, `management/`, `signal/`, `relay/` | GNU Affero General Public License v3 (AGPLv3) |
| `management/cmd/events/` and `management/server/selfhosted/` | AGPLv3, as part of Management |
| `proxy/` and `tools/idp-migrate/` | Their own AGPLv3 license files |
| Go runtime, modules and other dependencies | Their respective terms and notices |
| `github.com/netbirdio/wireguard-go` as pinned in `go.mod` | [MIT](https://github.com/netbirdio/wireguard-go/blob/0de46b309cdb/LICENSE) |
| `golang.zx2c4.com/wireguard/wgctrl` | [MIT](https://github.com/WireGuard/wgctrl-go/blob/master/LICENSE.md) |

The Server and Events images contain `/licenses/` with the upstream texts,
authors, this notice, Go terms and linked module notices. Keep applicable
copyrights, conditions and disclaimers with redistributions. The BSD terms
require permission to use contributors' names for endorsement. The software
is provided without warranty as described in the license texts.

The build archive contains the source corresponding to both images, including
build scripts. For a CI image, use its `org.opencontainers.image.revision` at
`https://github.com/starjoe/netstar-server/archive/<revision>.tar.gz`.
When distributing binaries, provide the complete corresponding source under
AGPLv3 §6. When operating modified versions, prominently offer every remote
user free access to the source of the running version under §13. For custom
builds or an external sign-in provider, publish the matching source including
local modifications and link it from the deployment.

2026-12-12 · Reorganized the deployment and licensing guides. Stable releases now include the exact source, build record, notices, image archives and SHA-256 checksums.

## 中文说明

2026 年 12 月 13 日新增管理员重置本地密码、功能与权限检查、一次性临时密码、登录会话撤销、强制改密和审计事件，并支持链接到离线包内的服务端源码。
同日增加本地资料及登录邮箱编辑、验证器重置、单独结束会话、所有者确认、密码长度和有效期配置及对应审计事件。
2026 年 12 月 14 日增加可选的本地用户邮件找回、加密邮件传输、一次性验证码、多语言找回页面及审计事件。
同日调整发布流程，发行版和镜像标签在官方版本号后追加 NetStar 修订号。
同日增加每日合并预检，仅允许匹配的稳定版复用已审核的冲突处理结果。

NetStar 由 starjoe 基于 NetBird 独立维护。2026 年 12 月 12 日的修改涉及设备审批、
并发设备注册、流量采集与存储、事件推送、独立事件进程、登录界面、构建检查及镜像打包。
仓库默认适用 BSD-3-Clause。上表所列服务目录和基于 Management 的 Events
适用 AGPLv3。`go.mod` 中的 WireGuard Go 实现和 `wgctrl` 控制库各采用 MIT，
具体镜像包含的模块以随附清单为准。分发时请保留版权、许可条件、
免责声明和注明日期的修改记录。提供二进制下载时一并提供完整对应源码和构建脚本。
运行修改版时，应在显著位置向所有远程用户免费提供运行版本的对应源码。
使用外部登录或自定义构建时，请在部署界面提供对应源码入口。
2026 年 12 月 12 日更新部署与许可文档，正式发行版增加对应源码、构建记录、修改声明、镜像和校验文件。
