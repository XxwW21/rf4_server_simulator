# 咬钩链停摆（bite timer 丢失）

Status: in-progress

<!-- 成因 A/B 的代码修复已于 2026-12-05 落地；状态保持 in-progress，待维护者评审 +
     20 分钟实机定时回归后才改 done（本 PR 不下沉能力契约）。 -->

## Problem Statement

玩家会遇到「竿子哑火」：钓组仍在水中、钩上还有饵，这根竿却**再也不会出鱼**，直到收竿重抛。
与鱼种、饵料、钩型、时段、地点都无关，换地图、换点位一样会中；同一次会话里其它竿照常上鱼，
只有出过事的那一根静止。2026-12-05 夜间在旧奥斯特罗格湖 35:58 用大蒜面团实测，玩家感知为
「一直没鱼」。

以下三处为 `[事实]`（VD `logs/gameserver.log`，2026-12-05）。

**Case 1 —— 12:15:20，有「本该开火却没开火」的直接证据**

```
12:15:09.692 14/14 发鱼       rod=732286d0 fish=05e2a013 bream 1577g
12:15:20.588 14/11 中鱼       rod=732286d0 was_hooked=false
12:15:20.616 嘬饵否决 14/15   fish=05e2a013
12:15:20.625 饵优先空轮检查点 档=好 周期秒=18 第几次=1 抽档=12:15:38   ← 新 timer 已排上
12:15:20.625 14/11 嘬饵未中钩，重新排鱼
12:15:20.629 14/12 鱼状态     rod=732286d0 f0=2 hooked=false          ← 13ms 后
12:15:20.629 14/12 鱼未上钩离场，官方静默
            ↓ 到 12:17:58 之间：该竿零帧，12:15:38 的检查点没有开火
12:17:58.886 14/4 收竿
12:18:11.386 14/7 钓组动画位  rod=732286d0 f5=0x800                   ← 鱼竿一直在手
```

**Case 2 —— 11:57:19，同类，换成另一根竿**

```
11:57:10.944 14/14 rod=bbb03f99 bream 241g
11:57:19.325 14/11 rod=bbb03f99 was_hooked=false
11:57:19.348 嘬饵否决 14/15
11:57:19.367 14/12 f0=2 hooked=false
→ 到 11:59:41 之间，另两竿各出 2 尾（11:57:29 / 11:58:02 / 11:58:15 / 11:58:35），bbb03f99 0 尾
```

**Case 3 —— 11:59:38/41，两竿同时停摆（玩家报的那次）**

```
11:59:38.941 14/11 rod=732286d0 fish=89428817 bream 4312g → 14/15 → 14/12 f0=2
11:59:41.246 14/11 rod=e1fc4b36 fish=027f0b44 bream  203g → 14/15 → 14/12 f0=2
→ 两根在水的竿同时进入停摆，此后无任何 14/14
```

### 这不可能是「嘬饵概率太高」

逐尾核对当日嘬饵（发鱼重量 vs 钩容 $r$）`[事实]`：

| 鱼重 | 是否判嘬饵 | $r$ 判定 |
|---|---|---|
| 203g / 241g | 是 | $r<0.25$，小鱼惩罚（`hookSolidHold` 的 `solid *= .55+1.8r`） |
| 4312g | 是 | $r>1$，超钩容（`hold<1`） |
| 350g / 1740g / 2725g / 3084g | **否** | $r\in[0.25,0.8]$，`solid≈0.96` |

被判嘬饵的全是「小钩遇小鱼」和「超钩容」两端，中间区间一尾都没误判，与 `analysis-pr285`
记的「大钩靠 $r<0.25$ 惩罚刷掉小鱼（最多 41% 嘬饵）」一致。嘬饵是设计，不是缺陷；停摆与它无关。

## Solution

玩家侧看到的变化：**只要漂还在水里、钩上还有饵，这根竿就会一直在等下一口**，不会再出现
「必须收竿重抛才恢复」。嘬饵落空后该竿照常 18 秒内出下一尾；整根竿在一个咬钩周期内没有任何
动静时，服务端会自己把它救回来，而不是等玩家发现。

