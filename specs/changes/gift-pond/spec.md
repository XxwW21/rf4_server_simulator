# 福袋池塘（Gift Pond）服务端集成

Status: in-progress

## Plane Ticket Entry and Unlimited Daily Catches

### Intent

福袋池塘改为与挪威海相同的飞机票入口。玩家先购买飞机票，再进入
`level_ban`。每张票有效 30 分钟，到期后由客户端现有钓鱼游监听器自动切回
一图。福袋不再受每人每日 10 个的限制。

### Selected Approach

- 继续使用 `trip_state`、`place_access(kind='trip')` 和档案 `f23`，不新增
  第二套票务存储。客户端点击“前往”后，`1/14` 创建一次待确认购票请求并等待；
  新版启动器轮询 `/portal/api/giftpond/pending`，弹窗选择银币或金币，
  然后调用 `/portal/api/giftpond/purchase` 完成扣款和 30 分钟机票写入。
- 首选体验是游戏内原生弹窗：启动器在游戏进程启动后注入
  `frida-inject` 与 `rf4_giftpond_ui_agent.js`，代理在游戏主线程调用
  `RF4.Client.UI.RUIMessageBox`，生成“银币 100000 / 金币 5 / 取消”三项选择。
  选择通过游戏目录下的临时控制文件回传登录器；注入或初始化失败时保留原登录器
  弹窗作为回退，不阻断游戏启动。
- 游戏内弹窗只在 `giftpond_enabled=1` 时注入。扣费、票状态、到期返图和
  防重放仍完全由服务端处理，客户端脚本不接触钱包或数据库。
- 福袋开袋结果不再写公共聊天频道。服务端把一次性通知写入共享 KV，
  启动器轮询 `/portal/api/giftpond/pending` 时消费，并通过注入脚本调用
  `clllmakjgcg.nnfagicdine` 在游戏右下角显示原生消息条。
- `level_ban` 的飞机票价格为 `Silver: 10_000_000`、`Gold: 500`。服务端金额
  字段使用百分位，因此分别等于玩家看到的 100000 银币和 5 金币。
- `level_ban` 的单次时长固定为 1800 秒，且不应用普通钓鱼游的 3 次购买上限。
- 未持有有效福袋池塘飞机票时，`1/13` 和 `1/14` 均拒绝进入，位置与钱包不变。
- 购票事务扣款、写流水、写入票时和访问资格。票有效期间重复进图不重复扣费。
- 到期沿用现有 `consumeTripTimes` 清零和 `f23` 移除。挪威海已实机验证的
  客户端监听器负责自动返回一图。
- `giftPondActive` 只检查活动开关和地图，不再读取每日上限。每日计数仍保留，
  仅作为运营统计，不再阻止派袋。

### Alternatives Rejected

- 在 `1/14` 中自动先扣银币再扣金币：无法让玩家明确选择币种，也不会出现
  飞机票倒计时。
- 新建福袋专用票务表和倒计时：与现有钓鱼游重复，并破坏 `f23` 到期返图链路。

### Acceptance

- 银币购票扣 100000 银币，金币购票扣 5 金币。
- 无票进入福袋池塘被拒绝，购票后可进入。
- 票剩余时间从 1800 秒开始递减，档案 `f23` 出现对应条目。
- 到期后票和访问资格失效，`f23` 条目消失，客户端触发返图。
- 同一天钓到超过 10 个福袋仍可继续出袋。
- 点击“前往”时优先在游戏窗口内显示原生福袋机票弹窗，且三个按钮只产生一次选择。
- 注入组件缺失、被安全软件拦截或未及时就绪时，登录器回退弹窗仍允许完成购票。
- 开袋后只出现一次右下角原生物品提示，不再出现公共频道聊天刷屏。

## 公网控制台与登录器

- Admin「运行参数」管理 `giftpond_enabled`。Gateway 的 HTTPS `GET /api/launcher/gift-pond` 只返回活动开关。
- 用 `tools/package-gift-pond-login.ps1 -PondAssets <v1.2.2 的 data/pond 目录>` 生成登录器与补丁目录。使用现有公网登录器配套的 `ca.crt`。
- 首次构建游戏内弹窗前运行 `tools/fetch-frida-inject.ps1`，下载并校验固定版本
  `frida-inject 17.24.3`；打包脚本会把可执行文件、注入脚本和 Frida 许可证放入
  `gift-pond/`。
- 首次安装由玩家确认。登录器在游戏退出后检查原版 DLL 与场景哈希，逐个校验补丁，保留本机原文件备份。原包未提供原版 `resources.assets` 的基准，恢复使用安装前备份。
- 联调验收覆盖活动开关热更新、双客户端各自安装、活动关闭后恢复，以及安装中断后再次启动。

