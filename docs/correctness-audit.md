# 正确性与边界条件审计（2026-12-04）

本报告对应目标 ③「找出所有潜在的边界条件和逻辑漏洞」。审计以**可复现证据**为准：
静态分析、竞态检测、乱序测试、逐面人工阅读，以及为确认缺陷而先写的失败测试。

## 1. 方法与结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 静态分析 | `go run honnef.co/go/tools/cmd/staticcheck@latest ./...` | 无输出（通过） |
| Vet | `go vet ./...` | 无输出（通过） |
| 数据竞争 | `go test -race ./... -count=1` | **697 passed / 45 packages** |
| 顺序无关 | `go test -shuffle=on -count=2 ./...` | **1354 passed / 45 packages** |
| 死代码 | `go run golang.org/x/tools/cmd/deadcode@latest ./...` | 仅 5 个符号，全部是测试辅助函数，非产品死代码 |
| 重复代码 | `dupl -t 60/100`（排除 ent 与测试） | **0 个克隆组** |
| 全量测试 | `go test ./... -count=1` | **697 passed / 45 packages** |

## 2. 已确认并修复的缺陷

### 2.1 Prefill 缓存写失败时进度不增加

- 位置：`backend/internal/handler/prefill_manager.go` `processPages` 的失败分支。
- 现象：页面已经从上游取回，但写入对象存储失败时，只增加 `failed`，没有增加 `done`。
  `GET /api/prefill/:id` 的 `progress.done` 因此长期小于 `total`，任务看起来永远差几页。
- 修复：该分支同时 `run.done++` 与 `run.failed++`。
- 回归测试：`TestPrefillCacheStoreFailureCountsProgress`
  （`backend/internal/handler/prefill_test.go`），断言 `done == failed == total`。
  测试注入 `mockImageCache.putErr`，日志出现两次
  `ERROR cached-image store failed ... error="object store down"`，证明失败路径确实被执行。

### 2.2 无存储配置时，崩溃遗留的 running 任务永久卡住

- 位置：`recoverPending`。
- 现象：进程重启时若 `Cache` 与 `Archive` 都未配置，函数直接返回，数据库中
  `status=running` 的任务既不会被重跑，也不会被标为失败，用户永远看到“进行中”。
- 修复：仍然把 `running` 重新入队；`runJob` 已有的无存储分支会将其标记为
  `failed` 并写入 `no storage configured`。
- 回归测试：`TestPrefillRecoverQueuesJobsWithoutStorage`，断言 recover 后为 `queued`，
  被 worker 领取后变为 `failed` 且错误信息包含 storage。

### 2.3 TOTP 验证码可在 skew 窗口内重放

- 位置：`handleTOTPVerify` / `consumeTOTPStep`。
- 现象：`totpSkew = 1` 允许使用当前步前后各一步的验证码，但成功验证后没有记录
  已经用过的步，同一个 6 位码在约 90 秒内可以重复登录。
- 修复：新增 `users.totp_last_step`，验证时先算出匹配的 RFC 6238 step，
  再用条件更新 `WHERE totp_last_step < step` 原子推进。相同或更旧的 step 不会成功，
  数据库层的比较保证多实例并发下也只有一个请求获胜。
- 回归测试：`TestTOTPCodeCannotBeReplayed`（首次 200、立即重放 401、下一步验证码 200）。
- 迁移：Ent 自动迁移在启动时添加该列，默认 0；无需手工 SQL。

### 2.4 恢复码可跨实例双花

- 位置：`consumeRecoveryCode`。
- 现象：原实现用进程内 `totpMu` 串行化“读—匹配—写”，多实例部署时两个副本
  可以同时读到同一个恢复码并各自删除它。
- 修复：新增 `users.recovery_codes_version`，消费改为乐观锁 CAS：
  `UPDATE ... WHERE id=? AND recovery_codes_version=?`，同时 `+1` 版本号。
  竞争失败方重读后会发现恢复码已被删除。启用、重新生成、禁用恢复码的写入也都会
  递增版本号，避免旧读覆盖新列表。
- 回归测试：`TestRecoveryCodeSingleUseAcrossInstances`——两个 `Service` 连接同一个
  SQLite 文件，并发兑换同一恢复码，断言**恰好一次**成功、剩余数量为 9。
- 迁移：Ent 自动迁移添加 `recovery_codes_version`，默认 0。

### 2.5 画廊缓存并发首次写入的唯一键冲突

- 位置：`internal/gallerycache/gallerycache.go` `upsertMeta`。
- 现象：两个实例同时首次写同一个 `(gallery_id, token)` 时都走 INSERT，失败方返回
  `UNIQUE constraint failed`，调用方只能记日志降级。
- 修复：`upsertMeta` 捕获 `ent.IsConstraintError` 后重试一次；此时行已存在，
  自动走 UPDATE 分支，保留“非空字段覆盖、空字段保留”的语义。