服务端侧守一条不变量，不碰任何概率：

> 对任一竿，从 `14/2 抛投成功` 到 `14/4 收竿` 之间，只要 `InWater ∧ canFishWithBait`，
> 下面三条必须恒有其一成立：① 存在咬钩 timer；② 存在合法在途鱼（`Pending` 且已推送／
> 正在推送／有重推 timer）；③ 本杆已进终局（`Resolved`）。三者皆无 = 停摆，属 bug。

## User Stories

1. 作为玩家，我抛竿后只要漂还在水里、钩上还有饵，就不该出现「十分钟没动静、必须收竿重抛」。
2. 作为玩家，我提竿落空（鱼只嘬了口饵）之后，这根竿应该继续等下一口，而不是整根停掉。
3. 边界：提竿**中钩**后该竿进入搏鱼、不再出鱼，是正确行为，不算停摆。
4. 边界：玩家已收竿（`14/4`）、或钩上已无饵时，静默是正常的，巡检不得补鱼。
5. 边界：玩家断线期间该竿状态保留，重连后按恢复逻辑续上，巡检不得替它出鱼。
6. 作为维护者，我想在一根竿停摆超过一个咬钩周期时，从日志里立刻看到补 arm 记录，而不是靠玩家感觉。

## Implementation Decisions

- 模块：`internal/gameserver`
- **成因 A（补排被守卫静默拒绝）**：`finishNibbleHook` 收尾时原以 `st.Pending` 取「当前鱼」再清
  `st.pushing`，但 14/15 期间抢跑的 14/12 可能已把 `Pending` 清成 `nil`，`if st.pushing == pending`
  永不成立 → `pushing` 残留 → 补排撞上 `scheduleBiteStateWithHook` 的守卫
  `!resetCast && (Pending!=nil || PushSent || pushing!=nil)` 直接返回 false，**不打印任何日志**。
  改法：`finishNibbleHook` 接收 `pending` 入参；清 `Pending/PushSent/Hooked/Resolved/PendingRepush`
  的条件放宽为 `st.Pending == pending || st.Pending == nil`；`st.pushing` 用入参比对；
  补排判据在锁内按实时状态重算，与 `scheduleBiteState` 的守卫逐条对齐（不看 `Resolved`）。
  （守卫里的 `PushSent` 已在**成因 D** 中移除，此处描述的是当时的旧判据。）
- **成因 B（迟到的 14/12 掐掉刚 arm 的 timer）**：`hFishingLeft` 的 `f0=1/2/8` 分支先
  `cancelBiteTimerLocked()` 再补排，`f0=3/5` 分支还会累加 `PendingRepush` 并可能置 `Resolved`。
  而 14/15 触发的 `f0=2` / `f0=5` 与 14/11 同毫秒到达，属于**离场回执**，不是真脱钩。
  改法：两个分支都在 `st.Pending == nil` 时按离场回执提前返回（记 `14/12 无在途鱼，按离场回执忽略`），
  不取消 timer、不置 `Resolved`、不进拒收路径。`f0=3/5` 这一侧的良性早退已在
  `specs/changes/nibble-veto-fish-leave/` 落地，本次补齐 `f0=1/2/8`。
- **成因 C（没有任何兜底）**：本仓缺 S 版 1.11 的 `maybeRecoverStalledBite`，任何一处漏 arm 都是
  永久静默。新增 `fishing_watchdog.go`：2 秒巡检所有竿（`fishMu` 下取快照，再逐竿取 `st.mu`），
  停摆判据见下，命中时打印 `咬钩链停摆巡检补 arm`；在 `Server.Serve` 内启停（测试不启动）。
