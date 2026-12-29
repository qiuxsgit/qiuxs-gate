# 秋渡小时级访问统计与看板 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 管理员可按应用查看小时访问量，配置规则后从规则下钻到各 URL，未命中只计「其他」。

**Architecture:** 代理在首次转发前记入节点内存，每秒向 Redis 提交变化项的小时累计值。后台每分钟跨节点求和并幂等写入 MySQL。管理端只查 MySQL，读取节点心跳判断数据是否可能不完整。

**Tech Stack:** Go 1.25、go-redis/v9、MySQL、React 19、TypeScript、React Router、Vitest。

**Spec:** [已确认的访问统计设计](../specs/2026-12-29-url-traffic-design.md) · 实施前与本计划一起阅读。

## Global Constraints

- 北京时间整点分组，区间左闭右开。Redis 从该小时结束起保留 48 小时，节点仅保留本小时与上小时，MySQL 不自动清理。
- 每个实际转发的节点计一次，内部换上游不重复计。统计不改变路由、鉴权、转发、心跳和排空判定。未启用时仅依赖 MySQL。
- 只存命中规则的上游路径，忽略方法、域名、查询串。日志不输出路径、凭据和请求内容。计数按十进制字符串传给前端。
- 沿用当前分支及工作树。先查 `git status --short --branch` 和[代码地图](../../code-map/README.md)。当前有并行的 BrowserRouter 与独立构建改动，按实施时实际差异对接，保留原改动。每项通过后按列出的主题独立提交，仅暂存本项差异，共享文件用 `git add -p`，检查 `git diff --cached --check` 和暂存差异。
- 先在 `web/` 运行 `npm ci && npm run build`。集成测试只使用独立的 `gatetest` 库（`GATE_TEST_DSN`）和本地测试 Redis（`GATE_TEST_REDIS_URL`，每个测试独立随机前缀，只清理自己的键）。验证时检查 `-v` 输出，跳过的测试单列，不能当作通过。
- 以下限额、超时和配置名是首版实现取值，按本地压测结果复核。仅开发和验证，不归档发布版本、不改线上配置、不发布。

## Review Focus

1. 旧 MCP 客户端保存应用未携带规则，已有规则应保留。显式空数组才清空（任务 1）。
2. 10:59:59 的慢请求跨整点结束，仍计入 10 时。旧小时补发不能覆盖新小时（任务 2、3）。
3. Redis 已写成功但响应丢失，重发与进程重启均不能重复累加（任务 3）。
4. 落库期间新请求到达，旧任务不能清掉新版本的待写标记（任务 4）。
5. 快速切换应用后旧响应晚到，不能覆盖新应用的排行（任务 8）。

---

## 文件分工

后端沿用 `internal/gate/`。在 `config.go`、`service.go` 管理规则，在 `proxy.go` 接入计数和心跳标记。新增 `traffic.go` 管内存，`traffic_redis.go` 管 Redis 同步，`traffic_store.go` 管小时表读写，`traffic_worker.go` 管定时任务。`handler.go` 只处理管理员请求。启动与配置留在根目录。前端在现有应用详情配置规则，独立的 `Traffic.tsx` 负责看板。以下文件均相对仓库根目录，测试片段给出关键断言，夹具按步骤构造。

### Task 1　规则保存与匹配

**文件**　修改 `internal/gate/{config.go,service.go,mcp.go}`。新增 `internal/gate/traffic_rules_test.go`，扩展 `internal/gate/handler_test.go`。

**接口**　复用 `(*Service).Save(ctx context.Context, in App, g Grant) (App, error)`、`prefix(p, base string) bool`。新增 `App.TrafficRules []TrafficRule`，元素为 `TrafficRule{ID, Name, Mode, Path string; Enabled bool}`。提供 `(App).trafficRule(path string) (TrafficRule, bool)`。

