<img src="netstar.png" width="64" alt="NetStar">

# NetStar Server & Events

**English** · [简体中文](README.zh-CN.md) · [Releases](https://github.com/starjoe/netstar-server/releases) · [Deployment guide in Chinese](SELFHOST.md) · [Dashboard](https://github.com/starjoe/netstar-dashboard)

NetStar adds peer approval, searchable traffic records and HTTPS event delivery to a self-hosted NetBird network. This fork is maintained independently by starjoe and builds on [NetBird](https://github.com/netbirdio/netbird). Existing deployments can keep their NetBird clients, domain, identity provider and Management data.

Use this edition for **one organization and one Management instance**. Run Server and Events on the same host using images from the same build. Release images target Linux amd64.

## What changes from NetBird Community Edition

| Task | Upstream self-hosted Community Edition | NetStar additions |
| --- | --- | --- |
| Enroll a peer | Register with SSO or a Setup Key, then apply network policies | Optional approval for new peers. Pending peers can reach Management only. Existing peers keep their access. |
| Investigate a connection | Manage peers, networks and policies and review administrative activity | Collect flows for selected groups. Filter seven days of records by time, source, destination, direction, protocol and event type. |
| Feed a log collector | Review audit events in the UI or API | Enable HTTPS delivery separately for traffic and audit events. Receivers deduplicate using `Idempotency-Key`. |
| Deploy and store data | Combined `netbird-server` and a dashboard | Add `netbird-events`, a dedicated event volume and two ingress routes. The Dashboard can also run independently. |

Management authorizes Dashboard requests, controls enrollment and configures reporting on NetBird clients. Events accepts flow reports, writes SQLite records and delivers webhooks. Both processes share an event database and a Unix socket in `events_data`. Only Server mounts the main Management volume. [Management changes](management/server/selfhosted/) · [Events entry point](management/cmd/events/) · [Upstream editions](https://docs.netbird.io/selfhosted/enterprise)

## Reset a local user's password

Use the paired NetStar releases in the installation example and enable the embedded IdP and local sign-in. The optional Events service is not required. An Owner or Admin who can update users can reset an active ordinary local user in the same account. The action excludes self, privileged roles, service users, pending or blocked users, external identities, child-account access and personal access tokens.

`GET /api/selfhost/capabilities` reports `local_password_reset` for the caller. The Dashboard checks again on confirmation. `POST /api/selfhost/users/{userId}/reset-password` independently checks authorization and returns `temporary_password` and `expires_at` once with `Cache-Control: private, no-store`. Use HTTPS and keep request and response bodies out of logs. By default the user has 30 minutes to set a new password through the local sign-in page, then signs in again. A new reset supersedes the previous one. Expiration does not restore the old password.

The Server invalidates local sign-in sessions and refresh tokens and rejects pre-reset JWTs. MFA, personal access tokens and existing device tunnels are unchanged. Audit events use `user.password.reset` and `user.password.change`. Use the external provider for federated passwords. Back up Management and Dex together. An outstanding reset depends on the new Server, including after expiry. Have users finish before rollback. A downgrade also removes the new JWT revocation check.

## Optional email recovery

Email recovery is disabled by default. It runs on the embedded local sign-in page and works with a single Management instance. Verify ownership of each mailbox through an independent channel. Obtain the local member's exact `id` and email from the authenticated `/api/users?service_user=false` response. An administrator-entered address alone does not establish ownership. Only active ordinary local members are eligible. Owners, administrators, external identities, service users, blocked users and users pending approval are excluded.

Set the following variables on the Management service, supply secrets through your deployment's secret manager and restart. Invalid or incomplete settings with recovery enabled prevent startup.

| Variable | Value |
| --- | --- |
| `NB_SELFHOST_EMAIL_RECOVERY` | `true` to enable, `false` or unset to disable |
| `NB_SELFHOST_RECOVERY_USERS` | JSON object mapping each approved Management user ID to one verified address, for example `{"<local-user-id>":"member@example.org"}`. Replace the placeholder with the real ID. |
| `NB_SELFHOST_SMTP_ADDR` | SMTP hostname and port, for example `smtp.example.org:465`. Requires implicit TLS with a trusted certificate and AUTH PLAIN. |
| `NB_SELFHOST_SMTP_FROM` | Sender mailbox without a display name |
| `NB_SELFHOST_SMTP_USERNAME`, `NB_SELFHOST_SMTP_PASSWORD` | Dedicated SMTP account and credential |

Use HTTPS and forward `/oauth2/` to the Server. Preserve the external host. Keep form bodies out of logs. Choose **Forgot password?** on the local login page. Enter the code only on that same site, then return to the original tab and sign in again. The request response is the same for all addresses. The code expires after 10 minutes or five incorrect attempts. A repeated request during the validity window will not replace the code. Use **I have a code** to reopen the form. The Server stores only a digest in memory. Restarting it discards all outstanding codes. Rate limits are per instance. Add per-client throttling at the trusted reverse proxy.

The Server checks the current member ID, role, email in both stores, and password state again at redemption. A pending administrator reset takes precedence. Remove obsolete entries and reverify ownership after any address change. Requesting a code keeps existing logins active. Completing recovery ends local sessions, preserves MFA and requires a normal sign-in. Audit events are `user.local.recovery.sent` and `user.local.password.recovered`. The former means the SMTP relay accepted the message. To turn recovery off, unset the switch and restart. This does not undo password changes.

For same-origin offline builds, use `--build-arg NETSTAR_BUNDLED_SOURCE=1` only when the Dashboard serves this exact Server source at `/licenses/server-source.tar.gz`.

## Manage local users

The same restrictions on operators and targets apply. Each action has a separate capability. Send a POST to `/api/selfhost/users/{userId}/` followed by the action name. Include `expected_email` from the displayed record. A stale address returns HTTP 409. Older Dashboard versions can still send an empty reset request.

| Action | Capability | Additional requirements | Audit event |
| --- | --- | --- | --- |
| `profile` | `local_profile_edit` | Supply `expected_name`, `name` and `email`. Requires SQL-backed embedded Dex. | `user.local.profile.update` |
| `profile` with a new email | `local_email_edit` | Local Owner confirms with their own `current_password`. Resolve pending resets and conflicting users or invitations first. | `user.local.profile.update` |
| `reset-mfa` | `local_mfa_reset` | Local Owner confirms with their own `current_password`. Requires enabled local MFA and a confirmed TOTP enrollment. | `user.local.mfa.reset` |
| `revoke-sessions` | `local_session_revoke` | One user per request. A pending password reset remains valid. | `user.local.sessions.revoke` |

Verify the person's identity before resetting MFA. The next sign-in requires a new TOTP enrollment. Changing the email marks it unverified. Both operations end existing local sessions and preserve the password, personal tokens and connected devices. A name-only edit preserves sessions. Management and Dex commit separately. If a write fails, check both stores and the audit log before retrying. A compensating update cannot restore an ended session. Rolling back the image retains modified profiles and authenticator changes.

Set these environment variables on the Management service and restart it. Invalid values prevent local account management from starting.

| Variable | Default | Accepted values |
| --- | --- | --- |
| `NB_SELFHOST_PASSWORD_MIN_LENGTH` | `8` | 8–64 Unicode characters for new passwords, including setup and invitations. The maximum is 72 UTF-8 bytes. |
| `NB_SELFHOST_RESET_TTL` | `30m` | A duration from `5m` to `1h` in whole seconds for newly issued temporary passwords. |

Password changes and invitation acceptance require an uppercase letter, a digit and a special character. Existing passwords keep working. The client can read `local_password_min_length` and eligible administrators can read `local_reset_ttl_seconds` from the capabilities endpoint.

## Install on a combined deployment

For a new network, start with the [self-hosting quickstart](https://docs.netbird.io/selfhosted/selfhosted-quickstart). Run the commands below in the original Compose project with `docker-compose.yml`, the `netbird-server` and `dashboard` services and the `netbird` network. Migrate legacy split deployments first. The [deployment guide](SELFHOST.md) covers existing event databases and custom proxies. [Official combined-container migration](https://docs.netbird.io/selfhosted/migration/combined-container)

### 1. Download and check the images

The example uses GitHub CLI, Server `v0.85.1-netstar.1` and Dashboard `v2.101.0-netstar.1`. Each follows its own upstream version. Check your installed versions, save the original image digests and back up configuration, Management data and any event volume before switching. Use separate download directories because both releases include files with the same names.

```sh
gh release download v0.85.1-netstar.1 -R starjoe/netstar-server -D server
gh release download v2.101.0-netstar.1 -R starjoe/netstar-dashboard -D dashboard
(cd server && sha256sum -c SHA256SUMS && docker load -i netbird-server-images-linux-amd64.tar.gz)
(cd dashboard && sha256sum -c SHA256SUMS && docker load -i netbird-dashboard-linux-amd64.tar.gz)
tar -xzf server/source.tar.gz --strip-components=1 --wildcards '*/compose.events.split.yaml'
awk -F/ '/^Source / {print "NETSTAR_SERVER_REVISION=" $NF}' server/BUILD.txt
```

### 2. Configure and start

Copy the printed `NETSTAR_SERVER_REVISION` into `.env` so the Dashboard links to the running backend source. Set `NETBIRD_DOMAIN` to your hostname. Generate `NB_SELFHOST_FLOW_SECRET` with `openssl rand -base64 32` on first installation and reuse its value on upgrades. For a custom proxy, send `/flow.FlowService/` over h2c and `/ws-proxy/flow` with WebSocket Upgrade to `netbird-events:8080`. [Compose overlay](compose.events.split.yaml) · [Proxy configuration](SELFHOST.md#自有反向代理)

```sh
docker compose -f docker-compose.yml -f compose.events.split.yaml config --quiet
docker compose -f docker-compose.yml -f compose.events.split.yaml up -d --pull never netbird-server netbird-events dashboard
docker compose -f docker-compose.yml -f compose.events.split.yaml ps
```

### 3. Check the deployment

- Sign in and verify peers, policies and an existing connection. Enable approval under **Settings → Authentication**, register a test peer and approve it in **Peers**.
- Enable traffic reporting in **Settings → Network Resources**. Choose a group, make a connection and find the flow in **Traffic Events** or the peer details.
- For delivery, set `NB_SELFHOST_FLOW_WEBHOOK` to an HTTPS endpoint and `NB_SELFHOST_FLOW_WEBHOOK_ACCOUNT` to the account ID. Set `NB_SELFHOST_FLOW_WEBHOOK_TOKEN` if needed. Reapply the overlay, then enable delivery in **Audit Events** or **Traffic Events**. Records can contain user IDs, peer information and addresses. Set retention separately at the receiver.

To roll back, resolve pending approvals, save the event volume and stop the three services. Restore the previous images and configuration. If the database schema changed, restore a matching snapshot before starting the earlier version. [Backup and restore](https://docs.netbird.io/selfhosted/maintenance/backup)

## Builds and release policy

[Preview official main](https://github.com/starjoe/netstar-server/actions/workflows/selfhost-preview.yml) runs daily at 22:23 UTC and on demand. It reports the two histories, missing stable commits and conflicting files without changing any branch. An unresolved conflict fails the check. Resolve it on an isolated `upstream-preview/*` branch by merging official `main` into the current `selfhost-traffic`. Test the merge, push the preview and add only its two-parent commit ID as a new line in `.github/upstream-preview` for review. Keep the earlier IDs until a stable release containing the newer change has been merged, because a release may still need them. Never discard fork commits or merge the preview branch into production.

An hourly job checks for stable NetBird releases. A release can reuse a reviewed resolution only when its tag contains the preview's upstream parent, the fork contains its first parent and every conflict stage still matches. Only resolved files are copied into the tag merge. The preview history and unrelated edits stay out. The sync PR builds both processes and tests enrollment, approval, traffic ingestion and delivery. A successful compatibility check on the current base permits automatic merge. Conflicts and failing tests leave the PR open. After resolving them, rerun **Sync official releases** with its PR number. Publication requires the latest official stable release in the build history and verified assets. Preview, sync workflow and documentation maintenance alone do not trigger a release. [Sync workflow](https://github.com/starjoe/netstar-server/actions/workflows/selfhost-upstream.yml) · [Build commands](SELFHOST.md#从源码构建)

GitHub releases and both image tags keep the official `vX.Y.Z` and append `-netstar.N`. Each new upstream version starts at `1`. A new commit on the same version increments `N`. Repeating a published commit preserves its tag and assets. The running version uses `+netstar.N` as build metadata. `BUILD.txt` identifies the upstream revision, NetStar commit, build and image digests. `source.tar.gz` includes source and build scripts for both processes.

Each release links to the full changes and the upstream version. Maintainers can [write version-specific notes](.github/release-notes/README.md) or let the workflow summarize the changes since the previous release.

## Copyright and licenses

NetBird GmbH and the [original authors](AUTHORS) retain their copyrights. NetStar uses an independent name and icon. NetBird identifies the upstream project and supported clients. WireGuard® and its logo are registered trademarks of their owner. [WireGuard trademark policy](https://www.wireguard.com/trademark-policy/) · [Dated changes and notices](NETSTAR-NOTICE.md)

| Scope | Terms |
| --- | --- |
| Repository default | [BSD-3-Clause](LICENSE). Retain copyright, conditions and disclaimers. Endorsement using the copyright holder’s or contributors’ names requires prior written permission. |
| [Combined](combined/LICENSE), [Management and Events](management/LICENSE), [Signal](signal/LICENSE), [Relay](relay/LICENSE), [Proxy](proxy/LICENSE), [identity migration tool](tools/idp-migrate/LICENSE) | AGPLv3. Retain notices and date changes. Provide complete corresponding source and build scripts with binary distributions. Prominently offer all remote users free access to the source of the running modified version. |
| `wireguard-go`, `wgctrl` and other dependencies | The two Go modules use MIT. See `/licenses/` in each image for the applicable dependency terms and credits. |

Verify both downloads under **Source and licenses** in the Dashboard. For custom builds or external sign-in, make the exact running source, including local modifications, available to your users. [AGPLv3 §§5, 6 and 13](management/LICENSE)
