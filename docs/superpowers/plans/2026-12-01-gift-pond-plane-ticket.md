# 福袋池塘飞机票 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将福袋池塘改成参考挪威海的 30 分钟飞机票地图，并取消每日 10 个福袋上限。

**Architecture:** 复用现有 `3/38` 购票、`trip_state`、`place_access(kind='trip')`、档案 `f23` 和客户端钓鱼游到期返图机制。仅对 `level_ban` 增加固定票价、30 分钟单次时长和不限购规则，同时让所有进入地图路径要求有效票。

**Tech Stack:** Go, SQLite, internal wire protocol, Admin SPA, PowerShell deployment

**Spec:** `specs/changes/gift-pond/spec.md`

## Global Constraints

- 金额内部使用百分位，100000 银币编码为 `10_000_000`，5 金币编码为 `500`。
- 福袋池塘机票时长固定为 1800 秒。
- 福袋池塘不应用普通钓鱼游的 3 次购买上限。
- 无票进入必须整体拒绝，不得扣款或改写玩家位置。
- 购票与计时写操作必须使用现有事务和幂等路径。
- 客户端基线保持 `4.0.25034`，继续使用现有 `f23` 协议形状。

## Review Focus

- 玩家只有金币而没有足够银币时，必须选择金币按钮并用金币付款。
- 玩家既无足够银币也无足够金币时，位置和钱包必须保持原值。
- 同一玩家连续购买多张福袋机票时，不得触发普通钓鱼游的 3 次上限。
- 票到期后 `f23` 必须消失，客户端才能执行挪威海同款自动返图。
- 日常计数超过 10 后仍必须继续派袋。

---

### Task 1: 福袋机票价格与时长

**Files:**
- Modify: `internal/gameserver/world.go`
- Test: `internal/gameserver/trip_test.go`
- Test: `internal/gameserver/native_giftpond_test.go`

**Interfaces:**
- Produces: `tripDurationSecForPlace(ctx context.Context, place string) int64`
- Produces: `tripPurchaseLimit(place string) int`
- Consumes: `placeTripPrices`, `currentTripDurationSec`, `tripMaxPurchases`

- [ ] **Step 1: Write the failing tests**

```go
func TestGiftPondPlaneTicketPricesAndDuration(t *testing.T) {
    // level_ban 必须为 Silver=10_000_000、Gold=500。
    // currentTripDurationSec 默认 18000，但 level_ban 必须返回 1800。
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/gameserver -run TestGiftPondPlaneTicketPricesAndDuration -count=1`

Expected: FAIL because `level_ban` is absent and the per-place duration helper is undefined.

- [ ] **Step 3: Implement price and duration**