- [ ] 复用 `sample` 写 `TestTrafficRule`，精确和前缀均配 `/api/user`，再配 `/api`。断言 `exact` 优先、最长完整段前缀次之、停用跳过、大小写敏感。覆盖重复规则、无效路径、重名和保留名「其他」。
- [ ] 用 `testCluster` 写 `TestTrafficRuleSave`，经管理员和实际 MCP 保存，检查改名保留 ID，修改路径或方式换 ID，重复及伪造 ID 拒绝，另一节点 `Sync` 后一致。

```go
// TestTrafficRule 的匹配结果，以及 TestTrafficRuleSave 的两次保存结果
if r, ok := a.trafficRule("/api/users"); !ok || r.Path != "/api" { t.Fatal(r) }
if len(omitted.TrafficRules) != 1 || len(cleared.TrafficRules) != 0 { t.Fatal("规则更新语义错误") }
```

- [ ] 运行 `go test -v ./internal/gate -run TestTrafficRule`，确认缺少规则字段或匹配方法。
- [ ] 在 `config.go` 校验并匹配 `exact|prefix`，前缀统一去除非根尾斜线。沿用 `validPath`，非空名称最多 100 字符。`service.go` 的 `prepare` 按旧应用核验 ID，克隆切片，缺省保留、空数组清空。用可选 JSON 字段保证旧 MCP 输入仍合法，补充 `save_application` 描述。
- [ ] 重跑上述测试和 `go test -v ./internal/gate -run 'TestManagement|TestRules'`，应通过且 MCP 更新无字段丢失。
- [ ] 提交 `feat(gate): 支持应用访问监控规则`。

### Task 2　请求计数与内存上限

**文件**　新增 `internal/gate/{traffic.go,traffic_test.go}`，修改 `internal/gate/{proxy.go,proxy_test.go}`。

**接口**　消费任务 1 的 `trafficRule`。新增 `Engine.traffic *trafficCounter`，`trafficKey{Hour int64; AppID, RuleID, Kind, Path string}`，`trafficValue{Count uint64; Code, Name string; Revision int64}`，`trafficBatch map[trafficKey]trafficValue`。提供 `newTrafficCounter() *trafficCounter`、`(*trafficCounter).record(at time.Time, a App, path string)`、`pending(now time.Time) trafficBatch` 和 `ack(sent trafficBatch)`。

- [ ] 在 `TestTrafficProxy` 用 `call`、`httptest` 和两个 Engine 验证设计中的三种重试。验证去前缀、不同查询串合并、白名单拒绝及无上游不计、最终 502 仍计。扩展 `TestStreams` 检查 WS、SSE 在连接存续时各计一次。
- [ ] 写 `TestTrafficCounter`，固定时间并发计数，覆盖动态 ID 分开、无规则不留路径、10:59:59 入站到 11:00 后取快照仍计入 10 时、超限和确认期间再次访问。给 `BenchmarkTrafficRecord` 加关闭、单热路径和不断变化的路径三组。

```go
// TestTrafficProxy 三次外部请求。TestTrafficCounter 在取快照后再记一次再确认旧快照。
if internalRetry != 1 || twoNodes != 2 || drain != 1 { t.Fatal(internalRetry, twoNodes, drain) }
counter.ack(first)
if got := counter.pending(now)[key].Count; got != 2 { t.Fatal(got) }
```

- [ ] 运行 `go test -race ./internal/gate -run 'TestTrafficCounter|TestTrafficProxy|TestStreams'`，应因未实现计数器失败。
- [ ] 在 `ServeHTTP` 成功选到实例并解锁后调用 `record(start,a,p)`，保持 `RoundTrip` 不变。以整点 Unix 秒为键，独立短锁下累计和标脏，锁外做 I/O。`ack` 仅清除累计值仍等于已发送值的脏标记。按小时分组淘汰，避免每次请求遍历所有键。
- [ ] 每节点每应用每小时先限 10,000 条不同规则路径组合，每条最多 1,024 字节。已有明细继续计。新路径超限记 `overflow`，保留规则 ID 并清空路径。未命中记 `other`，规则 ID 与路径均为空。其余记 `path`。
- [ ] 重跑上述命令应无竞态。运行 `go test ./internal/gate -run '^$' -bench TrafficRecord -benchmem`，记录三组耗时和分配量。
- [ ] 提交 `feat(proxy): 按首次转发记录小时访问量`。