## Problem Statement

福袋池塘 v1.2.2（桌面工具）的玩法需要服务端配合：福袋池塘（level_ban）刷福袋由服务端决定。
工具附带的"配套 gameserver.exe"是 2026-11-24 的旧基线（build info: commit 79ce62a，本仓库不存在该提交）
加未入库补丁编译的 Windows 二进制，无法部署到 Linux 公网服务器，也拿不到此后主线修复（公网账号体系等）。
主线代码目前完全没有福袋玩法，玩家拿到的 gift_bag_N 物品也无法打开。

## Solution

把福袋池塘服务端逻辑并入主线代码，以 tunable `giftpond_enabled`（默认关）作为唯一开关，热更新生效，
关闭时所有路径与主线行为完全一致。开启后：福袋池塘的咬钩按概率把该尾鱼替换为 gift_bag_4 福袋载体
（species="perch"，27.f24 携带 1131 福袋模型与克重，客户端补丁据此把搏鱼外观渲染成福袋），收竿到手结算改为发放 gift_bag_N 道具入背包，
不发鱼、不计经验银币，按 UTC 日窗口累计运营计数但不设每日上限；福袋可在背包中打开，按奖励池开奖并弹出获得提示。
同时提供与桌面工具兼容的本机 HTTP 接口（默认 127.0.0.1:9345），保持工具的状态回读与开关能力。

## User Stories

1. 作为运维，我希望在管理后台（或桌面工具）切换 `giftpond_enabled`，约 30 秒内生效，不重启进程。
2. 作为玩家，开关开启后我在福袋池塘抛竿，咬钩的可能是福袋；抄网/收竿成功后背包多一个 gift_bag_N，
   鱼护不加鱼、经验与银币为 0，结算界面弹"获得福袋"。
3. 边界：跑鱼、放生、收竿失败不发袋；连点收竿、断线重连只发一次（回执幂等）。
4. 作为玩家，我在背包右键福袋可以打开，按权重池出奖，获得弹窗与背包同步正确。
5. 边界：开关关闭时，福袋池塘及所有其他图的钓鱼、结算、开礼盒行为与改前完全一致。

## Implementation Decisions

- 派袋（新文件 `internal/gameserver/native_giftpond.go`）：派鱼完成后判定
  （地图 == level_ban && tunableF("giftpond_enabled")==1），
  命中则 RolledFish 改写为载体种 "perch" 并固定设置 GiftBagID=gift_bag_4。
  这样后台只需配置 `gift_bag_4` 的奖励池。载体判定失败（`福袋载体发放失败`）降级为普通鱼。
- 到手结算（`catch_settlement.go` 分流 + 新文件 `native_giftpond_result.go`）：
  `settleCatchOnceWithQualification` 开头检查 GiftBagID != "" 走 settleNativeGiftCatch：
  物品树在事务外构建（store 单物理连接约束），事务内 insertItemTx 入背包 + 写回执 + 日计数 +1；
  幂等沿用 catch-settlement kv key（token 哈希 + main + sub + call_id 与 FishGUID 双口径以现有回执为准）。
- 每日上限（新文件 `gift_pond_daily.go`）：计数口径=到手成功（结算入包后 +1），UTC 日窗口；
  计数存 kv（`gift_pond:<uid>:<yyyymmdd>`），与结算同事务自增，不改表结构、不加迁移。
  计数只用于运营统计，不再限制每日可获取数量。
- 开袋（新文件 `gift_bag_open.go`）：useGiftBag 挂在 4/8 物品使用分发（仿 giftbox_use.go 的拦截/失败分支），
  奖励池读静态库 item_def 中 gift_bag% 的 attrs_json，权重溢出/无有效奖励直接失败不发；
  响应构造复用 800 礼箱同族构造（二进制证据：giftRows811/gift811Line，计划文档写 806，
  以 proto.ps1 与二进制为准），并在 contract_guard.go 补响应白名单。
- 本机 HTTP（新文件 `dev_giftpond.go` + `localapi.go`）：gameserver 内 StartLocalAPI，
  监听地址走 config（默认 127.0.0.1:9345，仅回环）；路由：
  GET/POST `/api/dev/giftpond/state`（读/写 giftpond_enabled，回读含今日已钓，`daily_limit=0` 表示不限）、
  GET `/api/dev/giftpond/weights`（只返回固定 `gift_bag_4`；POST 返回 409）、
  GET `/api/dev/giftpond/config`、GET/POST `/api/dev/giftpond/spawn`、GET `/api/fishing/giftbag`
  （当前各竿 Pending 中 GiftBagID != "" 的 `[{rod_guid, species, item_id}]`）、GET `/api/giftbag/status`。