Add `level_ban` to `placeTripPrices`. Add `tripDurationSecForPlace` and
`tripPurchaseLimit`. Use 1800 seconds and unlimited purchases only for
`level_ban`. Replace direct duration and cap reads in `hPlaceTripTx`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/gameserver -run 'TestGiftPondPlaneTicketPricesAndDuration|TestPlaceTrip' -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/gameserver/world.go internal/gameserver/trip_test.go internal/gameserver/native_giftpond_test.go
git commit -m "feat: add gift pond plane ticket pricing"
```

### Task 2: Enforce ticket-only entry

**Files:**
- Modify: `internal/gameserver/handlers_game.go`
- Modify: `internal/gameserver/trip.go`
- Test: `internal/gameserver/trip_review_test.go`
- Test: `internal/gameserver/player_location_test.go`

**Interfaces:**
- Consumes: `activeTripRemainingSec(ctx context.Context, uid int64, place string) (int64, bool)`
- Produces: `giftPondEntryAllowed(ctx context.Context, uid int64) (bool, error)`

- [ ] **Step 1: Write the failing tests**

```go
func TestGiftPondTravelRequiresActivePlaneTicket(t *testing.T) {
    // 无票 1/14 必须业务失败且位置不变。
    // 购票后 1/14 必须成功。
    // 有效票重进不重复扣费。
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/gameserver -run TestGiftPondTravelRequiresActivePlaneTicket -count=1`

Expected: FAIL because current code allows free `1/14` travel to `level_ban`.

- [ ] **Step 3: Implement ticket-only entry**

Add a gift pond-specific check before `settleTravel` in both keyed `1/13` and
`1/14`. Require the global activity switch plus a positive `trip_state`
remaining time. Reply with a business error without modifying location when
the check fails.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/gameserver -run 'TestGiftPondTravelRequiresActivePlaneTicket|TestTravelLockedVoucherMapRejected' -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/gameserver/handlers_game.go internal/gameserver/trip.go internal/gameserver/trip_review_test.go internal/gameserver/player_location_test.go
git commit -m "feat: require gift pond plane ticket for entry"
```

### Task 3: Remove the daily catch cap

**Files:**
- Modify: `internal/gameserver/native_giftpond.go`
- Test: `internal/gameserver/native_giftpond_test.go`

**Interfaces:**
- Consumes: `giftPondEnabled()`, `giftPondMapKey`
- Produces: `giftPondActive(ctx context.Context, uid int64, locLevel string) bool`

- [ ] **Step 1: Write the failing test**

```go
func TestGiftPondActiveIgnoresDailyLimit(t *testing.T) {
    // 写入计数 10，旧上限 10，仍然必须返回 true。
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/gameserver -run TestGiftPondActiveIgnoresDailyLimit -count=1`

Expected: FAIL because current `giftPondActive` rejects players at the daily count.

- [ ] **Step 3: Remove the gate**

Make `giftPondActive` depend only on the global switch and map key. Keep the
daily counter for operational statistics, and make the status endpoint report
`daily_limit: 0` to mean unlimited.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/gameserver -run 'GiftPond|GiftBag' -count=1`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/gameserver/native_giftpond.go internal/gameserver/native_giftpond_test.go
git commit -m "feat: remove gift pond daily catch cap"
```

### Task 4: Verify expiry, protocol, deployment, and real entry flow

**Files:**
- Modify: `specs/changes/gift-pond/spec.md` only if observed behavior differs.
- Test: `internal/gameserver/trip_integration_test.go`
- Test: `internal/gameserver/profilebuild` coverage through existing trip tests.

**Interfaces:**
- Consumes: `consumeTripTimes(now time.Time) bool`
- Consumes: `BuildProfile307W(ctx context.Context, uid int64, wNow int64) (*proto.Value, error)`

- [ ] **Step 1: Write the failing expiry test**

```go
func TestGiftPondTicketExpiresAfterThirtyMinutes(t *testing.T) {
    // 初始 1800 秒。
    // 模拟在线超过 1800 秒后，remaining=0 且 place_access 被删除。
    // 新档案的 f23 不再包含 level_ban。
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/gameserver -run TestGiftPondTicketExpiresAfterThirtyMinutes -count=1`

Expected: FAIL until the special duration and expiry setup are wired to the test.

- [ ] **Step 3: Implement only missing wiring**

If Tasks 1-3 already provide the behavior, keep production code unchanged and
complete the test fixture. Do not add a new expiry mechanism.

- [ ] **Step 4: Run all gates**

Run: `go test ./...`

Run: `go vet ./...`

Run: `go build ./...`

Expected: every command exits 0.

- [ ] **Step 5: Build and deploy Linux binaries**

Build `cmd/admin` and `cmd/gameserver` with `GOOS=linux`,
`GOARCH=amd64`, and `CGO_ENABLED=0`. Upload with checksums, back up the live
binaries, restart `rf4-admin` and `rf4-gameserver`, then verify:

- `GET http://127.0.0.1:9345/api/dev/giftpond/state` reports `daily_limit: 0`.
- Admin page contains `giftpond_enabled`.
- All three services are active.

- [ ] **Step 6: Commit**

```bash
git add internal/gameserver/trip_integration_test.go specs/changes/gift-pond/spec.md
git commit -m "test: cover gift pond ticket expiry"
```
