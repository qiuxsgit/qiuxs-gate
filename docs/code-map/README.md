# 秋渡代码地图

| 业务域 | 仓库相对路径 | 入口符号或路由 | 职责 |
| --- | --- | --- | --- |
| 进程 | [main.go](../../main.go) | run、management | 双端口、管理接口分发、节点生命周期 |
| 启动配置 | [deployment.go](../../deployment.go) | loadSettings、databaseConfig、openDB、command、probe、executeSQL | ENV_FILE、拆分数据库配置、生产启动、版本检查与 SQL 命令 |
| 就绪探测 | [main.go](../../main.go) | GET /healthz | 管理端返回运行中的构建版本 |
| 前端发布 | [Jenkinsfile.web.prod](../../Jenkinsfile.web.prod) · [管理端 Nginx 配置](../nginx/gateway_console_huacuinet_cn.inc) | web/dist、try_files | 独立同步管理端，支持直接访问子路径，转发管理接口 |
| 网关发布 | [Jenkinsfile.prod](../../Jenkinsfile.prod) · [scripts/production.sh](../../scripts/production.sh) | validate、preflight、pull、sql、deploy | 版本校验、AEC 拉取、首台执行 SQL 和串行分发 |
| 进程控制 | [scripts/server.sh](../../scripts/server.sh) | install、start、stop、restart、status | 502 摘流、启动、健康检查、恢复 |
| SQL 发布 | [internal/migration/sql.go](../../internal/migration/sql.go) · [sqls/release/v0.0.1.sql](../../sqls/release/v0.0.1.sql) | Parse、Execute | 首装五张 gate 表与后续可重复 SQL 预检执行 |
| 路由 | [internal/gate/config.go](../../internal/gate/config.go) | Validate、validateConfig、Config.match | 上游去重、冲突检测、前缀和路径白名单 |
| 代理 | [internal/gate/proxy.go](../../internal/gate/proxy.go) | Engine.ServeHTTP、attempt.RoundTrip | 轮询、冷却、转发、连接计数 |
| 配置与调度 | [internal/gate/service.go](../../internal/gate/service.go) | Service.Save、prepare、Delete、Schedule | 版本提交、排空与恢复 |
| 节点 | [internal/gate/repository.go](../../internal/gate/repository.go) | Start、Sync、Snapshot、Leave | 启动注册、心跳、统计汇总 |
| MySQL | [internal/gate/schema.sql](../../internal/gate/schema.sql) | gate_config、gate_nodes、gate_tokens、gate_admin、gate_sessions | 版本化应用配置、节点报告、令牌、管理员与登录会话 |
| 管理端 | [internal/gate/handler.go](../../internal/gate/handler.go) | /api/login、/api/logout、/api/state、/api/apps、/api/nodes/{id}、/api/tokens | 管理员请求和错误处理 |
| 部署 | [internal/gate/handler.go](../../internal/gate/handler.go) | /api/apps/{code}/upstreams/{key}、/drain、/online | 实例统计和部署操作 |
| 鉴权 | [internal/gate/auth.go](../../internal/gate/auth.go) | Bootstrap、admin、issue、authorize | 登录、令牌校验和签发范围（部署令牌可选单个或全部应用） |
| Agent | [internal/gate/mcp.go](../../internal/gate/mcp.go) | /mcp | list_applications、get_application、query_instances、save_application |
| 管理页面 | [web/src/App.tsx](../../web/src/App.tsx) | App、/apps、/nodes | 登录、BrowserRouter 导航、节点页面及状态刷新 |
| 应用页面 | [web/src/Applications.tsx](../../web/src/Applications.tsx) | Applications、Edit、`/apps/{id}/{tab}` | 创建和调度，页签为 upstreams、routes、allowlist、info |
| 令牌页面 | [web/src/Tokens.tsx](../../web/src/Tokens.tsx) | Tokens、/tokens/deploy、/tokens/mcp | 签发、展示、筛选和吊销 |
| 客户端 | [web/src/lib/api.ts](../../web/src/lib/api.ts) | api | 请求与数据类型 |

[启动及验证](../../README.md)
