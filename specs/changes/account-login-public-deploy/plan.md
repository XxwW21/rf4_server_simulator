# 账号体系与公网部署 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 管理后台开号（用户名/密码），朋友用登陆器一键认证绑 IP 进游戏，网关只对已绑定 IP 签发 token，服务可安全暴露公网。

**Architecture:** 认证在客户端之外完成（客户端协议不携带凭据）：Portal 新增账号密码登录 API，认证成功后把来源 IP 绑定到账号（持久化，24h 滑动过期）；网关登录层按来源 IP 查绑定表决定是否签发 token（realtime 层不动，已拒绝未登记 token）；朋友侧 Windows 原生窗口登陆器自动化全流程。

**Tech Stack:** Go 1.27.3+、modernc.org/sqlite（无 CGO）、bcrypt（golang.org/x/crypto 已是依赖）、登陆器 GUI 用 github.com/lxn/walk（纯 Go、Windows-only、新增依赖）。

**Spec:** `specs/changes/account-login-public-deploy/spec.md`

## Global Constraints

- 文档、代码注释、提交信息一律**中文**。
- `go vet ./... + go test ./... + go build ./...` 必须全绿；迁移可重复执行（`IF NOT EXISTS`）。
- 新表必须登记进 `internal/store/repos_integrity.go`，否则 `ValidateTableOwnership` 测试失败。
- `gateway.require_account` 默认 `false`，既有局域网行为与测试全部不受影响。
- 不改游戏协议命令、不动 `command_contract.json`、不动 `CLAUDE.md`。
- 登陆器仅 Windows：GUI 文件加 `//go:build windows`，并提供非 Windows stub，保证 macOS 上 `go build ./...` / `go vet ./...` 不受影响。
- 最小 diff：不顺手重构 `cmd/launcher`（hosts 逻辑在登陆器内写精简版，只参照其重试思路）。

## Review Focus

1. 错误用户名与错误密码的响应必须逐字节一致，且用户不存在时也走一次 bcrypt 比较（时间侧信道）→ Task 2 测试钉死。
2. 绑定过期边界：`expires_ts == now` 视为过期 → Task 1 测试钉死。
3. 同一 IP 被第二个账号绑定：后绑定者胜出 → Task 1 测试钉死。
4. `require_account` 开启但绑定查询出错（DB 故障）：必须拒绝登录，不得放行 → Task 3 测试钉死。
5. 账号被禁用后其已绑定 IP 立即失效（BoundUserid 联查 status）→ Task 1 测试钉死。

---

### Task 1: 存储层——迁移 00075 + account 仓储

**Files:**
- Create: `internal/store/migrations/00075_accounts.sql`
- Create: `internal/store/repos_accounts.go`
- Modify: `internal/store/repos_integrity.go`（RuntimeTables 追加 `"account", "account_binding"`——参照 `admin_user` 的先例，凭据与授权状态属运行时表）
- Modify: `internal/gateway/sqlitestore.go:153`（`NextUserid` 改为委托 `store.DB.NextUserid`，共享计数器只允许一份实现）
- Test: `internal/store/repos_accounts_test.go`

**Interfaces:**
- Produces（后续任务依赖）：
  - `type Account struct { ID, Userid int64; Username, PasswordHash, Status string; CreatedTS, UpdatedTS int64 }`
  - `func (d *DB) CreateAccount(ctx context.Context, username, passwordHash string) (*Account, error)`
  - `func (d *DB) AccountByUsername(ctx context.Context, username string) (*Account, error)`（不存在返回 `sql.ErrNoRows`）
  - `func (d *DB) ListAccounts(ctx context.Context) ([]Account, error)`
  - `func (d *DB) SetAccountStatus(ctx context.Context, id int64, status string) error`（`"active"`/`"disabled"`）
  - `func (d *DB) SetAccountPassword(ctx context.Context, id int64, passwordHash string) error`
  - `func (d *DB) BindAccountIP(ctx context.Context, accountID int64, ip string, ttl time.Duration) error`
  - `func (d *DB) BoundUserid(ctx context.Context, ip string, now time.Time) (uid int64, ok bool, err error)`
  - `func (d *DB) NextUserid(ctx context.Context) (int64, error)`

