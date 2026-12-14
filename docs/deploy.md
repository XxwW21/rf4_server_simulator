# 部署

本指南介绍 `rf4server` 的本地部署方式。协议格式面向 RF4 客户端 **4.0.25034**。

## 使用 Windows 发布包

只想本地游玩时，无需安装 Go 或自行编译：

1. 下载[正式版](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest)中的 Windows x64 ZIP 并完整解压，不要选择 `Source code`。若需体验最新合入的功能，可在[全部发布](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases)中选择 Preview；预览版的功能和风险以该版发布说明为准。
2. 阅读包内 `快速开始.txt`。发布包提供本地开发证书 `certs/server.crt`，将公钥证书安装到本机「受信任的根证书颁发机构」。它只用于本地测试，不要分享私钥。
3. 以管理员权限编辑 Windows 的 `%SystemRoot%\System32\drivers\etc\hosts`，将 `api.rf4game.ru` 和 `api.rf4game.com` 指向 `127.0.0.1`；也可在 launcher 控制中心切换 hosts 指向，写入时同样需要管理员权限。客户端在其他电脑运行时，应改为网关的可信局域网地址，详见[客户端接入](#客户端接入)。
4. 双击 `启动服务器.cmd` 或运行 `bin\launcher.exe`，等待自动初始化与健康检查完成。打开 `http://127.0.0.1:9500/`，在「运行控制」中保存 `rf4_x64.exe` 的绝对路径，再点击「启动游戏」。
5. 在同一控制中心进入管理后台。Windows 发布包默认管理员为 `admin` / `admin123`，应在配置中修改；自行从模板部署时以 `admin.username` 和 `admin.password` 为准。

结束本地游玩、需要返回官方服务器时，将 hosts 中上述域名恢复为原先解析。launcher 面板支持切换回官方指向；使用自动切换时，需设置 `launcher.hosts_switch: true` 并以管理员权限启动，launcher 退出会还原它管理的 hosts 条目。手动添加的条目需手动恢复，不要删除其他程序维护的条目。

launcher 的托盘用绿、黄、红分别表示全部运行、部分运行、全部停止，可打开控制中心、进入管理后台、启停服务或退出。控制中心还提供单进程启停与重启、实时日志和构建版本信息；服务崩溃后会按指数退避自动重启。日志同时落盘到仓库根 `logs/`（`gameserver.log`、`gateway.log`、`launcher.log`），面板显示的是内存环形日志，进程退出后只有落盘文件还在。落盘日志按大小轮转，单份 8 MiB、保留 3 份。

## 容器部署

Windows、macOS 和 Linux 可使用 [Docker Compose](../docker/README.md) 多服务方式部署，也可使用根目录 Dockerfile 的 [Docker 单容器部署](../DOCKER.md)。两种方式二选一，不要同时占用相同宿主机端口。

## 组件与端口

| 进程 | 默认端口 | 用途 |
| --- | ---: | --- |
| `gateway` | 443/TCP | HTTPS 登录端点。 |
| `gateway` | 9341/TCP | 游戏客户端实时连接。 |
| `gameserver` | 9401/TCP | 网关到游戏服务器的内部隧道。仅绑定到可信网络接口。 |
| `launcher` | 9500/TCP | 本地控制中心，同时提供内嵌管理后台 `/admin/`。 |
| `gateway` | 9501/TCP | 健康检查、就绪检查、指标和性能分析。 |
| `gameserver` | 9502/TCP | 健康检查、就绪检查、指标和性能分析。 |

观测端点提供 `/healthz`、`/readyz`、`/metrics` 和 `/debug/pprof`。

## 前置条件

- 从源码构建时，需要 Go 1.27.3 或更高版本。
- `launcher` 需要 Windows；其他服务器命令可在 Go 支持的其他平台上构建。
- 具备绑定 443 端口的权限。
- 配置的端口没有被其他进程占用。

## 构建与配置

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
Copy-Item config.example.yaml config.yaml
```

也可使用 `make build`，构建产物默认位于 `bin/`。依赖为纯 Go 实现，SQLite 驱动使用 `modernc.org/sqlite`，无需 CGO。开发验证命令见[贡献指南](../CONTRIBUTING.md)；协议语料回环可运行 `make corpus`，本地没有语料文件时会自动跳过。

启动前编辑 `config.yaml`：

- 将 `gateway.advertise_host` 设置为客户端可用于实时连接的地址。
- 将 `gateway.login_domain` 设置为主登录主机名。生成的证书会覆盖该名称、`localhost` 和 `127.0.0.1`。
- 为 `gateway.tunnel.psk` 和 `game.tunnel.psk` 设置相同的非空值。
- 在将服务开放到任何网络之前，替换 `admin.jwt_secret`、`admin.password` 和隧道 PSK；管理后台凭据或密钥未替换时启动日志和管理后台总览会给出告警，隧道 PSK 需自行确认已替换。
- 保持 `sqlite.static_path` 指向随附的 `server_data/static.sqlite3`。
- `gateway.max_conns` 是 realtime 最大并发连接数，允许 1..100000；不配置时使用默认值 512，0、负数或超上限会在启动时报错。

`config.yaml` 已被 `.gitignore` 排除。配置加载器支持 `config.example.yaml` 中说明的 `RF4_*` 覆盖项。

常用配置入口：

- `config.example.yaml` 是入库模板；实际使用 `config.yaml`，不得提交运行配置。
- `sqlite.path` 指向玩家库；`sqlite.static_path` 指向运行期只读的静态目录。
- `launcher.game_path` 保存客户端路径，本服启动和登录区域统一为 `CN`。
- 环境变量如 `RF4_SQLITE_PATH`、`RF4_SQLITE_STATIC_PATH`、`RF4_LOG_LEVEL`、`RF4_GAME_CLIENT_PATH` 可覆盖对应设置，完整列表见[配置模板](../config.example.yaml)。

YAML 文件中的管理员用户名和密码会在启动时应用。账户不存在时会创建账户；已有账户的密码不同时会重置为配置中的密码。

## 初始化数据

在启动服务器进程前，先运行一次 `seed`。重复运行是安全的。

```powershell
bin\seed.exe -config config.yaml
```

初始化会执行数据库迁移、导入静态目录、创建配置的默认玩家档案，并创建或对齐管理员账户。重复运行不会删除玩家数据。

## 启动

### 启动器

```text
bin\launcher.exe
```

首次使用时，launcher 会初始化数据库，启动 `gameserver` 和 `gateway`，执行健康检查，并重启已退出的进程。管理后台 handler 直接内嵌在 launcher 中，统一入口为 `http://127.0.0.1:9500`，不再监听独立的 8080 管理端口。

### 从控制中心启动游戏

在统一控制中心的“运行控制”页填写 `rf4_x64.exe` 的绝对路径并保存。路径会写入当前 `config.yaml` 的：

```yaml
launcher:
  game_path: 'D:\Games\RF4EN\Game\rf4_x64.exe'
  game_region: "CN"
```

点击“启动游戏”后，launcher 直接执行：

```text
D:\Games\RF4EN\Game\rf4_x64.exe -region CN
```

只接受本机同源页面调用，路径必须是存在的绝对路径，且文件名为 `rf4_x64.exe`。

### 手动启动

在独立终端中分别启动以下命令：

```powershell
bin\gameserver.exe -config config.yaml
bin\gateway.exe -config config.yaml
```

手动运行这两个进程不会启动管理控制台；管理控制台随 `launcher` 的 9500 统一入口提供。

Windows 发布包默认本地开发凭据为 `admin` / `admin123`；源码部署使用配置中的管理员凭据。默认凭据与默认 `admin.jwt_secret` 只适用于本机：独立管理后台的 `admin.http_addr` 默认绑定 `127.0.0.1:8080`，确需局域网访问时才显式改成 `:8080`。对于任何未与本地计算机隔离的环境，请在 `config.yaml` 中替换凭据和密钥。

## 部署后自证版本

`bin/` 下的可执行文件会被任何一次 `build.ps1` / `tools/build.ps1` / `make build` 覆盖，而这几个脚本都按**执行时的检出目录**编译。本仓常同时存在多个 worktree，覆盖之后进程还在跑旧代码，从 `/healthz`、托盘、启动日志都看不出来，于是「明明部署了却没生效」。

部署完必须核对「运行中的进程」而不是「磁盘上的文件」：

```powershell
# 直接问进程：这是哪个构建、从哪个目录构建的
curl.exe -s http://127.0.0.1:9502/metrics | Select-String rf4_build_info

# 经 launcher 看：running_build 是子进程自报，exe_changed 表示磁盘已被替换
curl.exe -s http://127.0.0.1:9500/api/status
```

正常输出形如：

```text
rf4_build_info{process="gameserver",version="20260101090000",buildts="20260101010000",commit="abc1234",source="<检出目录>"} 1
```

要点：

- `source` 是构建时的**检出目录**（正斜杠），`commit` 是对应提交的短 SHA，`buildts` 是 UTC 构建时间。`bin/gameserver.exe` 的 `source` 必须是你期望的那个 worktree——不一致说明被别的检出覆盖过。五个构建入口（`build.ps1` / `tools/build.ps1` / `make build` / `.github/scripts/build-preview.sh` / `build-release.sh`）都会自动注入这四个标签，不需要手填；CI 制品的 `commit` 取触发构建的 `$GITHUB_SHA` 短码。
- `procs[].running_build` 缺失或面板显示「未知」表示观测端口不通或跑的是不带这些标签的老构建，不能当成「版本正常」。
- `procs[].exe_changed` 为真表示磁盘上的 exe 已换但进程没重启（面板同时显示提示条，launcher 日志出现 `WARN ... 已被替换`）。此时新构建**尚未生效**，重启对应进程才会切换。
- `/api/status` 的 `current_version` 是 **launcher 自己**的版本；子进程版本看 `procs[].running_build.version`，两者混读会得出错误结论。

手工做验证性部署时请显式带语义化版本号，便于事后追溯：

```powershell
go build -trimpath -ldflags "-s -w -X 'rf4server/internal/buildinfo.Version=<语义化标签>' -X 'rf4server/internal/buildinfo.BuildTs=<UTC 时间戳>' -X 'rf4server/internal/buildinfo.GitCommit=<提交短 SHA>' -X 'rf4server/internal/buildinfo.SourceDir=<检出目录>'".Replace('\','/') -o .deploy/gameserver.exe ./cmd/gameserver
```

设计与取舍见 [deploy-self-verify](../specs/changes/deploy-self-verify/spec.md)。

## 客户端接入

客户端必须将登录主机名解析到网关，并信任生成的 HTTPS 证书。对于使用默认登录主机的客户端，请在 hosts 文件中添加以下条目：

```text
127.0.0.1 api.rf4game.ru
```

如果客户端还会请求其他登录主机名，也需要将其映射到网关，并提供覆盖该主机名的证书。

先启动一次网关以生成 `certs/server.crt` 和 `certs/server.key`，然后仅在本地测试环境中信任 `certs/server.crt`。该证书为自签名证书；不得重新分发私钥。

`gateway.advertise_host` 和 `gateway.advertise_port` 会包含在登录响应中。客户端使用这两个值建立实时连接。

## 公网部署（账号模式）

面向小圈子（朋友 + 自己）的公网部署可开启游戏内账号认证。客户端 4.0.25034 会把账号名和密码的 SHA-1 十六进制摘要放在 HTTPS 登录查询参数中。网关校验凭据后为该账号签发游戏令牌。

### 信任边界

- 云服务器安全组只开放 `443/TCP`（登录 + Portal API）和 `9341/TCP`（realtime）。
- `game.tunnel.addr`（9401）、观测端口（9501/9502）、管理后台（9500 或 8080）一律绑 `127.0.0.1`；管理后台经 SSH 隧道访问：`ssh -L 9500:127.0.0.1:9500 <vps>`。
- `config.yaml` 中设置 `gateway.require_account: true`，并替换 `admin.jwt_secret`、`admin.password`、隧道 PSK 等全部默认凭据。
- 设置 `gateway.native_game_login: true` 后，游戏和个人中心都通过 HTTPS 验证账号凭据。个人中心按会话令牌确定角色，切换网络后仍可使用同一会话。已有的 IP 绑定在此模式下停用。旧启动器的 IP 绑定方式只适用于单独配置为 `native_game_login: false` 的部署。
- 游戏发送的摘要具有凭据效力。游戏内账号入口仅接受 HTTPS。如果另有反代或访问日志，关闭该登录入口的查询串记录。

### 域名与证书

- 自有域名 A 记录指向 VPS；`gateway.advertise_host` 填该域名。
- 大陆云 VPS 注意：服务商在 443 上按 SNI 域名做备案白名单过滤（实测京东云对未备案域名直接 RST）。登录器只在游戏会话期间通过 hosts 将 `api.rf4game.ru` 和 `api.rf4game.com` 指向 `127.0.0.2`。反代只在 `127.0.0.2:443` 接收这两个 TLS SNI，再以无 SNI 的 IP 直连转发到 VPS。该模式要求 `advertise_host` 填公网 IP 且 IP 加入 `tls_extra_sans`（反代按上游证书的 IP SAN 校验）。
- 证书沿用单张自签 CA：`gateway.tls_extra_sans` 填 `["api.rf4game.com", "<自有域名>", "<公网IP>"]`（首次启动自动生成证书时生效；已生成的旧证书需删除 `certs/server.crt`/`server.key` 后重建）。朋友侧装进系统信任区的是登陆器本地生成的反代证书（proxy.crt），服务器 CA 私钥不出服务器；`ca.crt` 仅作为文件供登陆器校验上游。
- CA 私钥只保留在服务器与运维手中。朋友安装根证书存在被该 CA 中间人的理论风险，分发时附带说明；停玩后指导其从「受信任的根证书颁发机构」移除证书并删除 hosts 条目。

### 运维流程

1. VPS 上按前文完成构建、配置与 `seed`，启动 `gameserver` 与 `gateway`。
2. 在 Admin 的「账号管理」生成一次性注册码，把注册码和游戏服 HTTPS 路径 `/portal/register` 发给玩家。成功注册会创建游戏账号、随机六位 UID 和 1000 银币的初始存档。管理员也可直接创建账号。
3. 在 [launcher_version.txt](../cmd/rf4login/launcher_version.txt) 更新发布版本。 在 [Windows 启动器版本记录](launcher-changelog.md) 写下本次更新内容。将装备资源目录、商店补丁运行时目录和装备差分 ZIP 的路径传给打包脚本。用 PowerShell 7 打包，默认生成 `dist/rf4start-<版本号>.exe`。指定 `-Output` 时可选择其他目录，文件名仍使用当前版本号。

   ```powershell
   ./tools/package-rf4login.ps1 -ServerCertificate certs/server.crt -EquipmentAssetDirectory $equipmentDir -StorePatchRuntimeDirectory $runtimeDir -AmethystPatch $equipmentPatch
   ```

   只分发生成的 EXE。服务器公钥证书和 Windows 清单已内置。升级前已存在的账号可运行当前版本的 EXE 并传入 `--enroll` 验证一次原密码，或由管理员重置密码。服务器更换证书后需重新构建启动器。启动器首次运行生成的本地反代密钥、证书和日志保存在 `%LOCALAPPDATA%\RF4Login`。
4. 朋友将启动器压缩包解压到 `rf4_x64.exe` 所在目录，以管理员身份运行后，直接在游戏登录页输入账号密码。
5. 启动器准备本地反代、临时写入游戏域名映射，再启动游戏。**游玩期间保持启动器窗口开着**。退出游戏或正常关闭启动器时会撤销映射并停止反代，异常退出留下的受管映射会在下次启动时清理。hosts 映射按域名对本机所有进程生效。同一游戏域名已有其他映射时，启动器会在会话期间覆盖它们，清理时恢复原条目。同一行的其他域名会继续生效。

### 单文件启动器的在线组件更新

启动器在游戏启动前请求网关的 HTTPS `GET /portal/api/launcher-update/source`。网关在 `gateway.launcher_update_manifest_url` 配置签名清单的完整 HTTPS 地址，也可通过 `RF4_LAUNCHER_UPDATE_MANIFEST_URL` 设置。留空时启动器继续使用本地组件。网关只返回地址，清单和组件文件由另一台 HTTPS 主机提供。更换 CDN 时更新网关配置即可。

签名私钥保存在发版工作站的私有目录。首次生成密钥后，将对应的 `.pub` 交给打包脚本的 `-ComponentUpdatePublicKey`，或使用仓库中为本项目配置的公钥。已经分发的启动器使用其内置公钥。

```powershell
go run ./cmd/rf4patch keygen -key $signingKey
go run ./cmd/rf4patch publish -key $signingKey -previous $previousComponents -next $newComponents -out $releaseDirectory -assembly 8a6d9e6c1375d03cbd215881bb2f1e92be3b4a8a34a990eb7c9f4a7379344971 -revision 1
```

组件目录使用最终安装文件，例如 `patch/bounty_fish.js` 和 `rf4_x64_Data/Data/reels_reef`。首次发版可省略 `-previous`。后续将上一版最终资源交给 `-previous`，每次提高发布号，并在新版目录保留所有仍由在线更新维护的组件。工具为每个组件生成完整压缩文件，差分更小时也提供差分。先上传同目录下的 `blobs/`，再发布 `manifest.json`。清单过期后，已安装且完整的组件仍可使用。

场景补丁 `patch/lucky_junction.zip` 位于签名清单的 `optional_components`。旧启动器跳过该字段，`v1.3.15` 按组件哈希选择本地已有文件、内置副本或在线下载。续签时保留可选组件列表。回滚时使用更高的发布号和同一组件 ID，并换成反向场景补丁。

#### 轻量启动器与鉴权下载站

使用 `tools/package-rf4login.ps1 -Lightweight -ServerCertificate <网关证书>` 打包。轻量版内置启动程序、网关证书和验签公钥。脚本、运行时、装备和场景补丁均从签名清单获取。首次运行需要 4.0.25034 客户端，并由个人中心授权设备下载。已安装的组件通过校验后可直接复用。

#### 轻量 EXE 自更新

玩家首次从个人中心下载当前正式版。支持自更新的启动器在启动时检查签名清单中的 `launcher` 字段。遇到更高版本时复用设备授权下载并校验 EXE，退出后在原文件名上替换并重启。网络不可用、下载损坏或 Windows 无法替换时，可继续使用当前版本。

打包出后续版本后，用现有签名密钥在已签名的组件清单上添加启动器制品。发布号必须大于当前清单版本。

```powershell
go run ./cmd/rf4patch launcher -key $signingKey -base $currentManifest -exe $launcherExe -version v1.3.20 -out $releaseDirectory -revision $nextRevision
```

先上传生成的 `blobs/` 和 `launchers/rf4start-<版本号>.exe` 并校验哈希，再原子替换 `manifest.json`。启用签名清单下载后，个人中心和启动器自更新随同一份清单同步切换。仅更新游戏组件时可沿用原来的启动器制品记录。

下载站可使用 `cmd/rf4download` 和 [systemd 单元](../deploy/rf4download.service)。使用有效 TLS 证书；将签名清单和组件放在 `/srv/rf4-download`，将打包好的 EXE 放在该目录的 `launchers/`。先发布组件，最后原子更新签名清单。使用 `-previous` 传入上一版的已校验基础资源，完整组件始终作为回退。签名私钥留在发版工作站。

- 以服务用户运行 `runuser -u rf4download -- /usr/local/bin/rf4download issue -label <用户标识> -ttl 720h` 签发独立口令。浏览器下载时用户名为 `rf4`，密码为该口令。通过私下渠道交付口令。
- 使用 `runuser -u rf4download -- /usr/local/bin/rf4download revoke -label <用户标识>` 撤销口令。配额数据库存于 `/var/lib/rf4download`，跨重启生效。
- 使用 `/etc/rf4download/limits.env` 设置并发、速率和流量上限，按 systemd 单元中的变量名填写，单位为字节。按 UTC 自然日和自然月计算，发送前预留完整响应体大小。中断的下载也计入预算。
- 证书换发后让 systemd 重新读取 TLS 凭据。签名清单到期前使用新的发布号签发并发布。

#### 个人中心授权下载

生成单独的 Ed25519 授权密钥。使用 `rf4patch keygen -key <路径>`，把私钥放在正式网关可读的私有目录，只给下载站公钥。清单签名密钥继续保存在发版工作站。

- 配置网关的 `launcher_ticket_key_file`、`launcher_download_file` 和 `launcher_portal_url`。个人中心地址使用玩家浏览器已访问的 HTTPS 入口，路径为 `/portal/`。启用签名清单下载后，`launcher_download_file` 用于签发浏览器票据，发布启动器时可沿用该值。
- 在下载站服务的 `limits.env` 加入 `RF4_DOWNLOAD_TICKET_KEY` 和 `RF4_DOWNLOAD_ORIGIN`，分别填写公钥路径和 HTTPS 站点（含非默认端口）。重启下载站后，现有口令与账号票据均可使用。
- 将组件清单的验签公钥路径设置为 `RF4_DOWNLOAD_MANIFEST_KEY`，重启下载站即可启用签名清单下载。个人中心的一次性票据仍按原路径校验，下载站发送当前清单所指版本的 EXE，并使用实际版本的文件名。回滚也通过切换签名清单完成。
- 玩家可在个人中心查看和撤销设备。撤销立即阻止该设备续签，已签发的组件票据最多剩余十分钟。管理员可以将玩家库对应 `launcher_device` 记录的 `revoked` 置为 `1`，按 `account_id` 和设备标识限制范围。
- 一次性浏览器票据随表单发送，组件票据随授权请求头发送。每个账号的 EXE 和组件下载共享同一份账号日配额。

2026-12-14 正式下载站启用签名清单下载。下载服务由 `380a28c3f7e7a597ca4600ec40c3547366fe14b4` 切换至 `5bce50975609734408f2e15cdb0a68cdb4242aa2`，发布引用为 `refs/heads/codex/workshop-enhancement-gateway`。启用时的清单修订号为 `202612130559`，个人中心下载版为 `v1.3.28`。

### 生产发布与回滚保留

对使用 systemd 和 `/opt/rf4server` 的生产主机，将 [生产发布入口](../tools/production_rollout.py) 安装为 `/usr/local/sbin/rf4-production-rollout`，属主为 root，权限为 0755。

1. 执行 `mktemp -d /opt/rf4server/.release-stage.XXXXXXXX` 创建私有发布目录，将路径保存为 `stage`。把本次制品、演练库和 `rollout.py` 放在该目录内。`rollout.py` 负责校验制品、安装、核对运行版本并完成上线验证，全部成功后返回 0。
2. 在发布目录之外执行 `systemd-run --collect --wait --pipe /usr/local/sbin/rf4-production-rollout "$stage"`。入口串行执行发布，切换前备份当前程序、配置、静态目录文件和玩家库。`rollout.py` 可从 `RF4_ROLLBACK_DIR` 读取这份备份，复用它执行失败回滚。
3. `rollout.py` 成功退出后，入口核验三个服务的就绪状态、备份的校验和及发布目录的使用情况。全部通过后写入 `.production-rollbacks/current`，清掉本次发布目录和此前托管的备份。发布或验收失败时保留上一次已确认的回滚备份，以及本次演练和排查文件。

`.production-rollbacks/current` 记录最近一次已验证的回滚目录名。恢复时，按备份中的相对路径选择要恢复的组件，并核对 `sha256.json`。玩家库是切换前的快照，仅在确认需要回退玩家数据时才恢复。

### 边界与限制

- 共用出口 IP 的玩家可分别用各自的账号登录。来源 IP 用于登录限流和连接诊断。
- 禁用账号立即切断新登录；正在游戏内的会话不主动踢出，token 过期后自然失效。
- 游戏登录缺少有效凭据时会收到 HTTP 401。

## 数据

主数据库是一个 SQLite 文件，通常为 `data/rf4server.db`，由 gameserver、gateway 和内嵌管理后台共享使用，并启用 WAL 模式。

静态目录存储在 `server_data/static.sqlite3` 中，运行时以只读方式挂载。隔离模型详见 [static_runtime_isolation.md](static_runtime_isolation.md)。

更新发布包前，先退出 launcher 并确认所有服务已经停止，再备份 `data/`、`config.yaml` 和 `certs/`。保留原发布包，以便需要时配合升级前的数据备份恢复；不要用新版本初始化出的空数据库覆盖现有存档。不要上传或分享这些运行数据和密钥。

`seed` 会将静态表导入主数据库，作为迁移和兼容副本。运行时会将对存储层所列静态表的读取重定向到只读的 `static` schema。

## 安全与协议约束

- 默认配置用于本机或局域网，通过配置或来源 IP 分配用户 ID。公网部署应启用 HTTPS 游戏内账号认证，见[公网部署（账号模式）](#公网部署账号模式)。
- 完整的登录 token 就是 RC4 密钥。输入和输出 RC4 流会跨帧连续。帧分配、加密和套接字写入必须通过会话写入器保持有序。
- 在处理客户端帧之前先发送 ACK。改变这一顺序会破坏客户端协议。
- 服务器到客户端的推送必须使用预期的顶层 value 结构，并通过响应契约检查。无效推送会被拒绝，而不会发送。
- 世界时钟 keepalive 间隔必须小于客户端连接超时时间。默认为 5 秒；客户端在没有下行数据约 10 秒后断开连接。世界时钟使用 UTC。
- 将 launcher、隧道和观测端口绑定到可信网络接口。替换所有默认凭据和密钥。

## 智能体辅助部署 prompt

以下 prompt 可按本机实际路径调整后，直接交给 Codex、Dsh、豆包、WorkBuddy 等智能体：

```text
请帮我在这台 Windows 电脑上部署并启动 <项目目录> 里的 rf4_server_simulator。

请先检查：
- Windows 版本，以及当前是否以管理员权限运行；
- Go 是否已安装，版本是否不低于 1.27.3；
- 443、9341、9401、9500-9502 端口是否可用。

然后完成以下工作：
1. 阅读 README.md、config.yaml 和 docs/deploy.md，说明你将执行的操作。
2. 构建项目，确认 bin 下生成 gateway.exe、gameserver.exe、seed.exe 和 launcher.exe。
3. 检查 config.yaml 中 gateway.tunnel.psk 与 game.tunnel.psk 一致，sqlite.static_path 指向 server_data/static.sqlite3。
4. 备份 C:\Windows\System32\drivers\etc\hosts，然后把 api.rf4game.ru 和 api.rf4game.com 指向 127.0.0.1。
5. 启动一次 gateway 生成 certs/server.crt 和 certs/server.key，并指导我把 server.crt 安装到“受信任的根证书颁发机构”。不要上传或分享私钥。
6. 启动 bin\launcher.exe，检查 http://127.0.0.1:9500、http://127.0.0.1:9500/#admin 以及各服务健康检查。
7. 只做构建和运行配置修复，不改变业务逻辑。每一步告诉我执行内容、结果和失败原因；需要管理员权限时先停下让我确认。
```
