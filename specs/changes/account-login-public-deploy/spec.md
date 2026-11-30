# 账号体系与公网部署

Status: draft

## Problem Statement

当前服务器面向本机/局域网设计：网关 HTTPS 登录**不认证任何凭据**，按来源 IP 直接分配 UID 并签发 token（`docs/deploy.md` 明确写着"不要将服务暴露到公网"）。想让朋友通过互联网连进来玩，现状下任何人扫到 443 就能拿到一个全新账号，无法识别身份、无法封禁，也没有账号概念。

## Solution

运维在管理后台创建账号（用户名 + 密码，绑定一个玩家档案）。朋友侧使用新的 Windows「登陆器」：首次填入服务器域名、账号、密码（本地保存），之后每次点"启动游戏"，登陆器自动完成——调用 Portal 登录接口认证并把当前出口 IP 绑定到账号 → 写 hosts →（首次）安装自签 CA 证书 → 拉起游戏。网关只对"已绑定且账号可用"的来源 IP 签发 token，其余一律拒绝。朋友家动态 IP 变化无感（登陆器每次启动自动重新绑定）。VPS 公网只暴露 443 + 9341。

## User Stories

1. 作为运维，我希望在管理后台创建/禁用账号、重置密码，以便控制谁能进服务器。
2. 作为朋友，我希望一次性配置登陆器后，每次点一下就能进游戏，以便不用关心家里 IP 变化、hosts、证书这些细节。
3. 作为运维，我希望陌生人扫到登录端口时拿不到 token，以便公网暴露不构成安全隐患。
4. 边界：同一出口 IP 被两个账号先后绑定时，**后绑定者胜出**（绑定跟随账号，不拒绝）；小圈子场景可接受。
5. 边界：账号被禁用时，新的登录/绑定被拒绝；已在游戏内的会话不主动踢（v1），token 过期后自然失效。
6. 边界：绑定有有效期（滑动，每次认证刷新）；过期未续的来源 IP 登录被拒。
7. 边界：未认证来源访问登录端点被拒绝时客户端的具体表现**未验证**（该路径只会被陌生人/扫描器命中，已认证朋友不受影响），需实机确认一次。

## Approach 对比

- **A. Tailscale/WireGuard 组网（零代码）**：服务不暴露公网，账号体系由组网工具代管。安全性最高、零开发，但朋友每人要装并登录第三方客户端，且不满足"研究账号体系"的目标。→ 记录为退路，不采用。
- **B. 浏览器 Portal 登录手动绑 IP**：不写客户端工具，但每次出口 IP 变化都要手动开网页登录。→ 体验不可接受，否决。
- **B+. Portal 账号密码认证 + 登陆器自动绑定（采用）**：认证在客户端之外完成（客户端协议不携带凭据，见 Further Notes），绑定由登陆器自动化，朋友侧体验 = 输一次账号密码、以后一键启动。

## Implementation Decisions

### 服务端

- **存储（`internal/store`）**：新增迁移 `00075_accounts.sql`：
  - `account(id, username UNIQUE, password_hash, userid, status, created_at, updated_at)`；`userid` 关联玩家档案，创建账号时**一律新建档案**（公网化全员重开，不迁移旧的按 IP 分配存档）。
  - `account_binding(account_id, ip, expires_at, UNIQUE(ip))`；滑动过期（初定 24h），每次认证刷新。
  - 两表注册进 `repos_integrity.go` 的表归属清单；迁移可重复执行。
- **密码哈希**：bcrypt（`golang.org/x/crypto` 已是依赖）。
- **Portal（`internal/portal`）**：身份模型做**叠加而非替换**——新增账号密码登录 API（`POST /portal/api/account/session`，接收 `{username, password}` JSON）：校验账号 → 建会话 → upsert 绑定（来源 IP ↔ 账号）。现有按来源 IP 认人的登录端点与个人中心保持不动，局域网模式与现有测试不受影响；`identity()` 兼容两种会话来源。v1 账号登录仅提供 JSON API 供登陆器调用，网页登录表单不做。登录接口加限流（按 IP + 用户名）与恒定时间比较，错误提示不区分"用户不存在/密码错"。Portal 会话保持进程内存（重启后重新登录即可），**绑定表持久化**——这是授权的关键状态。
- **网关登录（`internal/gateway/login.go`）**：`handleLogin` 先查绑定表（关联账号启用状态）：命中 → 按绑定账号的 UID 签发 token（现有 token 流程不变）；未命中 → HTTP 403 拒绝、不签发。
  - 新增配置 `gateway.require_account`（默认 `false`，保持现有局域网/测试行为不变；公网部署置 `true`）。回环地址在开关开启时仍按现状放行本机固定 UID，方便运维本机验证。
  - realtime 层不动：`realtime.go` 已拒绝未登记 token，登录层是唯一闸门。
