# 秋渡 · Qiuxs Gate

一套独立运行的 Go 应用网关。通过独立部署的 React 管理端维护应用、路由、路径白名单和上游，多个进程共享 MySQL。支持 HTTP、WebSocket 和 SSE。

## 生产发布

使用 [Jenkins 生产流水线与 AEC 配置说明](docs/production.md)。前后端分别按 tag 发布。首次切换先部署前端并配置 Nginx，验证管理端后再滚动发布网关。

## 本地启动

准备 Go 1.25 以上、Node.js 22.12 以上和独立的 MySQL 8 数据库。先建空库并授予网关账号建表、读写权限，程序启动时执行幂等的[初始化 SQL](internal/gate/schema.sql)。不要将数据库密码或令牌写入仓库。

```sh
go build -o qiuxs-gate .
# 通过运行环境注入 DB_HOST、DB_USER、DB_PASSWORD、首次登录密码 GATE_ADMIN_PASSWORD
./qiuxs-gate
```

| 环境变量 | 含义 |
| --- | --- |
| DB_HOST / DB_PORT | MySQL 主机和端口，默认端口 3306 |
| DB_USER / DB_PASSWORD | MySQL 账号和密码 |
| DB_NAME | 默认 `qiuxs_gate` |
| GATE_DSN | 仅在以上五项均为空时兼容旧版 DSN |
| GATE_ADMIN_PASSWORD | 第一次启动需要 至少 9 个字符且不超过 72 字节的密码，保存摘要后可移除，不会覆盖已有密码 |
| GATE_ADMIN_ADDR | 默认 `127.0.0.1:9090`，管理 API、部署 API、MCP 和健康检查共用 |
| GATE_PROXY_ADDR | 默认 `127.0.0.1:8080`，只转发应用请求 |

另开终端启动管理端。Vite 将 `/api/` 请求转发到本地 9090 端口。

```sh
cd web && npm ci && npm run dev
```

