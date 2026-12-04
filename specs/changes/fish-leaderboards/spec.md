# 游戏内渔获排行榜

Status: done

排行榜地区策略后续统一为中国区，见 [中国区调整](../china-player-region/spec.md)。下文保留首次实现时的地区和性能记录。

## Problem Statement

玩家打开「记录和排行榜」时，周榜、绝对榜和钓具分榜缺少可浏览的渔获。本周领先者、上周获奖者和历史档案也没有完整的数据来源。

## Solution

用服务器实际结算的渔获生成榜单。周榜每周一 `00:00:00 UTC` 换周，绝对榜按赛季累计，历史档案按年查询。客户端可以切换钓具、区域和当前水域，并查看本周领先者和上周结果。

## User Stories

1. 玩家查看总榜、手竿、超轻、轻、底轻和海钓榜时，可以看到按鱼种排列的鱼获、重量、钓手、水域和鱼饵。
2. 周一零点前后的两尾鱼归属不同周次。服务器跨周停机后，本周榜仍能立即读取，上周结果能补算。
3. 同一尾鱼入护、放生或重放结算后，榜单最多出现一条。旧渔获仍可按已有信息参加适用的榜单。

## Implementation Decisions

### 客户端加载

`[事实]` 从 `4.0.25034` 客户端的 `RUIRecordsExplorerPanel`、榜单加载模型 `jldgjhigboa` 和请求包装 `bbpmdcodcee` 追到以下命令。地址是 `GameAssembly.dll` 的 RVA，适用于包清单 SHA-1 `6ebcd3d96b7eed80d8ea1723985bfd092cd478b3`。

| 命令 | 客户端传参顺序 | 客户端读取 | 证据 |
| --- | --- | --- | --- |
| `24/21` | `id, region, kind, locale` | 渔获榜。`id` 为 `absolute`、`weekly` 或当前水域标识 | `0x605250`、`0x613550`、`0x13df580` |
| `24/23` | `id, region, kind, locale` | `weekly` 显示本周领先者，`weekly_last` 显示上周获奖者 | `0x613df0`、`0x6140d0`、`0x12015e0` |
| `24/25` | `id, region, kind, locale, period` | `id=absolute` 的历史档案。末位追加客户端 `DateTime`，渔获榜的 JSON 解析器与 `24/21` 共用 | `0x106aaa0`、`0x613a80`、`0x13df580` |
| `24/22` | 水域标识、区域、钓具类别 | 单尾展示使用 `hhfaoacdccj`。现有服务端取请求玩家在该水域的个人最重记录 | `bbpmdcodcee.hpfcdbidace`，`0x5f1ae0`、`0x5f2740`，以及 `internal/gameserver/social_handlers.go` |

榜面 JSON 由本地客户端解析器实测。`24/21` 和 `24/25` 的根层为 `id`、`modified`、`records`。每组有 `fish: {id}` 和 `records`，组内条目带 `location: {id}`、`bait_lure: {id}` 和 `user: {id, name, avatar}`，以及 `skin`、`weight`、`exp`、`date`。空鱼种组发 `records: []`，客户端有「还无人钓到」文案。

`24/23` 的根层为 `id`、`modified`、`winners`、`records`。`winners` 每行有 `user`、`records` 数量、`exp` 和 `prizes`。根层 `records` 为平铺的获奖渔获明细，含 `id`、`skin`、`user`、`weight`、`date`、`exp` 和 `prizes`。客户端奖品解析器读取 `silver`、`gold`、`itemID`。JSON 的 `modified` 和 `date` 使用 Unix 秒，客户端转成本地时间显示。

`[事实]` 改动前 `24/21` 固定返回 `GL` 和空记录，`24/23`、`24/25` 没有 handler。三个命令现已登记 `BYTES` 响应契约。客户端 `dpidgpjhila.obbbhdlfgfj` 的运行时输出确认区域枚举按 `GL、RU、DE、EN、CN、FR、PL、US、JP、KR、ES、IT、ID` 编号。当前水域兼容水域 ID 和旧场景 ID，归档请求按协议的 `DateTime` 值取 UTC 年份。

### 钓具和渔获来源

`[事实]` 钓具标识由 `jldgjhigboa` 的标题和说明分支确认。条件来自客户端 `resources.assets` 的 `Localization` TextAsset（PathID `14120`）中 `kDlg_Records_Desk_*`。