- [ ] **Step 1: 写失败测试**

`repos_accounts_test.go`，用临时 SQLite（参照 `repos_happy_hour_test.go` 的开库模式）：

```go
func TestCreateAccountAllocatesProfile(t *testing.T)
// CreateAccount("alice", hash) 后：Account.Userid > 0；GetProfile(uid) 存在；
// 重复 username 返回错误。

func TestBindAndResolve(t *testing.T)
// BindAccountIP(id, "1.2.3.4", time.Hour) 后 BoundUserid("1.2.3.4", now) 命中该账号 uid。

func TestBindingExpiryBoundary(t *testing.T)
// expires_ts == now 视为过期：BoundUserid(ip, 绑定时刻+ttl) 不命中。

func TestBindingLastWriteWins(t *testing.T)
// 账号 A、B 先后绑同一 IP：BoundUserid 命中 B 的 uid。

func TestDisabledAccountBindingInvalid(t *testing.T)
// SetAccountStatus(id, "disabled") 后 BoundUserid 立即不命中。

func TestNextUseridSharedCounter(t *testing.T)
// store.DB.NextUserid 连续两次结果递增；与既有 kv "userid_seq" 计数器同键。
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/store -run 'TestCreateAccount|TestBind|TestBinding|TestDisabled|TestNextUserid' -count=1`
Expected: 编译失败（方法不存在）。

- [ ] **Step 3: 写迁移与仓储**

`00075_accounts.sql`：

```sql
CREATE TABLE IF NOT EXISTS account(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  userid INTEGER NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'active',
  created_ts INTEGER NOT NULL,
  updated_ts INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS account_binding(
  ip TEXT PRIMARY KEY,
  account_id INTEGER NOT NULL,
  expires_ts INTEGER NOT NULL
);
```

`repos_accounts.go` 要点：
- `NextUserid`：把 `internal/gateway/sqlitestore.go:153-175` 的 UPSERT 实现原样搬入（含非十进制拒绝重置的保护），gateway 的 `SQLiteStore.NextUserid` 改为 `return s.DB.NextUserid(ctx)`。
- `CreateAccount`：IMMEDIATE 事务内 `NextUserid` → `EnsureProfile(uid)` → INSERT account（status='active'，ts 取 unix 秒）。
- `BindAccountIP`：`INSERT ... ON CONFLICT(ip) DO UPDATE SET account_id=excluded.account_id, expires_ts=excluded.expires_ts`。
- `BoundUserid`：`SELECT a.userid FROM account_binding b JOIN account a ON a.id=b.account_id WHERE b.ip=? AND b.expires_ts>? AND a.status='active'`。
- `repos_integrity.go`：RuntimeTables 追加两表。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/store ./internal/gateway -count=1`
Expected: PASS（含 `ValidateTableOwnership` 相关既有测试）。

- [ ] **Step 5: Commit**

```bash
git add internal/store internal/gateway/sqlitestore.go
git commit -m "feat(store): 账号与 IP 绑定存储（迁移 00075）"
```

---

### Task 2: Portal 账号密码登录 API

**Files:**
- Modify: `internal/portal/portal.go`
- Test: `internal/portal/portal_test.go`（追加）

**Interfaces:**
- Consumes: Task 1 的 `AccountByUsername` / `BindAccountIP`。
- Produces（Task 5 登陆器依赖）：
  - `POST /portal/api/account/session`，请求 JSON `{"username":"...","password":"..."}`（body 上限 4KB）
  - 200 → `{"token":"<hex>","uid":<int64>}`；401 → `{"error":"账号或密码错误"}`（用户名错/密码错/账号禁用逐字节一致）；429 → `{"error":"尝试过多，请稍后重试"}`

- [ ] **Step 1: 写失败测试**

```go
func TestAccountSessionSuccess(t *testing.T)
// 预置账号（bcrypt 哈希）后 POST 正确凭据：200 且含 token、uid；
// account_binding 表出现来源 IP 行；携 token 调 GET /portal/api/profile 返回该 uid 档案。