- **管理后台（`internal/admin`）**：新增"账号"页与 API：列表、创建（用户名 + 初始密码，自动建档）、重置密码、启用/禁用。复用现有 JWT 管理认证。
- **不改游戏协议命令**：Portal/Admin 均为 HTTP 接口，不涉及 `command_contract.json`。

### 登陆器（新进程 `cmd/rf4login`，Windows 原生窗口，`-H=windowsgui`）

- GUI 用 `github.com/lxn/walk`（纯 Go、无 CGO，与仓库依赖约束兼容；区别于 `cmd/launcher` 的托盘+网页面板形态，登陆器核心交互是"三个字段 + 启动按钮"，原生窗口更合适）。
- 配置项：服务器域名、账号、密码（本地保存，密码用 DPAPI 加密）、游戏 exe 路径。
- "启动游戏"流程：`POST https://<域名>/portal/api/account/session` 认证并绑定 IP → 确保 hosts 指向（复用 `cmd/launcher/hosts.go` 的写入与重试思路，需管理员权限）→ 首次运行安装随包分发的 `ca.crt` 到受信根（`certutil -addstore Root`）→ 拉起 `rf4_x64.exe -region CN`。
- TLS 自举：`ca.crt` 随包分发，登陆器用它**自建 `x509.CertPool`** 完成自身 API 调用的证书校验（不依赖系统信任区），随后才把同一 CA 装进系统信任区供游戏客户端与浏览器使用——首次运行顺序不矛盾。
- 分发性：登陆器与 `ca.crt` 由运维打包发给朋友（可信渠道）。

### 部署（`docs/deploy.md` 新增「公网部署」章）

- VPS 安全组只开 443/TCP + 9341/TCP；隧道 9401、观测 9500–9502、管理后台绑 `127.0.0.1`，管理后台经 SSH 隧道访问。
- 域名 A 记录指向 VPS；证书沿用单张自签 CA，SAN 覆盖 `api.rf4game.ru`、`api.rf4game.com` 与自有域名（朋友机器装了 CA 后，游戏客户端、浏览器 Portal、登陆器全部受信；v1 不引入 Let's Encrypt——游戏主机名本就需要自签，LE 解决不了全部问题）。
- 配置要点：`advertise_host` 填域名、`require_account: true`、替换全部默认密钥/凭据、按机器规格调 `max_conns`；网关登录接口加按来源 IP 的限流以抗扫描。
- 更新 deploy.md 中"不要暴露到公网"的旧结论，改为公网部署模型说明。

## Testing Decisions

- **单元**：密码哈希校验；绑定 upsert/过期/重绑语义；限流窗口。
- **存储层（真实 SQLite 临时库）**：`00075` 迁移可重复执行；账号 CRUD 与绑定查询；`ValidateTableOwnership` 通过。
- **行为（`internal/testutil` 进程内网关）**：开关开启时——未绑定 IP 登录 403 且不签发 token；已绑定 → 拿到 token 且 realtime 握手通过；禁用账号 → 拒绝；Portal 错误密码 → 401 且触发限流。开关关闭（默认）→ 现有测试全部不变红。
- **回滚**：新测试随改动一并移除；因开关默认关，既有测试不依赖新行为，回滚无遗留红测试。
- **实机**：一台 Windows 客户端 + 登陆器对 VPS 全流程验证一次（含 IP 切换场景：重拨宽带后点启动直接进游戏）；另验证未认证来源访问登录端点时客户端的表现（现象记录进 Further Notes）。

## Out of Scope

- 开放注册、找回密码、邮箱验证。
- 游戏内或 Portal 自助改密码（v1 由运维在后台重置）。
- 同账号多端同时在线的踢线策略。
- Let's Encrypt / 证书自动化。
- 抗 DDoS（仅登录接口限流，不做流量清洗）。

## Further Notes

- [事实] 目标客户端登录请求不携带账号凭据，请求体被直接丢弃（`internal/gateway/login.go` handleLogin，注释明确记载）。
- [事实] realtime 认证只认 `gw_token` 表里的签发记录，未登记 token 一律断开（`internal/gateway/realtime.go`）。
- [事实] `golang.org/x/crypto` 已在 `go.mod`；`cmd/launcher/hosts.go` 已有 hosts 写入与重试实现可参照。
- [假设] 客户端遇到登录 HTTP 403/连接关闭时的 UI 表现未验证；该路径只被未认证来源命中。
- 风险：自签 CA 私钥必须只留在服务器/运维手中；朋友机器安装根证书有被该 CA 中间人的理论风险，分发时附带说明，停玩后指导移除。
- 风险：`account_binding` 按 IP 唯一，熟人圈共用出口 IP（同校园网/同小区宽带）会互相顶掉绑定，出现时用登陆器重认证即可恢复，暂不做更复杂的会话仲裁。