### Task 3　按节点同步 Redis

**文件**　新增 `internal/gate/{traffic_redis.go,traffic_redis_test.go}`，修改 `go.mod`、`go.sum`。

**接口**　使用任务 2 的 `trafficBatch`。定义 `trafficBucket{Hour int64; AppID string}`、`trafficRedis{client *redis.Client; prefix, node string}`。接收者 `*trafficRedis` 提供 `push(ctx context.Context, batch trafficBatch) error`、`snapshot(ctx context.Context, b trafficBucket) (trafficBatch, string, error)`，返回跨节点累计和版本号。

- [ ] 写 `TestTrafficRedisReplay`，同一应用同一小时，节点一重传 3、再传旧值 2，节点二传 2。模拟响应丢失、重启换节点 ID 再报 1、跨小时迟到、不同部署同名应用、不同路径含分隔符。检查过期点固定为小时末后 48 小时。

```go
if beforeRestart[key].Count != 5 || afterRestart[key].Count != 6 { t.Fatal("重传或重启计数错误") }
if expiry != key.Hour+3600+48*3600 { t.Fatal(expiry) }
```

- [ ] 运行 `go test -v ./internal/gate -run TestTrafficRedis`，应缺少同步实现。
- [ ] 引入 `github.com/redis/go-redis/v9` 并运行 `go mod tidy`。按部署前缀和整点建待处理 Set，成员为应用 ID。每应用小时 Hash 中保留版本字段，其他字段无歧义编码节点、规则、类型、原始路径字节，值包含计数及展示快照。
- [ ] 按应用小时分组，每批最多 500 项，用短 Lua 脚本原子比较后写入较大累计值、递增版本、登记 Set 并设相同绝对过期点。只在值变化时更新。`snapshot` 一次读出 Hash 和版本，去掉节点维度求和，名称选最高应用修订号。小时过期后不重建。
- [ ] 重跑测试应通过，确认重复上报版本不变、旧节点贡献仍在、不同部署互不影响。
- [ ] 提交 `feat(traffic): 批量同步节点小时累计值`。

### Task 4　幂等写入 MySQL

**文件**　新增 `internal/gate/{traffic_store.go,traffic_store_test.go}`，修改 `internal/gate/{schema.sql,service_test.go,traffic_redis.go,traffic_redis_test.go}`。

**接口**　消费任务 3 的 `snapshot`。新增 `(Store).saveTraffic(ctx context.Context, batch trafficBatch) error`、`(*trafficRedis).persist(ctx context.Context, store Store, now time.Time) error`。后者供定时任务调用。

- [ ] 在 `testCluster` 的清理清单加入新表。用独立 MySQL 和 Redis 写 `TestTrafficPersist`，包括两节点并发、旧快照晚到、提交成功但未确认、提交失败恢复、任务读完版本后新增一次访问、跨小时补写。
- [ ] 写 `TestTrafficHourly`，检查同小时更新同一行，大小写不同的路径和同名重建的规则分开。按如下断言验证重复写入、版本竞态及最终补写。

```go
if rows != 1 || afterReplay != 5 { t.Fatal(rows, afterReplay) }
if !pendingAfterNewWrite || afterRetry != 6 { t.Fatal("新版本被旧任务清除") }
```