func TestAccountSessionBadCredentials(t *testing.T)
// 错误密码与不存在的用户名：均 401，body 逐字节相同。

func TestAccountSessionDisabled(t *testing.T)
// 禁用账号用正确密码登录：同一 401 响应。

func TestAccountSessionRateLimit(t *testing.T)
// 同一 IP+用户名连续 5 次失败 → 第 6 次（即使密码正确）429。
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/portal -run TestAccountSession -count=1`
Expected: FAIL（404，路由不存在）。

- [ ] **Step 3: 实现**

`portal.go`：
- 路由 `POST /portal/api/account/session` → `s.accountLogin`。
- 绑定 TTL 常量 `accountBindingTTL = 24 * time.Hour`。
- 内存限流器（`Server` 加字段）：key = `remoteHost(r)+"|"+username`，5 次失败锁 10 分钟，成功清零；与现有 sessions map 一样进程内即可。
- 校验：用户名不存在时用常量 dummy bcrypt 哈希做一次 `bcrypt.CompareHashAndPassword`，错误响应统一 401。
- 成功：复用现有会话 map 发 token（`session.uid = account.Userid`），调 `BindAccountIP`，响应 `{token, uid}`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/portal -count=1`
Expected: PASS（既有测试不受影响）。

- [ ] **Step 5: Commit**

```bash
git add internal/portal
git commit -m "feat(portal): 账号密码登录 API 与 IP 绑定"
```

---

### Task 3: 网关登录闸门 require_account

**Files:**
- Modify: `internal/config/config.go`（Gateway 加字段）
- Modify: `internal/gateway/login.go`
- Test: `internal/gateway/login_require_account_test.go`

**Interfaces:**
- Consumes: Task 1 的 `BoundUserid`。
- Produces: 配置 `gateway.require_account: true` 时，非本机来源必须先经 Task 2 绑定才能登录。

- [ ] **Step 1: 写失败测试**

用 `SQLiteStore` + 临时库构造 `NewLoginServer`（`RequireAccount: true`），httptest 或直接调 handler：

```go
func TestRequireAccountRejectsUnbound(t *testing.T)
// 未绑定来源 IP：403，且 store 未新增任何 token。

func TestRequireAccountBoundLogin(t *testing.T)
// 预置账号+绑定后登录：200，XML 中 userid 为绑定账号的 uid；token 已登记（LookupToken 命中）。

func TestRequireAccountLookupErrorDenies(t *testing.T)
// 注入绑定查询错误：拒绝（5xx/403），不签发 token。

func TestRequireAccountLoopbackBypass(t *testing.T)
// 127.0.0.1 来源：无绑定也放行，走既有本机固定 userid 路径。

func TestRequireAccountOffUnchanged(t *testing.T)
// RequireAccount=false 时未绑定来源照常签发（既有行为回归）。
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/gateway -run TestRequireAccount -count=1`
Expected: 编译失败（配置字段不存在）。

- [ ] **Step 3: 实现**