- **成因 A 的二级兜底**：补排被拒时调 `rescueRejectedBiteSchedule`——先按同一套守卫
  （轮损 / 无饵 / 在途鱼 / 推送中 / 是否真停摆）复核，再走一次 `scheduleBiteState` 正常排竿；
  仍被拒就交出，由 2 秒巡检兜底。**不装裸 timer**：`armBiteTimerLocked(now+1s)` 会绕过档位
  延迟、`Bonus`/pace、饵优先预抽、`castGeneration` 递增与 `Extra/Batch` 清理，等于给这根竿
  另设一套咬钩节奏；轮损时更会留下推不出去的悬空 Pending（`pushPendingBite` 轮损直接
  return、不装 `pendingTimer`）。它只补 timer，不伪造鱼、不改概率。
- **巡检的触发窗口**：`biteChainStalledLocked` 要求 `CastActive && !Resolved && InWater &&
  !NeedBite`，且 timer / 有当前鱼（`Pending != nil`）/ `pushing` 全空。`PushSent` **不作为独立轴**
  （见下条成因 D），只在 `Pending != nil` 时才有意义。必须要求 `InWater`：
  timer 到点但钓组还没入水时 `fishing.go` 的 `if !st.InWater` 分支会置 `NeedBite=true` 后
  返回，这是**有意的等待态**（等 14/7 / 14/3 入水位；打窝竿更是一直靠「永不入水」挡住发鱼
  定时器）。不检查它就会把合法等待当停摆：timer 每 2 秒空转、`BiteAt` 反复前移、并刷出
  本 spec 验收判据要求为 0 的「巡检补 arm」日志。
- **巡检同样受排竿守卫约束**：轮损一律让出（`rigBrokenReelGUID` 非空直接 continue 并 WARN），
  钩上无饵（`canFishWithBait=false`）按正常空竿跳过。补排也走 `scheduleBiteState`，不装裸 timer。
  让出日志按「同竿同原因 60 秒一次」节流（`logWatchdogSkip`）：轮损/无饵的竿可能在水里躺很久，
  不节流就会每 2 秒刷一行 WARN，把判据 3 的验收信号淹掉。
- **巡检与概率的关系**：巡检补的是 timer，不是鱼。ticket 照常走落水保护（`paceFloorShrink`）、
  钓组就位守门、节奏档与 `canFishWithBait`，等价于把丢掉的那一次正常判鱼补回来。
- **14/15 推送口径**：作者原版无限流，本改动同样不做任何限流——每次 `finishNibbleHook` 都推
  （仅保留 #679 的 pushing 清理与本次实时判据）。**本 PR 未新增也未删除任何限流代码**：
  仓库里本来就不存在 `hook_nibble_departure_throttle` / `NibbleRejects` /
  `lastNibbleDeparture` / `nibbleDepartureWindow` 这些标识符（`git grep` 在基线 `42e977c`
  与本 PR 头均为 0 命中），此前草稿里「一并删除限流」的描述是错的。
  作者的 `maxPendingRepush`（f0=3/5 拒收重推上限）与本改动无关，保留不动。
- **f0=1/2/8 早退的副作用**：迟到离场回执走 `Pending == nil` 早退后，不再执行同分支后面的
  `settleFightReelWearState(..., "14/12")`，这一尾鱼的渔轮受力账顺延到下一次排竿/收竿时
  才落库。只影响落库时机，不影响磨损量；`TestFishLeftF02AfterNibbleKeepsTimer` 不覆盖该点，
  实机回归时按「轮子磨损未丢」复核即可。
- **巡检跳过离线会话**：断线玩家 `CastActive` 会保留，若不跳过则每 2 秒 arm、1 秒后被
  `sess==nil` 分支取消，形成无意义往返（不影响正确性，只减噪音）。已按
  `liveSessionByUID(uid) == nil → continue` 落地；重连后仍由恢复逻辑续上，巡检不替它出鱼。
  `TestWatchdogSkipsOfflineSession` 锁住。
- **顺带修一处不一致**：`fishingEndSettle` 原用裸 `st.biteTimer.Stop()`，不递增 `biteTicket`；
  已改为 `st.cancelBiteTimerLocked()`，与全仓其它取消路径一致，迟到回调不会再撞上重抛的新状态。
  `TestFishingEndCancelsBiteTicket` 锁住。
