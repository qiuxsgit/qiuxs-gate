# 秋渡生产流水线

前后端使用两个独立的 Jenkins 任务，均按 `RELEASE_TAG` 手动发布。[前端流水线](../Jenkinsfile.web.prod) 只同步管理端静态文件。[网关流水线](../Jenkinsfile.prod) 构建 Linux amd64 二进制，网关进程与 SQL 命令共用。AEC 管启动配置，应用、路由、上游和令牌仍在 MySQL 中动态管理。

## 管理端独立发布

1. 创建 Pipeline from SCM 任务，Script Path 为 `Jenkinsfile.web.prod`，Branch Specifier 为 `refs/tags/${RELEASE_TAG}`，启用 Fetch tags。首次运行前添加字符串参数 `RELEASE_TAG`，格式为 `vX.Y.Z-YYYYMMDD`。构建机使用 Jenkins 工具 `node-v20.19.4`，需具备 Git、Bash、SSH 和 rsync，已核验主机密钥且可免交互登录 `root@ngx1`。目标机也需要 rsync。
2. 执行前端任务。流水线核对 tag 后在 `web/` 执行 `npm ci` 和 `npm run build`，同步 `web/dist/` 到 `root@ngx1:/web/deploy/qiuxs-gate-console/`。先同步静态资源，再替换 `index.html`。保留旧指纹文件供已打开的页面读取。前端发布不拉取后端配置、不执行 SQL、不重启网关。
3. **首次切换先保留正在运行的旧网关**。确认静态文件就位后，按[管理域名配置](nginx/gateway_console_huacuinet_cn.inc) 更新 AEC `global-nginx/prod` 的 `servers/gateway_console_huacuinet_cn.inc`，保留原有 TLS、代理头和 `qiuxs_gate_admin` 上游。核对差异、发布、部署、通过 Nginx 校验并 reload。前端流水线本身不改入口配置。
4. 在 [管理端](https://gateway.console.huacuinet.cn/apps) 登录，直接打开并刷新 `/nodes`、`/tokens/deploy`、`/tokens/mcp` 和已选应用的配置页。确认地址和当前页面一致，`/assets/missing.js` 为 404，`/api/state`、`/mcp` 与 `/healthz` 仍由网关响应。验证后再发布移除内嵌页面的 Go 版本，避免切换期间首页 404。

后续只更新前端时，执行前端任务即可。回退时选用包含前端流水线的兼容旧 tag 重新发布。若要恢复最初的整站反代，先恢复包含内嵌页面的网关版本。

## 网关一次性准备

1. 在 AEC 创建 `service` 应用 `qiuxs-gate`，环境 `prod`。本项目只消费一个名为 `.env` 的文件。首次发布前填写管理员密码，由管理员在 AEC 后台发布。数据库需提前创建，账号需相应 DDL、DML 权限。
2. 在 Jenkins 创建 Secret text 凭证 `aec-pull-token-qiuxs-gate`，保存专用的 AEC 配置拉取令牌。不要使用 MCP 令牌。构建机需要 `~/.local/bin/aec-config-pull`、Bash、Git、tar、SSH，Jenkins 全局工具名称为 `go-v1.27.0` 和 `node-v20.19.4`。
3. 配置 Pipeline from SCM，Script Path 为 `Jenkinsfile.prod`，Branch Specifier 为 `refs/tags/${RELEASE_TAG}`，启用 Fetch tags。首次运行前在任务中提供 RELEASE_TAG 参数。仅允许可信发布人员设置构建参数和创建发布 tag，拉取配置的权限取决于该 tag 下的脚本。
4. 目标机使用 Linux amd64、Bash、tar、install、nohup、/proc，允许 Jenkins 通过已核验主机密钥的免交互 SSH 登录。部署账号需能写专用目录并执行 `/mysh/common/functions/firewall.sh`。多节点使用同一数据库和同一份配置。

项目通过 [Codex 配置](../.codex/config.toml) 和 [MCP 配置](../.mcp.json) 注册 `aec-qiuxs-gate`，令牌取自 `QIUXS_GATE_AEC_MCP_TOKEN`。它用于维护 AEC 草稿，和 Jenkins 下载凭据、秋渡自身签发的 MCP 令牌分开使用。

### AEC 文件 .env

```dotenv
# MySQL 连接信息由 AEC 发布时替换
DB_HOST='${aec:db_host}'
DB_PORT='${aec:db_port}'
DB_USER='${aec:db_user}'
DB_PASSWORD='${aec:db_pass}'
DB_NAME=qiuxs_gate

# 代理入口和管理入口（含 MCP）
GATE_PROXY_ADDR=0.0.0.0:8100
GATE_ADMIN_ADDR=0.0.0.0:8101

# 首次发布前填写管理员密码（至少 9 个字符，最多 72 字节），初始化成功后可留空
GATE_ADMIN_PASSWORD=''
```

AEC 在发布时解析 `db_host`、`db_port`、`db_user` 和 `db_pass`，不要直接把含变量引用的草稿用作本地环境文件。生产代理 8100 和管理 8101 都监听全部 IPv4 网卡。仅允许入口访问代理端口，管理端口限制为可信内网或受控入口，对外管理访问使用独立主机名和 TLS。代理、管理端口必须分开。管理员密码首次初始化至少需要 9 个字符，且不超过 72 字节，之后可以从配置中移除，修改该值不会重置已有管理员密码。配置文件通过 `ENV_FILE` 明确指定，由 Go 解析，未提供的键不会从主机继承。建议用单引号保护含特殊字符的值。

### 访问统计（可选）

生产 `serve` 跳过建表。升级前先按 [schema.sql](../internal/gate/schema.sql) 准备 `gate_traffic_hourly` 表，全部节点升级后再配置监控规则，避免旧服务保存应用时丢失规则字段。

在 AEC 的 `.env` 中设置 `GATE_TRAFFIC_REDIS_URL` 和非空的 `GATE_TRAFFIC_PREFIX`。同一部署的所有节点必须使用同一个 Redis 库和前缀，跨部署隔离前缀。URL 为空时关闭统计。规则命中的路径会入库，应避开路径含敏感值的接口。每节点每小时每应用展开上限为 10,000 条，路径最长 1,024 字节，超限新路径计入「未展开」。

每秒上报、每分钟落库，停机限时 3 秒补发。节点只保留本小时和上小时，Redis 保留至该小时结束后 48 小时，MySQL 历史不自动清理。关注统计异常、积压和过期丢弃日志。进程异常退出、Redis 数据丢失、上报或落库故障超过保留期均可能漏计，统计异常不阻断转发和排空。

### 入口流量

[server.sh](../scripts/server.sh) 固定调用 `/mysh/common/functions/firewall.sh nat|unat <代理端口> 172.19.152.90 8090`。部署前确认目标端口固定返回 502，且外层 Nginx 到各网关的连接会经过该 NAT 规则。滚动期间需要至少两个可用网关。单节点重启存在中断。

生产使用 502 摘流时，将入口 location 中的 `proxy_next_upstream off;` 换成以下设置，保留 Host、WebSocket 升级和 SSE 配置。

```nginx
proxy_next_upstream error timeout http_502;
proxy_next_upstream_tries 2;
```

入口也可能重试业务返回的 502，请核对两层重试的总次数。不要随意启用非幂等请求重试。既有长连接无法迁移到另一节点。发布前用实际入口核验摘流期间请求落在其他节点，恢复后再检查新节点参与转发。这里不修改或发布线上 Nginx 配置。

## 网关发布参数

| 参数 | 值 |
| --- | --- |
| RELEASE_TAG | 必填，格式 `vX.Y.Z-YYYYMMDD`，例如 `v0.0.1-20261229`。仅为示例，流水线不创建 tag |
| PREFLIGHT_ONLY | 勾选时只执行目标机预检、配置下载和构建，不执行 SQL、摘流或安装 |
| AEC_VERSION | 默认 `latest`，也可指定已发布版本如 `v3` |
| DEPLOY_HOST | 默认 `root@gatewayweb1,root@gatewayweb2`，仅由 Jenkins 按顺序访问 |
| DEPLOY_PATH | 各机相同的专用绝对目录，默认 `/web/deploy/qiuxs_gateway` |

1. 清空 Jenkins 专用工作区后重新检出并核对 HEAD 与 tag。由 Jenkins 检查两台机器的架构、部署目录和摘流脚本。使用 `aec-config-pull` 从 `https://aec.qiuxs.cn` 下载一次，锁定本次版本。失败不回退缓存。Jenkins 完成后清理私有临时目录。
2. 交叉编译 Linux amd64 网关，写入 tag 版本。流水线仍使用 Node.js 解析 AEC 下载结果。
3. 仅在首台主机独立临时目录执行本次 tag 对应的 SQL。例如首版执行 [v0.0.1.sql](../sqls/release/v0.0.1.sql)。没有对应文件时明确跳过，不补跑其他版本。新空库需先执行首装版本。SQL 失败时不替换任何正式文件，不重启进程，已执行的 DDL 可能生效。
4. 串行分发。已运行的旧实例先按原配置摘流，发送 SIGTERM 等待存量请求和长连接结束。120 秒超时则停止发布并保持摘流，不强杀。确认旧进程退出后安装本版二进制和权限为 600 的 `.env`，在新代理端口确保摘流后执行 `qiuxs-gate serve`，该模式跳过自动建表。管理端 `GET /healthz` 的版本与 tag 一致后才恢复流量。任一主机失败均中止，不推下一台。
5. 目标机通过 `scripts/server.sh status` 检查，日志位于 `logs/server.log`。失败时先核实进程、长连接和摘流状态，再重跑或使用兼容的旧 tag 和固定 AEC 版本回退。流水线不回滚数据库。

## 后续 SQL

每版仅执行 `sqls/release/vX.Y.Z.sql`。所有语句须可重复执行且兼容旧服务。要求 MySQL 会话开启自动提交，整份预检后按顺序执行，不建立迁移历史表。支持 `CREATE TABLE IF NOT EXISTS`、单操作 ADD/MODIFY、命名索引及普通 INSERT/UPDATE/DELETE。仅新增列 1060 和新增索引 1061 允许跳过。不要使用多操作 ALTER、跨库限定名、切库、存储过程、执行式注释或非幂等数据修改。预检只检查受支持的脚本结构，不替代 MySQL 语法和数据校验。不要修改已发布版本的文件。

```sh
# 在仓库根目录离线预检，不加载 AEC，不连接数据库
./qiuxs-gate execute-sql --check --file sqls/release/v0.0.1.sql
bash scripts/test-pipeline.sh
bash scripts/test-server.sh
```