- `config.Gateway` 加 `RequireAccount bool \`yaml:"require_account"\``（注释：公网账号模式，默认 false）。
- `LoginServer` 加字段 `requireAccount bool` 与 `boundUID func(ctx context.Context, ip string, now time.Time) (int64, bool, error)`。
- `NewLoginServer`：`cfg.RequireAccount` 为真时——store 是 `*SQLiteStore` 则 `s.boundUID = storage.DB.BoundUserid`；否则记 WARN 并装配"一律拒绝"函数（宁拒不放）。
- `handleLogin` 开头：`s.requireAccount` 且来源非回环 → 查 `boundUID`：出错 → 500 不签发；未命中 → 403 不签发；命中 → 用返回的 uid 走既有签发流程（跳过 `useridForRemote`/`nextUserid`）。回环来源保持现状。明文兼容口共用同一 handler，自动覆盖。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/gateway ./internal/config -count=1`
Expected: PASS（含既有登录/兼容口测试）。

- [ ] **Step 5: Commit**

```bash
git add internal/config internal/gateway
git commit -m "feat(gateway): require_account 登录闸门"
```

---

### Task 4: 管理后台账号页

**Files:**
- Create: `internal/admin/accounts.go`
- Modify: `internal/admin/api.go`（注册路由，紧跟 players 路由组之后）
- Modify: `internal/admin/web/index.html`（新增「账号」页，参照现有会员/玩家页的导航与表格模式）
- Test: `internal/admin/accounts_test.go`、`internal/admin/accounts_ui_test.cjs`（参照既有 `*_ui_test.cjs` 模式）

**Interfaces:**
- Consumes: Task 1 的 `CreateAccount`/`ListAccounts`/`SetAccountPassword`/`SetAccountStatus`。
- Produces: `GET /api/accounts`、`POST /api/accounts`（`{username,password}`）、`POST /api/accounts/password`（`{id,password}`）、`POST /api/accounts/status`（`{id,status}`），全部走既有 `auth()` 中间件。

- [ ] **Step 1: 写失败测试**

```go
func TestAccountsCreateAndList(t *testing.T)
// POST 创建 → GET 列表含该账号（username、uid、status=active），响应不含 password_hash。

func TestAccountsValidation(t *testing.T)
// username 不符 ^[a-zA-Z0-9_.-]{3,32}$ 或 password <8 位：400；重复 username：409。

func TestAccountsResetPassword(t *testing.T)
// 重置后旧哈希失效：新哈希能过 bcrypt 校验（或经 Task 2 登录验证）。

func TestAccountsDisable(t *testing.T)
// status=disabled 后列表反映；再次启用恢复。
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/admin -run TestAccounts -count=1`
Expected: FAIL（404）。

- [ ] **Step 3: 实现**

`accounts.go`：四个 handler，密码用 `bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)`；校验失败统一 JSON 错误（参照既有 handler 的错误格式）。`web/index.html` 加导航项与页面：账号表格（用户名/UID/状态/创建时间/操作）+ 创建表单 + 重置密码与启用/禁用按钮；补一个 `accounts_ui_test.cjs` 按既有套路断言页面渲染。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/admin -count=1`（以及仓库既有跑 .cjs UI 测试的方式）
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/admin
git commit -m "feat(admin): 账号管理页与 API"
```

---

### Task 5: 登陆器 cmd/rf4login（Windows 原生窗口）

**Files:**
- Create: `cmd/rf4login/main_windows.go`（walk 窗口：服务器、账号、密码、游戏路径四个字段 +「保存」「启动游戏」按钮 + 日志框；启动时配置齐全则自动执行启动流程）
- Create: `cmd/rf4login/main_other.go`（`//go:build !windows` stub：打印"仅支持 Windows"）
- Create: `cmd/rf4login/client.go`（跨平台纯逻辑）
- Create: `cmd/rf4login/config.go`（跨平台；DPAPI 抽象为接口）
- Create: `cmd/rf4login/dpapi_windows.go`（golang.org/x/sys/windows 调 CryptProtectData）
- Create: `cmd/rf4login/hosts.go`（纯渲染函数跨平台 + Windows 应用部分）
- Create: `cmd/rf4login/cert_windows.go`（CA 安装）
- Modify: `build.ps1`（追加 rf4login 构建，与 launcher 同样 `-H=windowsgui`）
- Modify: `go.mod`（新增 `github.com/lxn/walk`）
- Test: `cmd/rf4login/client_test.go`、`cmd/rf4login/config_test.go`、`cmd/rf4login/hosts_test.go`

**Interfaces:**
- Consumes: Task 2 的 `POST /portal/api/account/session` 契约。
- Produces:
  - `func LoadCAPool(path string) (*x509.CertPool, error)`
  - `func PostAccountSession(ctx context.Context, server, username, password string, pool *x509.CertPool) (token string, uid int64, err error)`
  - `func renderHostsBlock(ip, domain string) string`
  - `type SecretProtector interface { Protect(plain []byte) ([]byte, error); Unprotect(cipher []byte) ([]byte, error) }`