- **成因 D（迟到 14/12 f0=6 留下非法 PushSent）**：`hFishingLeft` 的 `f0=6` 分支原先无条件
  `st.PushSent = true`。14/15 推鱼离场后客户端会补报一次实体状态，若此刻 `Pending` 已被清空，
  就形成 `Pending=nil + PushSent=true` 的非法组合，而判鱼回调、排竿守卫与巡检三处都把它当
  「有在途鱼」跳过——整竿永久静默，恰好是本 spec 要消灭的现象。
  改法两层：①`f0=6` 在 `Pending == nil` 时按迟到回执提前返回（与 `f0=3/5`、`f0=1/2/8` 同构）；
  ②把 `PushSent` 的「在途」语义统一收敛为「必须有 `Pending`」——排竿守卫
  （`scheduleBiteStateWithHook`）、判鱼回调（`onRodBiteTimerTicket`）、路亚动作重排
  （`paceLureActionRearm` 两处复核）、断线恢复（`resumeFishingState`）与巡检判据
  （`biteChainStalledLocked`）都改为只看 `Pending`/`pushing`，非法残留由下一次正常排竿清回
  false 自愈。`TestFishLeftF06LateReceiptLeavesNoPushSent`、
  `TestFishLeftF06WithPendingStillMarksPushed`、`TestWatchdogHealsStalePushSent` 锁住。
- **自愈同样要查无饵**：`rescueRejectedBiteSchedule` 补 `canFishWithBait` 守卫（嘬饵扣光最后
  一份饵后，自愈再排只会排出一个到点必然走空竿分支的 timer），跳过时打
  `嘬饵否决后自愈 arm 跳过：钩上无饵` 的 WARN。`TestRescueSkipsNoBait` 锁住。
- 数据与迁移：无表变更、无迁移。
- 兼容：不改协议、不改客户端；回滚方式见 Testing Decisions。

## 运维接线与能力契约同步

- 唯一 tunable `bite_watchdog_enabled`（默认 1，关掉即回滚巡检）进 `boolTunableKeys` 与其
  长度断言的预期表（17 项），并在玩法规则页「其他」分组展示、五种语言文案由 i18n 生成器
  落盘。漏登会让 `"2"` 绕过 400，且回滚只能写库或裸调 API。本 PR 未新增/删除其它 tunable。
- **约束路径**：本 spec 是改动入口，状态保持 `in-progress`。**本 PR 不修改
  `specs/capabilities/`**：timer 不变量属于能力契约，按元规则需维护者评审 + 实机回归后
  另开 PR 下沉，证据等级届时按 `docs/agents/domain.md` 重新标注。

## Testing Decisions

已有接缝：`internal/gameserver` 单测（`newDetachTestServer`），不需要新装配。

已落地：

| 测试 | 锁住什么 |
|---|---|
| `TestFishLeftF02AfterNibbleKeepsTimer` | 复现 Case 1：嘬饵 arm 后同毫秒的 `14/12 f0=2` 不得取消 timer |
| `TestFinishNibbleHookUsesLiveState` | 扣饵期间已被新鱼接管时，不覆盖新鱼、不重复补排 |
| `TestFinishNibbleHookSkipsRescheduleAfterReelIn` | 已收竿不复活 |
| `TestFinishNibbleHookReschedulesWhenResolved` | `Resolved=true` 也要补排，不留半死态 |
| `TestFinishNibbleHookKeepsStateWhenBlocked` | `pushing` 指向别的鱼时不抢状态 |
| `TestRecoverStalledBitesArmsTimer` | 真停摆必须补 arm，且走正常排竿（`castGeneration` 递增，不是裸 timer） |
| `TestRecoverStalledBitesSkipsInFlight` | 有在途鱼时不得重复 arm |
| `TestWatchdogSkipsOfflineSession` | 断线会话的竿不得被巡检 arm |
| `TestWatchdogDisabledByTunable` | `bite_watchdog_enabled=0` 时整体关闭（回滚开关） |
| `TestWatchdogSkipsWaitingForWater` | `InWater=false + NeedBite=true` 的等入水态不是停摆，不得补 arm |
| `TestWatchdogSkipsBrokenReel` | 渔线轮损坏时巡检让出，不留悬空 Pending |
| `TestRescueRejectedBiteScheduleArms` | 自愈走正常排竿（`castGeneration` 递增） |
| `TestRescueSkipsWaitingForWater` | 等入水时自愈不得排咬钩 |
| `TestRescueSkipsBrokenReel` | 轮损时自愈让出 |
| `TestFishingEndCancelsBiteTicket` | 14/4 递增 `biteTicket`，在途回调失效 |

