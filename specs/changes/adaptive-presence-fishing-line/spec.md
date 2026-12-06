# 联机鱼线自适应采样

Status: done

## Problem Statement

均匀取点会略过远端鱼线在抛投和收线时的局部弯折。

## Solution

在线形误差最大的部位保留原版顶点。客户端与网关协商后每段最多传 16 点。观察端保留收到的弯折，并继续在快照间插值。

## User Stories

- 使用试用启动器的玩家能观察到更完整的主线、漂下线和底钓子线形状，包括架上的竿。
- 使用原启动器的玩家仍可看到鱼线，并收到兼容的点数。

## Implementation Decisions

- 在 `/player-presence/update` 协商可选布尔字段 `detailedFishingLines`。客户端收到网关支持响应后才发送该字段，缺省继续使用每段 8 点。
- 维持 125 毫秒的快照轮询，每个 Unity 鱼线渲染器最多读取 64 个候选顶点。距离阈值保留端点和弯曲区，笔直线只上报端点。
- 两个快照通过归一化弧长对齐。过渡完毕后使用收到的形状，主线继续接到观察端导环。

## Testing Decisions

- 运行 `node --test cmd/rf4login/player_presence_fishing_test.cjs`，使用包含急弯、直线和点数切换的合成路径验证采样及插值。
- 用已有的网关 HTTP 测试覆盖手持、架竿以及混用新旧启动器时的协商和上限。
- 用同一条合成抛投路径对比旧版与试用版的视觉差异。

## Out of Scope

原版鱼线物理以及正式服网关发布。
