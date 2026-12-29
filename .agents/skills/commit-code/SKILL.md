---
name: commit-code
description: 用户明确要求在 qiuxs-gate 提交全部代码、指定模块或某项功能时，筛选变更、验证并生成 Conventional Commits 提交。
---

# 按范围提交

1. 用 `git status --short --branch`、`git diff`、`git diff --cached` 核对分支、未跟踪文件和已有暂存内容。按用户指定的范围检查实际差异，包括配套测试和文档。
2. 按独立目的分组。范围不明或同一文件混有无法分离的改动时，列出有疑问的差异和影响，等用户明确范围。保留无关的工作树和暂存区内容。
3. 按根目录 `AGENTS.md` 运行适用检查。只用明确路径暂存本次文件，避免 `git add .` 和 `git add -A`。检查 `git diff --cached --check` 和实际待提交差异。已有无关暂存内容时，对完整属于本任务的文件可用 `git commit --only -m "<消息>" -- <路径>`。
4. 提交标题采用 `<type>(<scope>): <简述>`。按用途选 `feat`、`fix`、`refactor`、`docs`、`test` 或 `chore`，范围可省略。没有匹配改动时不创建空提交。
5. 用 `git log -1 --oneline` 和 `git status --short` 核实结果，报告提交和剩余改动。仅在用户要求推送时执行推送。
