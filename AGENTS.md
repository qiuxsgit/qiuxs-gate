# Repository Guidelines

## 仓库结构与开发入口

`qiuxs-gate` 后端入口为 `main.go`，业务代码在 `internal/gate/`，React 管理端在 `web/`。前后端独立构建。配置本地 MySQL 和管理员密码后执行 `go run .`，另开终端运行 `cd web && npm ci && npm run dev`。详见[运行与验证](README.md)。以下约定提炼自微信服务商仓库 `wx-component-pro-workspace`。首次引入模块时，补充实际目录、启动命令和验证步骤。

动手前运行 `git status --short --branch`。默认沿用当前分支和工作树，新建分支或工作树前须取得用户同意。定位代码时先查 `docs/code-map/README.md`，地图尚未建立或未覆盖时再搜索源码。

遇到影响方案选择的疑点，先用现有资料和获准的只读方式核实。仍有疑问时，向用户说明已知事实、缺失信息和受影响的决定。等待明确答复期间，继续不依赖该决定的工作。

## 编码与接口约定

只实现当前需求，避免重复兜底、提前分层和过度抽象。对外接口保持向后兼容，优先增加可选字段，保留已有字段含义、路径和错误码。密钥、令牌和本地 `.env` 不进 Git，日志中隐藏敏感值。

按实际采用的技术栈参考以下约定。

- **Go** 用 `gofmt` 格式化，包名小写。按业务域组织 `internal/<domain>/`，将 HTTP 收发、业务逻辑和数据访问分别放在 `handler.go`、`service.go` 和 `repository.go`。I/O 函数首参用 `context.Context`。
- **React / TypeScript** 用两空格缩进，组件用 `PascalCase.tsx`，普通模块用 `camelCase.ts`。请求集中在 `src/lib/api.ts`，`BIGINT` 标识符按字符串传递。

## 构建与测试

修改文档后核对相对链接，运行 `git diff --check` 检查空白错误。引入代码后，在对应模块运行已配置的检查。

- Go 测试与源码同目录，命名为 `*_test.go`。用表驱动测试覆盖成功与失败分支，用测试替身模拟外部服务。运行 `gofmt -l .`（应无输出）、`go vet ./...`、`golangci-lint run` 和 `go test ./...`。
- 前端用 Vitest，测试命名为 `*.test.ts` 或 `*.test.tsx`。模拟网络请求，断言用户可见结果。若已配置 npm 脚本，用 `npm run dev` 启动，依次运行 `npm run typecheck`、`npm run lint`、`npm run test` 和 `npm run build`。

## 自定义开发技能

满足下列条件时，读取并执行对应技能。技能正文统一维护在 `.agents/skills/`，`.claude/skills/` 通过相对软链接复用。

| 触发时机 | 技能 |
| --- | --- |
| 新增或调整接口、模块、数据表后同步代码地图 | [code-map-update](.agents/skills/code-map-update/SKILL.md) |
| 收到纠正或任务收尾时复盘，按用户要求更新规则 | [harness-update](.agents/skills/harness-update/SKILL.md) |
| 用户要求按功能、模块或全部变更提交 | [commit-code](.agents/skills/commit-code/SKILL.md) |
| 用户明确要求将开发期 DDL 归档为版本脚本 | [sql-archive](.agents/skills/sql-archive/SKILL.md) |

## 提交与合并请求

本仓库尚无提交历史，沿用服务商的 Conventional Commits 格式，如 `docs(rules): 补充技能入口`。一次提交只做一件事，按路径暂存，保留他人的并行改动。PR 写明目的、关联 Issue、验证命令和结果。界面变更可附截图。