- [ ] **Step 1: 写失败测试**

```go
func TestPostAccountSession(t *testing.T)
// httptest.NewTLSServer（测试 CA）+ LoadCAPool 式 RootCAs：成功响应解析出 token/uid；
// 401 → 返回带服务器错误文案的 error。

func TestConfigRoundTrip(t *testing.T)
// 假 SecretProtector：保存→加载后服务器/账号/密码/游戏路径逐字段一致。

func TestRenderHostsBlock(t *testing.T)
// 输出含受管标记注释与 "ip domain" 行；重复应用幂等（渲染结果可整体替换旧块）。
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./cmd/rf4login -count=1`
Expected: 编译失败。

- [ ] **Step 3: 实现**

- `client.go`：`http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}`，POST JSON，10s 超时。
- `config.go`：配置存 `config.json`（与 exe 同目录），密码字段为 DPAPI 密文 base64；`SecretProtector` 注入便于测试。
- `hosts.go`：受管块标记 `# rf4login begin` / `# rf4login end`，写文件时整体替换旧块；写失败按 `cmd/launcher/hosts.go` 的思路短重试；非管理员时给出明确错误文案。
- `cert_windows.go`：读 `ca.crt`（与 exe 同目录）算 SHA1 thumbprint，`certutil -store Root <thumbprint>` 已存在则跳过，否则 `certutil -addstore -f Root ca.crt`。
- `main_windows.go`：walk 窗口；「启动游戏」流程 = PostAccountSession → 写 hosts（域名→服务器解析 IP）→ ensureCA → 启动 `rf4_x64.exe -region CN`（校验绝对路径与文件名，同 launcher 规则）；每步结果写日志框。
- `build.ps1` 追加 rf4login 输出 `bin/rf4login.exe`。

- [ ] **Step 4: 跑测试与构建确认**

Run: `go test ./cmd/rf4login -count=1 && GOOS=windows go build ./cmd/rf4login && go vet ./...`
Expected: PASS；Windows 目标编译通过；vet 干净。

- [ ] **Step 5: Commit**

```bash
git add cmd/rf4login build.ps1 go.mod go.sum
git commit -m "feat(rf4login): Windows 登陆器（认证绑定/hosts/证书/启动）"
```

---

### Task 6: 公网部署文档与配置模板

**Files:**
- Modify: `config.example.yaml`（`gateway.require_account` 条目与注释）
- Modify: `docs/deploy.md`

- [ ] **Step 1: 更新文档**

`docs/deploy.md`：
- 新章「公网部署（账号模式）」：VPS 安全组只开 443/9341；9401 与 9500–9502 绑 `127.0.0.1`；管理后台经 SSH 隧道访问；域名 A 记录；`advertise_host` 填域名、`require_account: true`、替换全部默认密钥清单；自签 CA 的 SAN 需覆盖 `api.rf4game.ru`、`api.rf4game.com` 与自有域名，`ca.crt` 随登陆器分发；朋友侧步骤（装登陆器包 → 填服务器/账号/密码 → 启动游戏）。
- 改写「安全与协议约束」中"不要将服务暴露到公网"的旧结论：说明账号模式开启后的新信任边界（登录闸门 + 绑定表），未开启时结论不变。
- 自签 CA 风险提示：私钥只留服务器/运维手中；朋友机器安装根证书的中间人风险说明，以及停玩后移除证书与 hosts 条目的指引。

- [ ] **Step 2: 门禁**

Run: `go vet ./... && go test ./... && go build ./...`
Expected: 全绿。

- [ ] **Step 3: Commit**

```bash
git add config.example.yaml docs/deploy.md
git commit -m "docs: 公网部署（账号模式）章节与配置模板"
```

---

## 收尾（实机验证，不属代码任务）

按 spec「Testing Decisions」：一台 Windows 机器 + 登陆器对 VPS 全流程验证一次（含重拨宽带换 IP 后直接点启动）；未认证来源访问登录端点，把客户端表现记录回 spec 的 Further Notes。