| `kind` | 分榜 | 客户端说明 |
| --- | --- | --- |
| `DEF` | 综合 | 所有钓具 |
| `TL` | 手竿 | Telescopic 竿 |
| `UL` | 超轻 | UL 竿 |
| `L` | 轻 | L 竿和 UL 竿 |
| `BL` | 底轻 | Picker、Feeder 或 Carp 竿，配 1000、2000 或 3000 号轮 |
| `SEA` | 海钓 | Pilker 或 Sea Bottom 竿 |

资源里还有 Picker 标题和播报文案，当前榜单标题及说明方法分支只确认了表中六项。独立 Picker 榜是否启用，以界面请求为准。经验排名和 PvP 排名是同一窗口里的独立数据源。

- `internal/gameserver` 在咬钩时取同一尾鱼的竿型、硬度和已装线杯尺寸，多钩共用这份快照。`14/4` 结算将快照和钓获时区域一并写入 `catch_log`。旧记录缺少装备和区域证据时仍可参加全球综合榜。后台补录和新增 GM 指定鱼排除在公开榜外。
- `internal/store` 按重量降序、时间和记录 ID 升序取每鱼种前五。同一尾鱼可命中多个分榜，同一玩家的不同渔获可分别上榜。迁移 `00078` 回填旧档并建立排序表，结算事务内同步榜位。查询通过组合主键直接读取对应榜位，按行 ID 取得渔获与玩家名称。当前水域只合并已匹配的水域、场景键及少量榜位。榜单响应跳过请求回执表，重复查询可以读取当前榜位。

### 周期、查询与封榜

- 每次查询从服务器当前 UTC 时间求本周一零点，以 `catch_log.ts >= weekStart AND catch_log.ts < nextWeekStart` 定义当前周。上周用前一个相邻区间。周一 `00:00:00 UTC` 在新加坡和北京时间均为周一 `08:00:00`。
- 本服绝对榜使用 UTC 自然年，当前水域榜使用该水域的历史渔获。归档读上一年及更早的绝对榜。官服曾公告年度封榜归档。参见 [RF4 年度纪录公告](https://rf4game.com/news/patchnotes-3/) 和 [公开绝对榜](https://rf4game.com/records/)。
- `24/23 weekly` 从同一周、区域和钓具筛选结果汇总。`weekly_last` 首次查询时在事务内封存上一周，按周起点、区域和钓具唯一保存。封榜在写锁中完成，确保跨零点提交的事务能按记录时间进入正确周次。服务器停机跨周后首次查询也能封存。
- 本服采用每鱼种第一名的记账经验汇总周积分，平分时按获榜鱼种数和玩家 ID 排序。获奖页展示名次与记录，奖品数组保持为空，待奖品规则确定后接入派奖。参见 [超轻周获奖者](https://rf4game.com/ultralight/winners)。

## Testing Decisions

- SQLite 测试覆盖自然渔获、旧档未知装备、底轻轮子边界、UL 同时进入轻榜、同重排序、全球与分区以及当前水域过滤。测试 `14/4` 重放和后续入护、放生的记录身份一致。
- 时间测试覆盖 `2026-12-06T23:59:59.999Z` 和 `2026-12-07T00:00:00Z` 分属两周，并验证跨周重启补算和重复结算幂等。
- `TestFishLeaderboard*` 覆盖各分榜、区域、水域、归档、协议编码、结算重放与轮换。存储测试覆盖旧档、迁移故障回滚、索引计划及跨连接的封榜写锁。
- 本地 `4.0.25034` 原生解析器接受了 27 组服务端生成的响应，包含六类周榜、绝对榜、领先者和上周结果，以及水域和有数据及空档案。验证覆盖协议处理器和游戏解析器，未经过 UI 点击到服务器的实机往返。
- i5-12600KF 本机，250 鱼种、每种五条时，1 万和 100 万历史渔获的 SQLite 周榜加载分别平均约 1.63 毫秒、2.24 毫秒。100 万条旧档首次回填约 25.2 秒。读取、JSON 生成、wire 编码和契约解码合计约 3.58 毫秒，测试响应约 218 KiB，计时不含传输和界面渲染。

## Out of Scope

经验及 PvP 排名使用各自的积分和周期规则。该稿覆盖渔获记录分榜和对应的周榜、绝对榜、历史档案。
