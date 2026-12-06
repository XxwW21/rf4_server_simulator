# 抬竿端钩型保持率与发鱼端钩型筛选同源开启

Status: done

## Problem Statement

钩型几何有两条互相配套的规则：发鱼端按钩型入口容量给超容量鱼降权（软匹配），抬竿端按同一几何把超容量鱼的首次保持率压低。但两者并不对等：`effectiveHookSpawnMatchStrength()` 在 `grade_ratio_enabled` 为真时直接返回 0，而档位比例是默认发鱼方式，于是发鱼端从不筛选钩型；抬竿端却仍然无条件用 `hookSolidHold` 写入 `HookHoldP`，由 `hookRetentionFails` 掷骰。结果是钩型只在惩罚端生效，玩家只能看到浮漂动作、抬竿却提不到鱼。

以默认 6 号钩（钩体 3.3mm，入口容量约 388g）钓 1kg 级鱼为例：`r ≈ 2.56`，`hold ≈ 0.511`、
`solid ≈ 0.166`——在 `hook_nibble_enabled=1` 下这意味着约 **83%** 的抬竿会被
`finishNibbleHook` 静默判成嘬饵离场，只有 17% 能进搏鱼。钓 1737g 级鱼时 `solid` 触底
0.15，否决率升到 85%。钩越小入口容量越低、`r` 越大，被这条单边惩罚压得越狠——
小钩因此比大钩难上鱼得多。现场默认 `hook_nibble_enabled=0` 时这条路径不触发，
因此该比例是配置相关的可复现值，而不是对现场对局的观测值。

## Solution

抬竿端的钩型几何惩罚改为与发鱼端筛选同源：只有当**这一尾鱼**在发鱼端真的经过钩型软匹配筛选时，抬竿端才按几何同时压 `solid` 与 `hold`；未经过筛选的鱼两个值都固定为 1，把这一尾鱼是否上钩、是否跑掉交还给咬口延迟与钓组物理（竿、线、轮）裁决。管理员把 `hook_spawn_match_strength` 调到大于 0 且关闭档位比例后，几何惩罚按原公式恢复。钩型档案的咬口倍率与保持倍率、`over_capacity_hold_floor` 等后台参数继续照常生效，不改动 `hookSolidHold` 的绝对概率曲线。

## User Stories

1. 作为手竿玩家，我不希望因为默认发鱼方式不做钩型筛选，抬竿却按钩容量单边惩罚，导致黑漂连续空竿。
2. 作为管理员，我希望打开 `hook_spawn_match_strength` 并关闭档位比例后，完整的钩型真实性模型（发鱼端降权 + 抬竿端保持率）一起生效。
3. 作为玩家，我希望钩型档案里配置的保持倍率和超载保持下限不会因为这次一致化调整而失效。

## Implementation Decisions

- `internal/gameserver/fishing.go`：`RolledFish` 新增 `HookSpawnMatched bool`，注释写明「发鱼端是否真的经过了钩型软匹配筛选」。
- `internal/gameserver/fish_hunt.go`：`sampleHuntWeight` 在 `strength > 0 && !force` 分支内把 `hookMatched` 置真并随四个 return 点一起返回，由 `fishing.go` 构造 `RolledFish` 时写入 `HookSpawnMatched`；`applyHookBiteQuality` 改为 `if !f.HookSpawnMatched { solid, hold = 1, 1 }`，在注释中写明两条路径同出 `hookSolidHold`、未筛选不得单边惩罚。
- 不复用 `effectiveHookSpawnMatchStrength() > 0` 作为「本尾是否被筛选」的代理：奖杯保底鱼（`h.Pity >= 60 || h.BigMiss >= 2`）会在 `forceTrophy` 下跳过软匹配，闸门只看全局强度会错误地惩罚这类本应保底的鱼。逐尾透传与采样同源，才与发鱼端严格一致。
- 两条否决路径（14/11 通用分支与海钓 14/9 分支）都经 `hookRetentionFails`，因此在 `applyHookBiteQuality` 写入 `hookSolidHold` 结果处收敛一次即可同时覆盖。
- `hook_nibble_enabled` 语义不变：仍只控制首次中钩前的咬口质量随机。但该随机与保持率同出 `hookSolidHold` 几何，因此同样受本次闸门约束——未筛选的鱼不再有嘬饵否决。

## Testing Decisions

- `TestHookRetentionGatedBySpawnMatch`（`internal/gameserver/fish_hunt_test.go`）：未筛选时 3.3mm 钩配 995g 鱼 `HookHoldP` 必须为 1；`HookSpawnMatched: true` 且 `hook_spawn_match_strength=2` 时 `HookHoldP` 必须小于 0.9。红态输出 `HookHoldP=0.511`，与几何推算一致。
- 新增 `TestHookNibbleGatedBySpawnMatch`：未筛选时 200 次抽样全判 `solid`（无嘬饵）；筛选生效时 200 次中至少 100 次判嘬饵，覆盖 `hook_nibble_enabled=1` 下的嘬饵路径。
- 新增 `internal/gameserver/hook_gate_e2e_test.go` 的 `TestStrikeHookGateEndToEnd`：走真实 `hFishingHooked`（14/11）三分支——档位比例开启未筛选不惩罚、奖杯保底跳过筛选不惩罚（`HookSpawnMatched:false` + `strength=2`）、软匹配生效按几何惩罚（`Hooked=false` 且 `BiteQuality=="nibble"`），断言落在 14/11 结果与 `hookRetentionFails` 上，不停留在中间量。
- 调整 `TestHookNibbleSwitchKeepsProfileHoldMultiplier` 的期望：基线保持率由 0.5 变为 1.0，乘以档案保持倍率 0.5 后为 0.5（原为 0.25）。
- 回归门禁：`go build ./...`、`go vet ./...`、`go run ./tools/doccheck`、`go test ./... -count=1`。

## Out of Scope

- 不重新标定 `hookSolidHold` 的绝对概率曲线，也不调整钩型入口容量系数。
- 不改动钩型档案（`hook_bite_profile`）的默认倍率与下限。
- 不改变客户端 14/14 搏鱼常数与「叼住后吐出」的本地随机，那是独立的一条路径。
- 不新增后台开关或管理页面。

## Further Notes

- `[事实]` 默认钩（size 6、钩体 3.3mm）入口容量 `8 × 3.3³ × 1.35 ≈ 388g`；995g 鱼
  `r=2.56` 得 `hold=0.511`，1083g 鱼 `r=2.79` 得 `hold=0.500`。
- `[事实]` 默认发鱼方式 `grade_ratio_enabled=1` 时 `effectiveHookSpawnMatchStrength()`
  恒返回 0，`hook_spawn_match_strength` 即便被配置也不生效——筛选端全关、惩罚端全开。
- `[推断]` 修好后默认配置下超容量鱼会进入搏鱼，仍可能被竿线轮拉力限制跑掉，但那是有
  反馈的正常过程，而不是浮漂下沉后静默消失。