- 回归测试：`TestUpsertMetaConcurrentCreate`——4 个连接、8 个 goroutine 同时写同一
  ref，断言全部成功且只落一行。移除重试后该测试稳定复现唯一键错误。

## 3. 已排查并确认安全的表面

### 3.1 认证与路由

- `internal/auth/service.go` `Middleware` 默认拒绝：除 `publicAPIs` 外，所有 `/api/*`
  必须携带有效 JWT；未知路由（`FullPath()==""`）直接落到 404，不会执行 handler。
- `publicAPIs` 仅含登录、注册、状态、Passkey 登录、TOTP 验证、`/api/sync/push`
  与 `/api/sync/events`（同步 Key 鉴权）。
- 注册仅在用户表为空时可用，且受 `allowLogin(c.ClientIP())` 与 16 KiB 请求体上限约束。
- `/api/admin/*` 在每个 handler 内调用 `requireAdmin`；`/api/sync/config|status|resync`
  与 `/api/dev/*` 由 `adminOnlyMiddleware` 统一保护。
- `main.go` 已调用 `SetTrustedProxies(splitCSV(os.Getenv("MANGA_READER_TRUSTED_PROXIES")))`，
  默认不信任 `X-Forwarded-For`，`ClientIP()` 限流不可被伪造头绕过。

### 3.2 CSRF / CORS / 静态资源

- `csrfGuard`：非幂等方法若带 `Origin` 必须命中允许列表，否则 403；无 Origin 时
  检查 `Sec-Fetch-Site`；无任何头部的命令行/桌面客户端放行。
- `CORSMiddleware` 只回显允许的 Origin，并带 `Access-Control-Allow-Credentials: true`
  与 `Vary: Origin`。
- `internal/web/static.go` 使用 `path.Clean("/"+...)` 后再 `fs.Stat`，`/api/*` 永不返回
  HTML shell，shell 本身 `no-store`，不存在目录穿越或 API 被 SPA 吞掉的问题。

### 3.3 请求体与整数边界

- 所有 `httpx.BindJSON` 调用点都在读取前设置了 `LimitRequestBody`
  （4 KiB 到 16 MiB 不等，按接口风险分级）。
- 分页：负数页返回 400；`page > maxDBPage`（1,000,000）返回 400，
  `page*25` 不会溢出 `int`。
- 页码索引：`index < 0`、非数字均返回 400；超出已缓存页数时，若列表已验证完整则
  直接 404，不会每次触发全量抓取。
- 裁剪矩形：`x/y` 必须非负，`w/h` 必须 `1..4096`；`ProbeSprite` 在解码前拒绝
  `width*height > 16,000,000` 的 sprite，避免超大图内存放大。

### 3.4 上游与图片

- `internal/exhentai/client.go` 对上游 URL 做允许列表校验，重定向后再次校验；
  连接池 `MaxConnsPerHost=20`，`ResponseHeaderTimeout=30s`。
- 图片代理用 `safeImageContentType` 同时校验响应头与魔数，拒绝把 HTML 当图片缓存，
  从根上避免存储型 XSS。
- `ProxyImage` 使用 `io.LimitReader(resp.Body, MaxImageBytes+1)` 限制单图大小。
- ZIP：条目名由 `%03d + 白名单扩展名` 生成，不含用户可控路径，不存在 Zip Slip；
  单页失败写入 `_missing.txt`，不会静默丢失。

### 3.5 同步与解析器

- `internal/sync/apply.go` 的 LWW 比较、墓碑（tombstone）保护、非法行跳过逻辑完整；
  非法行不会卡住整个复制流。
- `internal/exhentai` 中所有 `matches[n]` 解引用前都有长度检查，未发现可触发 panic
  的解析路径。

## 4. 剩余风险

截至本轮，审计中确认的缺陷均已修复并有回归测试覆盖：prefill 进度与恢复、
TOTP 重放、恢复码跨实例双花、画廊缓存并发首次写入。

仍建议持续关注的运维级风险（非代码缺陷）：

- 反向代理必须正确设置 `MANGA_READER_TRUSTED_PROXIES`，否则 `ClientIP()` 限流
  会退化；代码已默认不信任 `X-Forwarded-For`。
- 多实例部署应使用 PostgreSQL；SQLite 仍是单写者。
- TOTP 验证码的有效窗口由 `totpSkew = 1` 决定，时钟同步（NTP）仍是前提。

## 5. 复现

```bash
cd backend
go test ./... -count=1
go test -race ./... -count=1
go test -shuffle=on -count=2 ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go test ./internal/handler -run 'TestPrefill(CacheStoreFailureCountsProgress|RecoverQueuesJobsWithoutStorage)' -v
go test ./internal/auth -run 'Test(TOTPCodeCannotBeReplayed|RecoveryCodeSingleUseAcrossInstances)' -v
```