待补：无。同一条链路的其它分支另有既有用例顶着：`TestNibbleClearsStalePushing`、
`TestFishLeftClearsStalePushing`、`TestNibbleThenFishLeftReschedulesBite`、
`TestNibbleVetoLeaveAckBenign`、`TestNibbleVetoPushesFishLeave`。

回滚后变红（2026-12-05 复审后实测重写）：

- 成因 B（迟到 f0=2 不取消 timer）：用 `go test -overlay` 把 `handlers_game.go` 换回基线
  `42e977c`，`TestFishLeftF02AfterNibbleKeepsTimer` **FAIL**，报错落在区分性断言上：
  「迟到 f0=2 不应取消并重装 timer（旧实现会换新 timer）」。旧实现虽然最后也有 timer，
  但会 cancel→重装，换新 timer、`BiteAt` 前移、`castGeneration` +1，所以断言
  timer 指针 / `BiteAt` / `castGeneration` 三者任一不变才能区分。
- 成因 A（实时判据 + 自愈）：`TestFinishNibbleHook*` 直接调 4 参 `finishNibbleHook`，
  旧实现是 6 参，回滚后是**编译失败而不是行为变红**，因此不把它们当行为级回归证据。
- 巡检相关：`bite_watchdog_enabled=0` 或直接删掉 `runBiteWatchdog` 启动，
  `TestRecoverStalledBitesArmsTimer` / `TestRescueRejectedBiteScheduleArms` 会红。

期望值来源：Case 1 的真实时序（`抽档=12:15:38` 未开火）与 `14/15 → 同毫秒 f0=2` 的报文序列，
不是「用同样代码再算一遍」。

## 验收判据

**窗口定义**：单竿 `14/2 抛投成功` → `14/4 收竿` 之间，且 `InWater` 为真、`canFishWithBait` 为真。
窗口外的静默（没抛竿、已收竿、玩家没在钓）**不算停摆**。

1. **主判据**：窗口内相邻两次 `14/14` 间隔 ≤ 档位上界 + 5s（好档 18s + 5s = 23s）。
2. **嘬饵后**：`14/11` 被判嘬饵（推了 14/15）后 23s 内必须出现下一尾 `14/14` 或新的
   `饵优先空轮检查点`。`14/11` **中钩**时该竿进搏鱼、不再出鱼，不在此列。
3. **不变量**：日志中 `咬钩链停摆巡检补 arm` 必须为 **0**；`嘬饵否决自愈 arm 也被守卫挡下`
   必须为 **0**。出现即说明还有漏 arm 路径。
4. **嘬饵后表现符合官方口径**：不播报、不计 `escapes`、只轻耗一份饵、`catch_log` 不新增、
   奖杯保底不累计、客户端不进搏鱼（无 `14/12 f0=6`）。
5. **不作判据**（已撤回）：
   - ❌「连续 N 次否决后必须能搏鱼」——嘬饵鱼按定义不进搏鱼，永不成立；
   - ❌「嘬饵率 <10%」——不分 $r$ 只看总量会把设计结果当缺陷。正确口径是**按档位对比**
     `1-solid`：`solid = 0.96 - 0.45*max(0, r-0.8)`，`r<0.25` 再乘 `0.55+1.8r`
     （`r = 鱼重 / (hookWeightCapG × 1.35)`）。即 `r<0.25` 期望 35–47% 嘬饵，
     `0.25≤r≤0.8` 期望 4%，`r>0.8` 随超容升到 50%+。只有实测率显著偏离对应档位才是 bug。
     （旧版写「仅 $r\in[0.25,0.8]$ 出现嘬饵才算 bug」是错的：该档位本身就有 4% 设计尾部，
     2026-12-06 实机回归里 5717g 的鲤 $r=0.53$ 就正常掷中了这一次）；
   - ❌ 用 `hook_nibble_enabled=0` 做回滚判据（只把小鱼/超容鱼变成必中，验证不了停摆）。

