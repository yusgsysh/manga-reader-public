# 瘦身评估报告（2026-12-04）

本报告对应目标 ②「删掉一半代码，同时保留所有功能」。结论先说：
**在不删除生成代码、测试和功能的前提下，删掉一半在算术上不成立；可安全删除的比例约为 1%–3%。**
下面是可复现的证据，以及已经实际完成的清理。

## 1. 代码构成

| 类别 | 行数 | 说明 |
|---|---:|---|
| 后端 Go 总计 | 83,235 | `backend/**/*.go` |
| Ent 生成代码 | 36,077 | `backend/internal/ent/**`，由 schema 生成 |
| 测试代码 | 21,565 | `*_test.go` |
| 手写产品代码 | ≈18,700 | 总行数 − 生成 − 测试 |
| 前端 TS/TSX | 18,089 | `frontend/src/**/*.{ts,tsx}` |

「一半」= 41,618 行。即使把手写产品代码 **全部删光**，仍剩
36,077 + 21,565 = **57,642 行**，仍高于一半。要达标只能删除生成代码或测试，
这分别意味着放弃 ORM 和放弃验证，与「保留所有功能」矛盾。

## 2. 静态瘦身证据

| 检查 | 命令 | 结果 |
|---|---|---|
| 重复代码 | `dupl -t 100` / `-t 60`（排除 ent、测试） | **0 个克隆组** |
| 死代码 | `deadcode ./...` | 5 个符号，全部是测试辅助（`ident.MustParse`、`membudget.Reserved`、`metrics.ResetForTest`、`usercookie.Service.Preferences/SavePreferences`） |
| 后端静态分析 | `staticcheck ./...` | 无告警 |
| 前端未使用文件/导出 | `bunx knip --reporter compact` | 见下 |

`deadcode` 的 5 个符号都被测试引用，删除它们只会让测试无法编译，不属于产品瘦身。

## 3. 前端 Knip 结果与已执行清理

Knip 报告的可安全处理项：

- 未使用文件：`e2e/mock-server.mjs`、`e2e/perf-frames.mjs`（开发脚本）；
  `public/db.text.js` 是运行时按 URL 加载的误报。
- 未使用导出：`beginPasskeyLogin`、`finishPasskeyLogin`（仅在 `passkey.ts` 内部使用）、
  `pageIndexSrcResolver`（仅在 `reader.ts` 内部使用）。
- 未使用类型再导出：`TagPreference`、`TagSyncConflict`、`TagSyncResult`
  （真实定义在 `src/api/tagSettings.ts`）。

已执行（`git diff` 可查）：

1. 去掉 `beginPasskeyLogin` / `finishPasskeyLogin` 的 `export`，改为模块私有。
2. 去掉 `pageIndexSrcResolver` 的 `export`。
3. 删除 `useTagPreferences.ts` 中三个未使用的类型再导出与对应 import。

结果：`bun run lint` 无告警，`bun run test` **203 passed / 29 files**。
改动净减少约 12 行——这就是「安全瘦身」的真实量级。

## 4. 为什么不能靠重构大幅减小

- **生成代码占 43%**：Ent 的 36k 行是 schema 的机械展开。删掉它就要手写查询层，
  代码量通常不会更少，还会失去类型安全与迁移能力。
- **测试占 26%**：删测试能让数字好看，但直接违背「保留所有功能」的质量前提。
- **手写代码没有明显重复**：`dupl` 在 60 token 阈值下仍是 0 克隆组，
  说明继续压缩主要靠“删功能”，而不是“去重复”。
- **前端组件已按路由拆分**：`ReaderPage`、`SettingsPage` 都是独立 chunk，
  主包 441 kB（gzip 139 kB）主要来自 React、Router、Query 等运行时依赖，
  继续压缩需要换框架或删功能。

## 5. 可接受的瘦身目标

| 目标 | 手段 | 预期 |
|---|---|---|
| −1%～3% | 未使用导出、死分支、重复的小工具函数 | 已完成的清理 |
| −5% | 合并重复 handler 模板、统一错误响应构造 | 需要较大重构，收益有限 |
| −10% | 用通用 CRUD 层替换部分手写 handler | 会降低可读性，需谨慎 |
| −50% | 删除 Ent、测试或功能 | **不可接受** |

建议把「代码量」换成更可执行的质量指标：圈复杂度、单文件行数、测试覆盖率、
P95 延迟与二进制大小。当前最大的单文件是生成代码 `mutation.go`（10,428 行），
不应作为瘦身目标。

## 6. 复现

```bash
cd backend
go run github.com/mibk/dupl@latest -t 60 -files $(find internal -name '*.go' ! -path 'internal/ent/*' ! -name '*_test.go')
go run golang.org/x/tools/cmd/deadcode@latest ./...

cd ../frontend
bunx knip --reporter compact
bun run lint && bun run test
```
