# 奖杯/蓝冠鱼邮件奖励

Status: in-progress

## Problem Statement

玩家钓到奖杯鱼（grade 3）或蓝冠鱼（grade 4）是游玩中的高光时刻，但服务端目前只给经验和卖鱼钱，没有任何额外激励。运维希望给这类渔获发一份奖励，并且奖励数额能在管理后台随时调整，而不是写死在代码里。

## Solution

结算时命中奖杯/蓝冠档位即发放一份货币奖励（默认 5000 银币 + 5 金币，奖杯档与蓝冠档各自独立配置），货币随结算事务原子入账，同时给玩家发一封系统邮件告知奖励明细；数额在管理后台「数值调整 · 经验与奖励」页实时可调。

## User Stories

1. 作为玩家，我希望钓到奖杯鱼/蓝冠鱼后收到一封系统邮件告诉我拿到了奖励，以便高光时刻有正反馈。
2. 作为运维，我希望在后台调整奖杯档和蓝冠档各自的银币/金币数额（含关闭），以便按服务器节奏控制产出。
3. 边界：蓝冠鱼只发蓝冠档奖励（高档替代，不与奖杯档叠加）。
4. 边界：同一尾鱼的结算重放（断线重连/客户端重试）不重复发奖——奖励在结算事务内入账，回执重放不会二次执行。
5. 边界：奖励配置改动经 tunables 传播，最长约 30 秒后生效（tunableF 缓存）。
6. 边界：邮件只是通知，货币已在结算时到账；邮件发送失败（如玩家库瞬时不可写）不影响已入账的奖励，只记 warn 日志。

## Implementation Decisions

- **挂钩点**：`internal/gameserver/catch_settlement.go` 的 `settleCatchOnceWithQualification`——全仓唯一结算漏斗，回执（`catch-settlement:<uid>:<fishguid>`）天然挡住重放；档位判定直接读 `f.Grade`（唯一真值来源，不重算）。
- **入账**：结算事务内用 `applyWalletTx`（`internal/gameserver/economy_tx.go`）原子加银币/金币并写 `txn` 流水（kind='reward'，note 含鱼名/重量/档位）。**不用邮件附件发货币**：邮件附件（`store.MailItem`）只支持物品快照，货币附件要改领取链路（`acceptMails`）与邮件渲染，触碰协议形状红线；结算时直接入账既原子又幂等。
- **配置**：走 tunables 唯一热更通道（能力契约 `admin-and-tunables` §1）：
  - `trophy_reward_enabled`（默认 1，0 关闭整个功能）
  - `trophy_reward_silver` / `trophy_reward_gold`（默认 5000 / 5）
  - `bluecrown_reward_silver` / `bluecrown_reward_gold`（默认 5000 / 5）
  - 读法同 `bite_off.go` 先例：开结算事务**之前**用 `tunableF` 取好，事务内不查库。
- **邮件**：事务提交后参照升级礼物/稀有奖座的 post-commit 先例发 kind=0 纯文本系统邮件（`MailInsert`，sender=0），正文含鱼名、重量与奖励明细；随后 `notifyMail` 推送。提交后路径只对首次结算执行一次（回执重放在事务前/内提前返回），天然幂等。
- **管理端**：`internal/admin/web/app/pages/tuning.js`「经验与奖励」分组下新增「渔获奖励」子分组（5 个键），复用现有 `/api/tunables` 读写，不加新 API。
- **不改协议、不改表结构、不加迁移**：邮件是既有 kind=0 形状；配置在 kv 型 tunables 表。
- 回滚：开关置 0 即停用；删除本改动后既有测试不变红。

## Testing Decisions

- **行为层**（`internal/gameserver/catch_settlement_test.go` 既有接缝，真实 SQLite 内存库 + 进程内 Server）：
  - 结算 grade=3 的鱼 → 余额 +5000/+5（或覆盖值）、`txn` 有 kind='reward' 行、玩家有一封未读系统邮件；
  - **同一尾鱼结算两次 → 奖励只加一次**（契约 §1 要求的重放用例）；
  - grade=4 → 只发蓝冠档；grade=2 → 什么都不发；
  - `trophy_reward_enabled=0` → 什么都不发；
  - 期望值来自手算（配置值即预期增量），不是代码自证。
- 回滚后上述测试随文件一并移除，无遗留红测试。
- **实机**：钓一尾奖杯鱼，确认邮件到达且余额变化一次。

## Out of Scope

- 物品附件形式的奖励（邮件物品附件机制已存在，需要时再按同通道扩展）。
- 按鱼种/水域差异化奖励表、首杀才奖的口径（同一玩家每尾奖杯/蓝冠鱼都发）。
- 邮件内嵌可直接领取的货币附件（需改协议渲染与领取链路）。

## Further Notes

- [事实] 鱼档位 1..4，3=奖杯、4=蓝冠（超级稀有）：`internal/gameserver/econ_market.go` `superTrophyGrade=4`、`internal/gameserver/achievements_rules.go` 注释「1..4，4=蓝冠=超级稀有」、`achievements.go` `recordTrophyGrade=3`。
- [事实] 邮件附件只支持物品快照：`internal/store/repos3.go` `MailItem.HasItemSnapshot`；领取链路 `acceptMails` 仅按物品入账。
- [事实] 结算回执键为 `catch-settlement:<uid>:<fish-guid 小写>`，重放在事务前（KVGet）与事务内（SELECT）两道兜底。
- [事实] tunables 读取有 30 秒缓存（能力契约 `admin-and-tunables` §1）。
- [假设] 玩家对"奖励随结算直接到账、邮件仅通知"的接受度未验证；若要求官方式"邮件里点领取才到账"，需另行评估领取链路改动。
