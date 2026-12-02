# 游戏内登录绑定已认证账号

Status: done

## Problem Statement

开启游戏内登录后，未识别出凭据的请求仍可能按来源 IP 的 Portal 绑定进入另一个账号。多人共用出口时，同一 IP 可以对应不同玩家。

## Solution

游戏内登录模式仅给通过当前 HTTPS 请求验证的账号签发令牌。缺少凭据、请求格式异常或密码错误时拒绝登录。Portal 继续提供账号注册与凭据启用。

## User Stories

1. 玩家在游戏中登录账号 A 时，令牌绑定账号 A，即使同一出口的 Portal 绑定属于账号 B。
2. 游戏内登录缺少有效凭据时，玩家会收到登录失败。旧启动器可在单独的 Portal 绑定部署模式中使用。

## Implementation Decisions

- 网关在启用 `native_game_login` 时要求 HTTPS 与游戏凭据，并记录认证方式，不写入账号名、密码或令牌。
- 游戏登录响应、令牌格式和 SQLite 结构保持兼容。只使用 Portal 模式的部署保持现有行为。

## Testing Decisions

- 用真实 SQLite 建立两个账号，将来源 IP 绑定到账号 B。缺凭据、未知路径或明文请求返回 401 且令牌表不增长。账号 A 凭据通过时，返回与登记的令牌都属于账号 A。
- 既有 Portal 绑定模式测试覆盖兼容路径。

## Out of Scope

历史令牌、玩家档案和登录器本地缓存的迁移。