- [ ] 运行 `go test -v ./internal/gate -run 'TestTrafficPersist|TestTrafficHourly'`，应因缺表或缺方法失败。
- [ ] 在 `schema.sql` 用 `CREATE TABLE IF NOT EXISTS gate_traffic_hourly`。主键为 `hour_start BIGINT, app_id VARBINARY(64), rule_id VARBINARY(64), kind VARBINARY(8), path VARBINARY(1024)`，均非空。另存 `app_code`、`rule_name`、`revision`、`hits BIGINT UNSIGNED`、`written_at`，建 `(app_id,hour_start)` 索引。一个应用小时一个事务，500 行一批，冲突取较大次数，展示名称只用较新修订，重复数据不刷新写入时间。
- [ ] `persist` 枚举仍有效的 49 个小时 Set，按应用小时用 `SET NX EX 30` 领取任务，按快照落库。提交后用脚本比较版本再移除成员，只释放匹配本次持有者的租约。失败保留任务，后续批次继续。旧版本不得撤销新标记。
- [ ] 重跑测试并运行 `go test -race -v ./internal/gate -run TestTrafficPersist -count=3`，断言跨节点总数稳定，故障恢复后待处理集合清空。
- [ ] 提交 `feat(traffic): 幂等保存跨节点小时统计`。

### Task 5　配置、后台同步和停机

**文件**　修改 `deployment.go`、`main.go`、`main_test.go`、`internal/gate/{service.go,proxy.go}`、`README.md`、`docs/production.md`。新增 `internal/gate/{traffic_worker.go,traffic_worker_test.go}`。

**接口**　使用 `Service.ID`、`Service.store` 和任务 2–4 的计数、同步、落库方法。在 Service 中持有后台任务，新增 `(*Service).StartTraffic(url, prefix string)`、`(*Service).StopTraffic(ctx context.Context) error`，心跳 `Report.Traffic *TrafficHealth`，`TrafficHealth{Enabled, Failed bool}`。

- [ ] 写 `TestTrafficSettings` 覆盖无配置、仅从 `ENV_FILE` 取值、非法 URL 隐藏凭据。`TestTrafficWorker` 用可控的刷新调用覆盖 Redis 失败、恢复补写、MySQL 超时、关停补发、失败上报不影响选路与排空。比较同一组节点报告开关统计前后的 `aggregate`。

```go
if disabled.Enabled || !failed.Failed || recovered.Failed { t.Fatal("统计状态错误") }
if before.State != after.State || before.Complete != after.Complete { t.Fatal("统计影响排空") }
```

- [ ] 运行 `go test -v ./... -run 'TestTrafficSettings|TestTrafficWorker'`，应缺少配置和任务入口。
- [ ] `loadSettings` 用已有 `get` 读取 `GATE_TRAFFIC_REDIS_URL`、`GATE_TRAFFIC_PREFIX`。空 URL 关闭统计，启用时要求非空且全节点一致的部署前缀。非法配置只标统计异常。`main.go` 在节点注册后、启动 HTTP 前挂载，关闭时先等在途请求结束，再限时 3 秒补发并关闭客户端，确保异常退出路径也释放资源。
- [ ] 在 `traffic_worker.go` 分别启动每秒上报和每分钟落库的串行循环，单次超时初值 2 秒和 25 秒。上报按 `pending → push → 成功后 ack` 执行，落库调用 `persist`。每个循环独立记录最近错误，`Failed` 取两者并集，心跳仅读本地标记。记录失败、积压和过期丢弃数量，禁止直接输出连接串。`Report` 兼容旧节点字段缺失。
- [ ] 在运行及生产文档写明开关、限额、故障漏计边界。生产 `serve` 跳过建表，需先准备新增表，全部节点升级后再配置规则，避免旧服务回写丢字段。不改已有发布 SQL。
- [ ] 重跑上面测试及 `go test -race -v ./internal/gate -run 'TestCluster|TestDrainReservation|TestTrafficWorker'`，期望通过且无任务泄漏。
- [ ] 提交 `feat(gate): 接入访问统计生命周期与状态报告`。

### Task 6　管理员查询和数据完整性提示