回滚方式：巡检由 tunable `bite_watchdog_enabled`（默认 1）单独关闭；`finishNibbleHook` 与
`hFishingLeft` 的改动与巡检相互独立，可分别回滚。

### 实机回归（2026-12-06，34 分钟）

环境：本地部署实例，构建 `pr12-r2`（`2938a1f` + 本轮复审修复）；琥珀湖 HUD `40:133`、
面向东南 15m、底钓 rig12、钩 c_hook_20839/20821（size 21 / 10mm）、饵 大蒜面团/红蚯蚓/红虫、
3 根竿；窗口 01:32:29–02:06:29。

- 锤口：抛投 60、收竿 57、发鱼 36、中鱼 34、嘬饵否决 8、无饵空竿 8。
- **判据 3（主证据）：`咬钩链停摆巡检补 arm` = 0，`嘬饵否决自愈 arm 也被守卫挡下` = 0。**
- **嘬饵量符合设计**：按每次中鱼的实际重量复算 `solid`，34 次中鱼的期望嘬饵次数 = **8.78**，
  实测 **8**；8 次均可归因到对应档位（含 27881g 鲶鱼 $r=2.58$、P=84%，属超容预期）。
- **否决后确实重排了**：8 次否决后 12–21s 内均有新的 timer 事件——5 次是
  `咬钩到点但竿上无饵`（timer 已重装、只是最后一份饵被否决扣光），其余 3 次玩家当场收竿换饵。
- 判据 1/2 未取到完整窗口：玩家平均每 34s 收竿一次，且否决会把该竿最后一份饵扣掉，
  窗口（要求 `canFishWithBait` 为真）很快结束，因此不作为本轮通过项。

## Out of Scope

- 不改嘬饵概率、钩型惩罚、`hook_bite_profiles` 档案；
- 不改发鱼权重、分母、档位、咬钩节奏；
- 不改 14/15 的协议语义，不为「鱼没咬上」新增播报；
- 不改客户端。

## Further Notes

| 结论 | 等级 |
|---|---|
| Case 1/2/3 三处停摆的时序 | `[事实]`（`logs/gameserver.log`） |
| 停摆由 `pushing` 残留 + 迟到 14/12 掐 timer 造成 | `[事实]`（代码路径与时序一致，且 12:15:38 该开火未开火） |
| 嘬饵只出现在 $r<0.25$ 与 $r>1$ 两端 | `[事实]`（逐尾重量 vs `14/1` 的 `payload_parts` 钩型号） |
| 「连推 14/15 会卡客户端状态机」 | `[假设]`，当前日志不支持 |
| 11:59:41 之后 3 分钟零帧 | `[假设]`：两竿同时停摆后无鱼可发 + 期间玩家重开客户端；不是停摆本身的证据 |

「连推 14/15 会卡客户端」不支持的理由：11:57:19 单次否决后客户端一切正常；11:59 的全静默是
两竿同时被否决、服务端不再排鱼的结果；`12:02:41 隧道握手失败 magic 不符` 之后服务端被手动重启
（12:04:39 / 12:05:05），12:09:24 客户端以 `reconnect=false` 新会话回来——是重开客户端。

未验证项与取法：

1. 停摆期间客户端是否仍在轮询该竿（`14/7` 是否必然出现）→ `tools/clientlog.ps1`；
2. 实机回归建议：旧奥 35:58、夜间、大蒜面团、连续 20 分钟，按「验收判据 1~4」验收。
   若回归中重新出现「连推 14/15 后客户端异常」的证据，再另立变更讨论是否限流；本 PR 不在
   无证据的假设上预留开关。
