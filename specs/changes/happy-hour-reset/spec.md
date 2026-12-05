# 后台重置欢乐时光

Status: done

## Problem Statement

欢乐时光改为“当天首次抛竿/挖饵/制作时激活”后，管理员在测试或误操作后没有办法把玩家恢复到当天首次登录、尚未激活的状态：只能等到次日重置，或者直接删玩家的当天状态行但无法让在线客户端立即刷新。

## Solution

在管理后台玩家详情的档案页新增「重置」按钮。点击后把该玩家的欢乐时光恢复为“今天还没做过任何动作”：

- 清除当天已激活标记与已用时长，资料页 307.f24 回到状态 1（就绪）。
- 在线玩家立即收到新的 307，右下角从“进行中”切回“就绪”。
- 离线玩家下次登录即为就绪。
- 重置后仍需再次抛竿/挖饵/制作才会重新激活；不会自动恢复。

## User Stories

1. 作为管理员，我希望在玩家详情一键重置欢乐时光，以便测试或纠正误触发。
2. 作为玩家，我希望重置后看到“就绪”，而不是继续倒计时。
3. 边界：在线/离线玩家都要生效；重置不会踢下线、不改会员资格、不清钓鱼状态；重置后做动作仍可正常再次激活。

## Implementation Decisions

- 管理端接口 `POST /api/players/happy-hour/reset`：校验玩家存在，写 `happy_hour_reset` 审计并投递 `{"op":"reset_happy_hour","uid":N}` 到 `admin_queue`；与审计同事务提交。
- 游戏服 `execAdminCmd` 增加 `reset_happy_hour`：在线会话执行 `Session.resetHappyHour` 清行、更新会话缓存并 `Push2_1`；离线玩家直接清库。
- 存储层 `ResetHappyHour` 删除该 uid 的 `happy_hour_state` 行，等价于“今天尚未激活”。
- 管理端 UI：`players.js` 档案页与 `legacy.html` 玩家详情在欢乐时光状态旁新增「重置」按钮，二次确认后调用接口；审计标签与筛选补 `happy_hour_reset`。
- 数据与迁移：不改表结构、不新增迁移。
- 兼容与回滚：307.f24 形状不变；回滚时移除按钮、接口与指令分支即可，已重置玩家只会提前回到就绪。

## Testing Decisions

- 存储层：`TestHappyHourResetReturnsToNotStarted` 断言激活并消耗 20 分钟后重置，状态回到未激活、剩余额度恢复满额，普通在线拍不会自动激活。
- 管理端：`TestHappyHourResetQueuesAndAudits` 断言接口投递 `reset_happy_hour`、写 `happy_hour_reset` 审计、不存在的玩家返回 404 且不投递。
- 游戏服：`TestResetHappyHourAdminCommand` 断言指令清掉状态行并让会话缓存回到未激活。
- 管理端 UI：按钮与确认框走现有 `confirmDialog`/`post` 路径；本机未安装 Playwright，未执行 `.cjs` 用例。
- 回滚后：上述三个用例会变红（接口 404、指令不存在、状态仍为已激活）。

## Out of Scope

- 不撤销已经咬钩/在途鱼快照里的欢乐时光资格，只重置当天状态与倒计时。
- 不重置会员资格、钓鱼状态、技能或其它每日额度。
- 不做批量重置或定时自动重置。