**文件**　修改 `internal/gate/{handler.go,traffic_store.go,handler_test.go,traffic_store_test.go}`。

**接口**　注册 `s.admin` 保护的 `GET /api/traffic`。新增 `(Store).traffic(ctx context.Context, q trafficQuery) (trafficResult, error)`，`trafficQuery{From, To int64; AppID, RuleID, Search string; Page, Size int}`。读取任务 4 的小时表与已有 `nodes(ctx,tx)` 返回的任务 5 状态。

- [ ] 写 `TestTrafficQuery` 和 `TestTrafficAuth`。同一应用准备「用户」明细 3、2，未展开 1，其他 4。覆盖空结果、区间边界、同名不同 ID、名称快照、路径大小写、字面搜索 `%` 和 `_`、并列分页、超过 JS 安全整数的计数、任一节点失联或缺报。未登录、部署令牌和 MCP 令牌单独请求均为 401。

```go
if app.Total != "10" || rule.Total != "6" || filtered.Total != "6" { t.Fatal("筛选改变总数") }
if filtered.Overflow != "1" || filtered.ParentTotal != "10" { t.Fatal("缺少未展开或占比分母") }
```

- [ ] 运行 `go test -v ./internal/gate -run 'TestTrafficQuery|TestTrafficAuth'`，应缺少查询方法或路由。
- [ ] 在 `handler.go` 解析 `from,to,appId,ruleId,search,page,size`。整点 Unix 秒且 `from < to`，规则依赖应用，搜索限 URL 层，页码从 1 起，每页默认 20、最高 100。无效组合返回 400。不指定应用时按应用汇总，指定应用时按规则和「其他」汇总，指定规则时列出路径。查询用参数绑定和只读事务，按内部 ID 或路径聚合，次数降序后按 ID 或路径字节升序。搜索只影响路径列表和匹配行数。
- [ ] 在 `traffic_store.go` 返回 `trafficResult`，JSON 沿用首字母大写。`Total,ParentTotal,Overflow` 为字符串，`Trend` 为 `[{Hour,Count}]`，`Rows` 为 `[{ID,Name,Kind,Count}]`，`Kind` 取 `app|rule|other|path`，路径放 `Name`。另含 `AppCode,RuleName,Matched,WrittenAt,Health,HasRules`。`Matched` 为分页前匹配行数，时间用 Unix 秒，`WrittenAt` 无数据为 null。按查询范围最新修订取名称，停用或删除的历史仍可查。`HasRules` 结合现有配置和历史命中判断，未展开随规则汇总，单独提示。健康状态 `ok|disabled|incomplete`，仅全部新鲜节点明确关闭才显示停用，缺节点、状态缺失、混用开关或任意失败均提示不完整。
- [ ] 重跑上述测试及 `go test -v ./internal/gate -run TestManagement`，应通过，关闭 Redis 后历史仍可读。
- [ ] 提交 `feat(admin): 提供访问统计分层查询`。

### Task 7　应用监控规则编辑

**文件**　修改 `web/src/{Applications.tsx,lib/api.ts,App.test.tsx,style.css}`。

**接口**　`Application.TrafficRules?: TrafficRule[]`，字段与任务 1 相同，`Mode` 限 `"exact" | "prefix"`。沿用 `Edit` 和 `api<Application>("apps","POST",data)`。

- [ ] 写测试 `访问监控保留规则 ID 并允许清空`。从 `/apps/orders/traffic` 进入，编辑、新增、停用、删除最后一条，拦截保存请求。检查接口返回冲突时仍保留输入。

```tsx
expect(renamed.TrafficRules[0].ID).toBe("r1")
expect(cleared.TrafficRules).toEqual([])
expect(screen.getByDisplayValue("用户")).toBeTruthy()
```