- 数据与迁移：不改表结构；gift_bag 系列物品定义已在静态库（gift_bag_1..15、ny22/23/24 系列），无需迁移。
- 兼容：客户端基线 4.0.25034。水中替换与结算卡换图是客户端补丁（福袋池塘工具）的职责，服务端不感知；
  未打补丁的客户端看到载体鱼按普通鱼渲染，服务端行为安全。公网部署时 9345 只绑回环，
  开关经管理后台 tunables 接口操作（SSH 隧道访问）。

## Testing Decisions

- 单元（纯逻辑）：giftPondActive 的开关/地图门控真值表，计数超过旧上限仍派袋；
  连续多杆都固定生成 `gift_bag_4`；旧工具权重/袋型覆盖不能改变生成结果。
- 存储（真实 SQLite）：settleNativeGiftCatch 同 FishGUID 重放返回旧回执不重复发袋；
  日计数超过旧上限后仍继续派袋；kv 计数与结算同事务回滚。
- 协议（编码回环）：开袋/获得响应过 wiregen 回环与契约守卫校验，不被拒发。
- 行为（实机一次）：概率调满，抛竿→搏鱼→收竿→获得弹窗→背包右键开袋→奖励入账；
  跑鱼/放生不发袋；重连不重复发。
- 回归：开关关闭（默认）时现有钓鱼结算、礼盒开启、入护/放生测试全部保持绿。

## Out of Scope

- 客户端补丁（GameAssembly.dll 注入段、level3、resources.assets）的制作、分发与切换工具。
- 福袋外观自定义（印图/换图/3D 预览）工具链。
- 9345 接口的公网暴露（仅回环）；福袋奖励池的后台可视化编辑（先走静态库/tunable）。
- "钓鱼开礼包"（loot_box）与福袋池塘的互斥自动化（工具侧已有提醒与代关流程）。

## Further Notes

证据与来源（定义见 docs/agents/domain.md）：

- [事实] 配套二进制 data/server/gameserver.exe（go1.27.3，trimpath，vcs.revision=79ce62a+dirty）
  含函数 apiDevGiftState/Spawn/Config/Weights、apiGiftBagStatus、giftPondActive、giftPondDailyCount(Tx)、
  pickGiftBagForFish、settleNativeGiftCatch、nativeGiftEndSettle、useGiftBag/openGiftBag/giftBagRewardPool、
  giftRows811/extraGift811Lines、StartLocalAPI；源文件名单 dev_giftpond.go、gift_pond_daily.go、
  native_giftpond.go、native_giftpond_result.go、gift_bag_open.go。
- [事实] 二进制字符串：路由 /api/dev/giftpond/{state,spawn,config,weights}、/api/fishing/giftbag；
  监听 127.0.0.1:9345；当前 tunables 为 giftpond_enabled、dev_gift_daily_limit；
  SQL `VALUES(?,?,'catch_gift_bag',?,?,0,0,?)`、`WHERE uid=? AND kind='catch_gift_bag' AND ts>=? AND ts<?`；
  日志/错误串 `【上钩】 %s：福袋`、`福袋载体发放失败`、`原生福袋钓获结算`、`福袋开奖回执损坏`、
  `福袋奖励权重溢出`、`福袋没有有效奖励`、`%s，开出：%s ·%d`。
- [事实] GiftPondTool.dll（v1.2.2）：工具自身 /api/dev/* 代理到 `http://127.0.0.1:9345/api/dev/giftpond/*`；
  旧版权重接口已被固定袋型替代；开关同时支持写
  9500 `/admin/api/tunables` 的 `giftpond_enabled`；状态页读取 pondEnabled 并检测 lootbox
  （known/enabled/trophy/trophyKnown）提醒关闭"钓鱼开礼包"。
- [事实] 客户端补丁 GameAssembly.dll 新增 .rf4ord/.rf4bad/.rf4gui/.rf4open/.rf4vis 五个节，
  代码内有对 9 字符串 "level_ban" 的内联 UTF-16 比较；静态库 loc 中 level_ban = "惩戒池塘"。
- [事实] 本仓库静态库 server_data/static.sqlite3 已含 gift_bag_1..10 与 ny22/23/24 系列物品定义。
- [配套程序核对] 载体鱼种 species="perch"，27.f24 携带 1131 福袋模型与克重：配套服务端的 giftPondActive 比较当前地图 level_ban，newNativeGiftCatch 构造 500g 河鲈，buildFish27 写入 nativeGiftProp；样式 11–15 对应 ny24_ex_3..7；未打补丁客户端按普通鱼渲染，不会崩。
- 未验证：9345 各端点除 weights 外的精确 JSON 字段名（仅工具消费，公网部署不依赖）；
  结算卡换福袋图标的具体实现（客户端补丁内部行为）。
