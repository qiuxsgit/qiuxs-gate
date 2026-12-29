# 秋渡首版 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在一个可执行文件中运行通用网关和独立管理端。
**Architecture:** Go 按应用校验配置，MySQL 串行保存版本快照，节点在内存选路并汇报状态。管理 API 和 MCP 复用写入与查询逻辑。
**Tech Stack:** Go 1.25+、Go MCP SDK、MySQL 8、React、TypeScript、Vite、Vitest。
**Spec:** [首版设计](../specs/2026-12-29-qiuxs-gate-design.md)

## Global Constraints

沿用 master 和当前工作树，只用本地隔离资源，禁止推送、发布或修改线上配置。
仅依赖共享 MySQL。业务转发不查库。统一写事务，跨应用路由禁止覆盖。
桌面内容区左右各留 8px，应用行高 34px。密钥不进日志、Git 或持久浏览器存储。

## Review Focus

- 重叠路径、不同头名、编码分隔符不得绕过应用隔离。
- 上游失败时 POST 不能重放，已升级或开始推流的连接不能切换。
- 跨节点并发写入与缺报不得造成错误的排空确认。
- 令牌撤销、越权、同编码重建与配置覆盖调度状态必须被拒绝。
- 弹窗切换应用不串数据，密钥只展示一次。

---

### Task 1: 路由与代理

**Files:** 创建 go.mod、internal/gate/{config,proxy}.go、对应 *_test.go。
**Interfaces:** Config 包含 Apps []App。Validate(*Config) error、Engine.Apply(Config)、Engine.ServeHTTP(http.ResponseWriter, *http.Request)、Engine.Report() Report。

- [ ] 写 TestRules、TestProxy、TestStreams，断言冲突失败、404、GET 切换、POST 单次、SSE 首帧和 WebSocket 双向。
- [ ] 运行 go test ./internal/gate，预期缺少引擎。
- [ ] 完成全量冲突校验、重写、白名单、轮询、3 次失败冷却 10 秒、在途计数、日志。
- [ ] go test -race ./... 通过后按路径提交。

### Task 2: 配置与部署

**Files:** 创建 internal/gate/{repository,service}.go、schema.sql、service_test.go。
**Interfaces:** Store 通过 MySQL 持久化 Config、令牌和 Report，Service 操作 App、调用 Engine.Apply，Status 汇总节点确认。

- [ ] TestCluster 用一次性 MySQL 验证并发冲突仅一笔成功、失联统计未知、旧版上线失败。
- [ ] go test ./... 预期缺少 Service。
- [ ] 实现配置行锁、注册、同步、摘除版本、离线判定、恢复与退场。
- [ ] 带 GATE_TEST_DSN 运行 go test -race ./... 预期通过，按路径提交。

### Task 3: 管理端和 Agent

**Files:** 创建 internal/gate/{handler,auth,mcp}.go、handler_test.go。
**Interfaces:** Service.Handler() http.Handler 提供管理 API、部署 API、/mcp，复用 Service 的校验写入。

- [ ] 写 TestManagement 验证管理员、作用域、实例查询、撤销及部署与 MCP 互斥。
- [ ] go test ./... 预期缺少 Handler。
- [ ] 实现管理员会话、两类令牌、版本化写入与 MCP 工具。
- [ ] 带 GATE_TEST_DSN 运行 go test -race ./... 预期通过，按路径提交。

### Task 4: 管理界面与运行入口

**Files:** 创建 web/src/{App,Applications,Tokens}.tsx、web/src/lib/api.ts、web/src/App.test.tsx、web/package.json、web/index.html、main.go、README.md、docs/code-map/README.md。更新 AGENTS.md 的启动与检查入口。
**Interfaces:** web/dist 由 go:embed 嵌入，管理端挂载 Service.Handler()，代理端使用 Engine。

- [ ] 写前端测试覆盖切换应用、新增、令牌展示与关闭。运行 npm run test，预期 App 缺失。
- [ ] 实现 B 分栏、上游、路由、节点和令牌界面，接入登录。完成进程启动、同步、停机、文档。
- [ ] 前端运行 typecheck、lint、test、build，Go 运行 gofmt -l .、go vet ./...、golangci-lint run、go test -race ./...，预期通过。
- [ ] 用隔离 MySQL 和 Nginx 验证双节点、协议、后台浏览器交互；检查链接和差异，按路径提交。

## Final verification

对照设计核查全部任务和代码地图，只保留本地提交。