访问 [管理后台](http://localhost:5173/apps)，登录后点击应用列表的 ＋。添加应用、上游和路由，例如选择路径前缀 `/mall` 并移除前缀，白名单填写 `/api, /ws`，勾选启用后创建。`/mall/api/items` 会到达上游的 `/api/items`，`/mall/admin` 返回 404。白名单留空拒绝全部，填 `/` 开放全部。不同应用不能配置能同时命中同一请求的规则，停用仍占用规则。

## 接入和运行

生产环境为管理端使用受限网络、独立主机名及 TLS，禁止通过公共代理暴露管理端口。管理端与代理端分开域名可以避免浏览器向业务服务发送管理端 Cookie。上游地址无网段限制，请只给可信管理员和 Agent 赋权。建议用网络策略限制网关能访问的内网服务。文件直传、直读存储服务。

外部 Nginx 负责 TLS。下例适用于普通直连部署，使用生产流水线的 502 摘流时按[生产入口配置](docs/production.md#入口流量)开启入口重试。保留原 Host，传递升级头，允许 SSE 响应的 `X-Accel-Buffering: no` 生效。空闲超时按上游心跳配置。

```nginx
# http 块
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      '';
}
upstream qiuxs_gate {
    server 127.0.0.1:8080;
}
# 放入实际绑定域名和证书的 server 块
# location / {
#     proxy_pass http://qiuxs_gate;
#     proxy_http_version 1.1;
#     proxy_set_header Host $http_host;
#     proxy_set_header Upgrade $http_upgrade;
#     proxy_set_header Connection $connection_upgrade;
#     proxy_next_upstream off;
#     proxy_read_timeout 5m;
# }
```

实例排空后可以改址，旧地址保留到显式恢复上线或管理员删除该实例。每个进程使用独立节点 ID，启动后每秒同步。正常停机等待存量请求和长连接结束。异常退出会保留失联记录，只有确认旧进程已经终止后才在后台移除，否则摘除确认可能失真。数据库不可用时已运行节点保留原路由，不要继续部署。

代理仅在无请求体的 GET、HEAD 失败且尚未开始响应时切换一次上游。POST 不跨实例重试。Go Transport 可能在连接异常时重发携带幂等键的请求，业务端仍需保证幂等。

## 滚动部署与 MCP

后台签发的完整令牌只显示一次，通过请求头 `Authorization: Bearer <token>` 传递。吊销后拒绝后续调用。两类令牌不能互换。

新增部署令牌时，可在“授权应用”中选择单个应用或“全部应用（含新增）”。后者自动覆盖以后创建的应用。已有单应用令牌的权限不变。两种范围都只允许查询、摘除和恢复实例。以管理端的 `/api/apps/mall/upstreams/web1` 为实例路径，每次只处理一个实例。

1. POST 实例路径加 `/drain`，保存响应中的 `drainVersion`。
2. GET 实例路径，核对本次版本、`allApplied` 和 `statsComplete`。任一节点未确认、数据缺失或超时均应暂停。检查 `counts.HTTP`、`counts.WS` 和 `counts.SSE`，脚本决定何时停机。网关不强制断流。
3. 直连检查新版本通过后，POST 实例路径加 `/online`，JSON 请求体为 `{"drainVersion":103}`，替换为本次实际版本。确认所有节点已应用返回的 `operationVersion` 再处理下一个实例。

MCP 客户端选择 Streamable HTTP，地址为管理端的 `/mcp`，使用 MCP 令牌。支持 `list_applications`、`get_application`、`query_instances` 和 `save_application`。读取与查询传 `{"code":"mall"}`。更新前先读取完整配置，保留应用 ID、Revision 和现有实例 ID，修改后提交整个对象。全部应用授权可以创建新应用，使用空 ID 和版本 0。配置写入不能直接改动摘除状态。

## 访问统计

默认关闭，只依赖 MySQL。启用时在所有节点设置相同的 `GATE_TRAFFIC_REDIS_URL`（如 `redis://127.0.0.1:6379/0`）和非空的 `GATE_TRAFFIC_PREFIX`（如 `gate:dev`），不同部署使用不同前缀。URL 留空关闭统计。配置无效时统计报错，网关继续转发。

在应用详情的「访问监控」中添加规则。路径使用路由处理后的上游路径，区分大小写，忽略方法、域名和查询串。精确匹配优先，再按完整路径段选最长前缀。规则不影响放行，修改后只影响新请求。通过 MCP 更新应用时，省略 `TrafficRules` 保留已有规则，显式传 `[]` 清空。

按北京时间整点分组。每个开始转发的网关节点计一次。同节点切换上游仍计一次，跨两个节点分别转发计两次，WebSocket 和 SSE 只计建立连接的请求。每节点每小时每应用最多展开 10,000 个路径，单条最多 1,024 字节。超限的新明细归到命中规则的「未展开」，未命中只计「其他」。避免监控路径含敏感信息的接口。

每秒上报 Redis，每分钟落库。节点只保留本小时与上小时，停机最多用 3 秒补发。Redis 数据保留至该小时结束后 48 小时，MySQL 历史不自动清理。进程异常退出、上报积压过期、Redis 数据丢失或数据库故障超过保留期均可能漏计。

登录后打开[访问统计](http://localhost:5173/traffic)，选择今天、近 7 天、近 30 天或自定义日期（含结束日）。单日按小时显示，跨日按天汇总。超过 366 天时，趋势图从最近 366 天开始分段展示。点击「上一段」或「下一段」切换，访问总量和排行始终按完整区间统计。点击应用编码再点击规则名称查看 URL 排行，路径搜索只筛选列表。无规则的应用只展示总量和趋势。

看板仅在打开时每分钟自动查询一次 MySQL，也可手动刷新。管理员接口 `GET /api/traffic` 接收整点 Unix 秒 `from`（含）和 `to`（不含），按 `appId`、`ruleId` 逐层筛选。URL 列表支持 `search`，各层排行支持 `page`、`size`，默认每页 20 条。进行中的小时可能还有请求待写入。节点上报异常或失联时数据可能不完整，最近写入时间不代表所有节点已同步。

## 开发验证

本地验证看板时，为上面的 `/mall` 示例应用添加启用的前缀规则 `/api/items`，待网关同步后访问 `/mall/api/items?page=1`、`/mall/api/items?page=2` 和 `/mall/api/other` 各一次。等待正常落库后刷新看板，核对应用增加 3 次，规则和 URL `/api/items` 各增加 2 次，「其他」增加 1 次且不可下钻。

访问统计集成测试还需通过 `GATE_TEST_REDIS_URL` 指向本地测试 Redis，未配置时跳过。测试以随机前缀隔离数据。模拟落库失败需要测试账号在独立测试库 `gatetest` 上有 `TRIGGER` 权限，生产运行账号无需此权限。

```sh
(cd web && npm run typecheck && npm run lint && npm run test && npm run build)
gofmt -l .
go vet ./...
golangci-lint run
go test -race -count=1 ./...
```

前端构建产物在 `web/dist/`，Go 构建和测试不依赖此目录。MySQL 集成测试只使用独立、可清空的本地测试库 `gatetest`，通过 `GATE_TEST_DSN` 传入，未设置会跳过。不要与运行中的网关共用测试库。

[代码地图](docs/code-map/README.md) · [首版设计](docs/superpowers/specs/2026-12-29-qiuxs-gate-design.md)
