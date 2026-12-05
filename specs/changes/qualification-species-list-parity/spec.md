# 修正资格任务鱼种白名单与 5007 条件不一致

Status: done

<!-- 状态取值：draft | ready | in-progress | done | cancelled -->

## Problem Statement

玩家反馈资格任务「博洛尼亚和赛竿」阶段 7-3（5603，「用竞赛钓组钓获 32 公斤以上的鲤鱼」）
永远做不完：面板「鱼类」一栏列出 17 种鲤鱼，但按面板上的鱼钓上来后进度始终是 0。

原因不是抓捕逻辑或结算丢了数据，而是这条任务的鱼种判定与下发给客户端的条件表对不上：
客户端面板的条件来自 5007.Idx16 的鱼种名单，服务端判定却只写了普通鲤鱼 `carp`。于是

- 面板列出的 17 种（无鳞鲤、镜鲤、带形镜鲤、框形镜鲤及其白化/人面鲤变种、丁克斯三型、
  C2超级怪胎）一条都不计数；
- 面板上根本没有的普通鲤鱼 `carp` 反而会计数。

同一批规则里还有三条同类不一致（面板与服务端名单各少一项）：

| 规则 | 文案 | 5007 名单 | 服务端漏判 |
|---|---|---|---|
| 3503 | 超轻竿钓获奖杯白鲑 | `a_omul`、`b_omul` | `b_omul`（贝加尔白鲑） |
| 5303 | 顺流钓获奖杯欧鳊 | `bream`、`e_bream` | `e_bream`（东方欧鳊） |
| 7603 | 5 种指定奖杯鲤 | 含 `din_l_carp` | `din_l_carp`（丁克斯带形鲤） |

## Solution

把上述四条规则的鱼种白名单逐字对齐客户端 5007.Idx16：

- 5603 改用显式名单 `matchRodCarpKeys`（17 项），并去掉名单外的 `carp`；
- 3503 补 `b_omul`，5303 补 `e_bream`，7603 补 `din_l_carp`。

玩家在面板上看到的鱼就是任务实际接受的鱼，面板没写的鱼不再报进度。

## User Stories

1. 作为玩家，我按 5603 面板列出的鱼种钓上 32kg 以上的无鳞鲤/镜鲤/丁克斯鲤等任意一种，
   用竞赛竿和竞赛钓组起鱼后任务即完成。
2. 作为玩家，我钓上 32kg 的普通鲤鱼时，5603 不报进度（它不是面板列出的鱼种）。
3. 作为玩家，超轻竿钓上贝加尔白鲑、顺流钓上东方欧鳊、用发丝钓组钓上丁克斯带形鲤，
   3503 / 5303 / 7603 分别正常计数。
4. 边界：已有玩家进度不受影响——本次只改判定条件，不重算、不清库。

## Implementation Decisions

- 判定侧：`internal/gameserver/qualification_rules.go` 的 `qualificationRules` 四条规则；
  新增 `matchRodCarpKeys` 变量，紧邻已有的 `ghostCarpKeys`/`albinoCarpKeys`。
- 条件来源：客户端 4.0.25034 的 5007 静态表 `qualification_rule_data.go`
  （`qualificationRuleWireByID[id].F16`），与 `qualification_texts_zh.json` 的文案一致。
  本次不动 5007 下发内容——它本来就是对的，错的是服务端判定。
- 2603 保持现状：文案写「任何稀有鲟鱼」，5007 只列了 5 种，服务端按文案放宽到全部鲟鱼。
  这是唯一一处「服务端多于 5007」的有意例外，不加注释以外的新机制。
- 数据与迁移：不改表结构、不改 wire 形状、不重算存量进度；回滚方式是回退本次提交。
- 兼容：客户端基线 4.0.25034；旧存档里已计入的 GUID 不受影响（去重键未变）。

## Testing Decisions

- 单元 + 真实 SQLite（沿用 `newDetachTestServer`）：
  - `TestQualificationMatchRodCarpSpeciesFollowsWireList`：5603 用真实竞赛钓组 rig 21，
    断言名单外 `carp` 32kg 不计数、名单内 `din_n_carp` 31999g 不计数、
    `s_freaks` 32000g 完成。
  - `TestQualificationCarpAndBreamListsFollowWireRules`：3503 `b_omul`、5303 `e_bream`、
    7603 `din_l_carp` 分别可计数并达标。
- 期望值来源：客户端 5007 静态表（`qualification_rule_data.go` 对应四条），
  不是从服务端代码反推。
- 回滚后变红：把四条规则改回改前写法，上述两个用例分别报
  「5603 不应把名单外的普通鲤鱼算进去」「3503 应计入贝加尔白鲑」，已实测确认。

## Out of Scope

- 2603 的鲟鱼名单（按文案有意放宽）。
- 资格目标值（Index3）、奖励、文案本地化。
- 出鱼体重模型与 `species_weight` 的自然体重区间；本次只改判定接受哪些鱼种。

## Further Notes

- `[事实]` 5603 的 5007.Idx16 共 17 项：`n_carp`、`n_carp_albino`、`n_carp_ghost`、
  `m_carp`、`m_carp_albino`、`m_carp_red`、`m_carp_ghost`、`l_carp`、`l_carp_albino`、
  `l_carp_ghost`、`r_carp`、`r_carp_albino`、`r_carp_ghost`、`din_n_carp`、`din_m_carp`、
  `din_l_carp`、`s_freaks`；其中不含 `carp`。
- `[事实]` 账号面板截图显示「鱼类」一栏正是这 17 种，与 5007.Idx16 逐项一致，
  说明客户端渲染的是 5007 而非本地推导。
- `[事实]` 全量比对 168 条永久规则后，除本次修的 4 条外，仅 2603 存在差异，
  且方向是服务端按文案放宽（已在测试注释中标注为有意例外）。
- `[事实]` 实机验证（客户端 4.0.25034）：竞赛竿 + 竞赛钓组（rig 21）起获无鳞鲤 `n_carp`
  后，任务面板由「任务未完成」变为「任务完成 2026/12/5」，鱼表出现该尾鱼，任务不再卡住。
  截图见 [in-game-verified.png](in-game-verified.png)。
- `[事实]` 反例：修复前用同配置起获的「鳞鲤(白化)」`carp_albino` 97.6kg 不计数，因为它
  不在 5007 的 17 项名单内——这正是「面板列出的鱼种」与「服务端接受鱼种」不一致的表现。
  该鱼种在本次修复后仍不计数（符合 5007），故不能作为本条任务的完成鱼种。