- [ ] 运行 `(cd web && npm run test -- src/App.test.tsx -t 访问监控)`，应找不到监控编辑项。
- [ ] 在 `tabs` 末尾追加 `traffic`，保留现有 0–3 页签编号。新增与编辑均可配置名称、方式、路径、启用开关。未新增规则时兼容缺省数组。提示路径已按路由移除前缀、查询参数忽略、敏感路径避免采集、超限归入「未展开」。
- [ ] 重跑完整 `App.test.tsx` 和 `npm run typecheck`（在 `web/` 内），现有路由回退、基本信息、令牌页及新增测试均应通过。
- [ ] 提交 `feat(web): 在应用详情编辑访问监控规则`。

### Task 8　看板与端到端核验

**文件**　新增 `web/src/{Traffic.tsx,Traffic.test.tsx}`，修改 `web/src/{App.tsx,lib/api.ts,style.css}`、`README.md`、`docs/code-map/README.md`。

**接口**　`lib/api.ts` 对齐任务 6 的返回字段，`getTraffic(params: URLSearchParams): Promise<TrafficResult>` 复用 `api<T>`。`Traffic.tsx` 默认导出 `Traffic(): React.ReactElement`，BrowserRouter 注册 `/traffic`。应用与规则用内部 ID，筛选和下钻状态存查询串。

- [ ] 用 Vitest 模拟任务 6 数据，写 `访问统计逐层下钻`、`旧响应不会覆盖新应用`、`看板卸载停止刷新`。覆盖跨北京时间午夜、近 7 天、近 30 天、自定义日期、分页搜索、面包屑返回、占比分母为零、超限、无规则、空数据、同步失败及手动刷新。

```tsx
expect(await screen.findByText("60.00%")).toBeTruthy()
expect(screen.queryByRole("link", {name:"其他"})).toBeNull()
// 先返回订单结果，再兑现旧请求，最后切走并推进假时钟 60 秒
expect(screen.queryByText("/api/old")).toBeNull()
expect(trafficCallsAfterLeaving).toBe(trafficCallsBeforeLeaving)
```

- [ ] 运行 `(cd web && npm run test -- src/Traffic.test.tsx)`，应缺少看板或找不到入口。
- [ ] 接入菜单、图标、路由。默认今天，按北京时间生成区间，结束日期包含当天。单日按小时补齐零值，跨日按天求和。使用 SVG 和表格显示趋势、总量、占比、排行与可下钻链接，`BigInt` 计算合计与百分比。无规则只显示应用总数，「其他」不可点击，「未展开」不作为 URL 列表项。区分进行中、最近写入、停用、不完整、空数据和查询失败。
- [ ] 页面挂载时请求，手动和每 60 秒刷新，离开清理定时器，使用请求序号忽略迟到结果。与现有 3 秒 `state` 刷新分开。重跑组件测试应通过。
- [ ] 更新代码地图、运行入口和验证步骤。使用本地隔离依赖启动两个独立网关和测试上游，在 `web/` 执行 `npm run dev`。通过实际管理页面配置规则，发出任务 2 的三种请求，在正常一次落库后核对 URL、规则和应用均增加 4。再发未命中请求，只增加应用和「其他」。切换节点查看相同结果，跨小时和 Redis 暂停恢复后再核对。
- [ ] 对比关闭与启用统计时相同并发、路径分布下的转发延迟、峰值内存、Redis 占用和落库耗时。记录样本量和结果。检查高基数流量触发上限时原路径仍计、总数可对账，Redis 超时不拖住业务请求。
- [ ] 仓库根目录运行 `gofmt -l .`（无输出）、`go vet ./...`、`golangci-lint run`、`go test -v ./...`、`go test -race ./internal/gate`，逐项通过且确认集成测试真实执行。在 `web/` 依次执行 `npm run typecheck && npm run lint && npm run test && npm run build`，均应退出 0。核对文档链接及 `git diff --check`。
- [ ] 提交 `feat(web): 增加小时访问量看板和 URL 下钻`，用 `git status --short --branch` 和 `git log -8 --oneline` 核实范围，报告未验证项和剩余并行改动。
