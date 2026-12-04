# 性能基线报告（2026-12-04）

本报告是「度量与基准」阶段的可复现产物。**只测量，不改业务逻辑。**
所有数字都来自本机，目的是建立回归基线、定位真实热点，并为后续优化提供验收依据。

- 代码版本：`492b922` + 本轮工作区改动（性能优化、修复、基准与文档，未提交）
- 机器：Intel Core i7-10875H（8C/16T），Linux
- Go 1.27.4 / Bun 1.4.5
- 测量方式：`go test -bench`、`-cpuprofile` / `-memprofile`、`vitest`、`vite build`、`go build`

## TL;DR

1. **构建与测试全绿**：`go build`、`go vet`、697 个 Go 测试、203 个前端测试全部通过。
2. **最大的性能热点是 WebP 编解码**，不是数据库：4MP sprite 解码 ~80 ms，单张 200×200 缩略图裁剪 + 编码 ~3.5 ms，且 78% 的堆分配来自 WebP 运行时的内存增长。
3. **最大的数据库热点是 `GetMany` 的 SQL 形状**：100 个 ref 的 `OR(AND(...) × 100)` 查询 1.5 ms，其中 22.8% CPU 花在 SQLite 的 SQL 解析器 `_yy_reduce` 上。已改为按 `gallery_id IN (...)` 单列索引查询、在内存中按 token 精确过滤，实测 **1.74×**（100 refs）/ **2.14×**（20 refs），分配减少约 45%。
4. **「全局 100×」不成立，但单点有真实空间**：并发解码共享实测 ~19×；新增的已解码 sprite 缓存把**顺序** crop-cache miss 的 100 格从 ~8.2 s 降到 ~0.39 s（~21×）；`GetMany` 实测 1.74×。全局优化目标应设为 P95 延迟，而不是倍数口号。
5. **画廊 pages 冷加载有 3.25× 的并行收益**：50 个缩略图分页、每请求 2 ms 的合成基准从 122.0 ms 降到 37.5 ms，发射顺序不变。
6. **列表冷加载有 8.1× 的数据库收益**：10,000 行 bookshelf 的 `page=0` handler 基准从 17.24 ms 降到 2.13 ms，办法是补 `(user_id, updated_at)` 复合索引，避免对用户全部行做临时排序；`recently-read` 同步受益。
7. **画廊详情冷解析有 2.05× 的收益**：单遍 tokenizer 把 200 个 tag 的详情页从 584 µs 降到 285 µs，分配 −57%（5,610 → 2,425 allocs）、内存 −66%。
8. **画廊详情暖路径有 3.7× 的端到端收益**：新增 10 s 结果缓存后，handler 从 41.3 µs 降到 11.1 µs（仅 tokenizer 181 µs → 0.30 µs）。

## 1. 构建与质量门禁

### 后端

| 项目 | 结果 |
|---|---|
| `go build -trimpath ./` | 31.5 s（首次/冷缓存附近） |
| 二进制大小 | **69.5 MB** |
| `go vet ./...` | 无告警 |
| `go test ./... -count=1` | **697 passed / 45 packages**，13.9 s |

### 前端

| 项目 | 结果 |
|---|---|
| `bun install --frozen-lockfile` | 188 packages，< 1 s（缓存命中） |
| `bun run lint`（oxlint） | 0.17 s，无输出（通过） |
| `bun run test`（vitest） | **203 passed / 29 files**，8.75 s |
| `bun run build` | 6.76 s |
| `dist/` 总大小 | 3.5 MB |
| 主包 `index-*.js` | 441.30 kB / gzip 139.48 kB |
| 最大页面 chunk `ReaderPage` | 192.78 kB / gzip 45.51 kB |
| 最大资源 `db.text.js` | 1.75 MB（标签翻译库，按需加载） |

## 2. 微基准

新增文件（仅测试代码，不进入生产二进制）：

- [`backend/internal/imageproc/crop_bench_test.go`](../backend/internal/imageproc/crop_bench_test.go)
- [`backend/internal/gallerycache/gallerycache_bench_test.go`](../backend/internal/gallerycache/gallerycache_bench_test.go)

### 2.1 图片处理（2000×2000 sprite，100 个 200×200 单元）

| Benchmark | ns/op | 内存/op | allocs/op |
|---|---:|---:|---:|
| `ProbeSprite`（只读头） | 19,431 | 143.6 KB | 235 |
| `DecodeSprite`（整张解码） | **80,577,107** | 46.9 MB | 492 |
| `CropDecoded`（共享已解码图，裁 1 格） | **3,481,085** | 1.95 MB | 241 |
| `DecodeAndCropPerCell`（每格重新解码） | **81,971,336** | 48.8 MB | 733 |

**推导**：处理 100 格时，共享解码 = 80.6 ms + 100 × 3.48 ms ≈ **429 ms**；
每格重新解码 = 100 × 82.0 ms ≈ **8.2 s**。现有「解码一次、并发裁剪」的设计实测避免约 **19×** 的重复工作。

### 2.2 Gallery 缓存（内存 SQLite，1000 行，单连接）

| Benchmark | ns/op | 内存/op | allocs/op |
|---|---:|---:|---:|
| `Get`（单行） | 78,961 | 14.6 KB | 326 |
| `GetMany20` | 490,072 | 91.0 KB | 1,909 |
| `GetMany100` | **1,504,431** | 415.8 KB | 8,405 |
| `UpsertMeta`（写一行） | 205,196 | 31.3 KB | 664 |

单行点查 79 µs 对 SQLite 来说偏高；`GetMany` 的边际成本约 15 µs/ref。

### 2.3 优化验证：`GetMany` 查询形状

`GetMany` 原先为每个 ref 生成 `(gallery_id = ? AND token = ?)`，再用 `OR` 串起来：

```sql
WHERE (gallery_id = ? AND token = ?) OR (gallery_id = ? AND token = ?) OR ...
```

100 个 ref 会产生约 100 组谓词，SQL 文本随 ref 数线性增长，SQLite 每次执行都要重新解析（profile 中 `_yy_reduce` 占 22.8% cum）。

优化后：先按 `gallery_id IN (?, ?, ...)` 走复合主键的前缀索引，再在 Go 中按 token 精确过滤（一个 gallery id 通常只有一个 token，额外行可忽略）。同时去重 gallery id、保留重复 ref 的语义：

```sql
WHERE "gallery_id" IN (?, ?, ...)
```

| Benchmark | 优化前 ns/op | 优化后 ns/op | 提升 | 优化后内存/op | 优化后 allocs/op |
|---|---:|---:|---:|---:|---:|
| `GetMany20` | 490,072 | **229,054** | **2.14×** | 55.7 KB | 1,129 |
| `GetMany100` | 1,504,431 | **865,924** | **1.74×** | 227.6 KB | 4,497 |

正确性由新增的 [`gallerycache_test.go`](../backend/internal/gallerycache/gallerycache_test.go) 覆盖：重复 ref、同一 gallery 的多个 token、无关行、空输入、全部未命中。

### 2.4 既有基准（回归参考）

| Benchmark | ns/op | 内存/op |
|---|---:|---:|
| `ParseStars` | 1,092 | 113 B |
| `BuildCategoryFilter` | 251 | 40 B |
| `MapCategory` | 40.8 | 16 B |
| `ConvertMetadataToGallery` | 360.6 | 352 B |

### 2.5 已解码 sprite 进程内缓存（新增）

**问题**：crop 结果缓存在 MinIO，命中时完全不用解码；但连续出现的 crop-cache miss
（首次打开画廊、缓存被淘汰、缓存未启用）会让每个 cell 各自走一次 80 ms 的 sprite 解码。
此前的 `singleflight` 只合并**并发**解码，无法覆盖前后到达的顺序请求。

**实现**：`backend/internal/handler/decoded_sprite_cache.go`

- 键：sprite URL；TTL 30 s；最多 4 个条目；总权重上限
  `min(32 MiB, membudget.Limit()/4)`。
- LRU 淘汰；每个缓存条目 `Retain` 自己的 `membudget.Lease`，淘汰/过期时 `Release`，
  因此缓存占用的内存始终计入图片预算，且最多占预算的 1/4。
- `cropSprite` 先查缓存；未命中才进入 `singleflight` 解码，解码完成后插入缓存。
  缓存命中路径不再读取/解码 sprite 字节（测试用非法 WebP 字节验证）。

**测量**：`BenchmarkCropSpriteCached`（200×200，命中路径）

```text
BenchmarkCropSpriteCached-16   728   3057913 ns/op   1798135 B/op   239 allocs/op
```

即缓存命中约 **3.06 ms/cell**，而一次 sprite 解码约 **80.6 ms**。
100 个 cell 顺序访问：`80.6 + 100×3.06 ≈ 386 ms`，对比每 cell 解码
`100×81.97 ≈ 8.20 s`，约 **21×**。这不是 100×，但把“顺序访问放大解码次数”
这一真实退化路径消除了。

回归测试覆盖命中、LRU、TTL 过期、权重淘汰，以及“缓存命中时不触碰 sprite 字节”。

### 2.6 Bookshelf 列表冷加载：复合索引（新增）

`GET /api/bookshelf?page=0` 在 10,000 行数据上的 **handler 级**基准（路由 + JSON +
Count + 列表查询 + `GetMany` 元数据），内存 SQLite：

| 版本 | ns/op | 内存/op | allocs/op |
|---|---:|---:|---:|
| 只有 `(user_id, gallery_id, token)` 唯一索引 | 17,243,536 | 76.1 KB | 1,210 |
| 增加 `(user_id, updated_at)` | **2,132,316** | 75.8 KB | 1,210 |

**8.1×**，内存不变。原因：列表按 `updated_at DESC` 排序，原索引只能过滤 user，
需要对用户全部行做临时排序；新索引同时满足过滤与排序，`OFFSET 0` 直接取前 25 行。
`reading_progress` 的 `/api/recently-read` 使用同样的查询形状，也加了相同索引。

基准：`BenchmarkBookshelfListColdPage`，已纳入 `scripts/bench_guard.sh`
（阈值 8 ms，约为优化后的 3.7 倍）。

### 2.7 画廊 pages 冷加载：并行分页（新增）

`StreamGalleryPages` 原来按 `?p=1,2,3…` **串行**抓取缩略图分页：2000 张图、每页 40 张
就是 50 次串行上游请求，冷加载延迟随页数线性增长。

现在按窗口并行抓取、按页序发射：

- 窗口大小 4（`galleryPagesFetchConcurrency`），仍受同一个 walk 预算与 ctx 约束。
- 先并发抓取，再按 `p` 升序 `emit`，订阅者看到的列表顺序不变。
- 估算窗口时可能多抓一页越过末尾；发射在 `received == total` 时停止，多余结果丢弃。

合成基准（50 个缩略图分页，每次上游请求固定 2 ms 延迟）：

| 版本 | ns/op | 相对 |
|---|---:|---:|
| 串行 | 122,009,501 | 1.00× |
| 4 路并行 | **37,509,871** | **3.25×** |

另有回归测试：

- `TestStreamGalleryPagesPreservesOrder`：人为让第 1 页比第 2 页更晚返回，断言 200 个
  URL 仍严格按页序发射。
- `TestStreamGalleryPagesFetchesInParallel`：统计最大并发请求数，断言 ≥ 2，防止退回串行。

### 2.8 画廊详情解析：单遍 tokenizer（新增）

`ScrapeGalleryDetails` 不再构建 DOM，而是用 `golang.org/x/net/html.Tokenizer`
逐标签/文本扫描，并用元素栈 + 深度计数器直接填充字段。基准使用 200 个 tag 的合成页面
（7 行元数据、评分/种子计数、tag 列表），含一次 loopback HTTP 请求：

| 版本 | ns/op | 内存/op | allocs/op |
|---|---:|---:|---:|
| 原实现（goquery + cascadia） | 584,191 | 230.1 KB | 5,610 |
| 中间版（减少 selector 遍历） | 467,000 | 151.4 KB | 3,558 |
| **单遍 tokenizer** | **285,000** | **79.0 KB** | **2,425** |

相对原实现 **2.05×**，内存 **−66%**，分配次数 **−57%**；相对中间版再快 **1.64×**。

实现要点：

1. 不再调用 `html.Parse` 建节点树，也不编译/匹配 CSS selector。
2. 元素栈记录 `tag + id`，按作用域捕获 `#gn`、`#gj`、`#gdc > div`、`#gdn > a`、
   `#gdd ... td.gdt2`、`#rating_*`、`#taglist` 的文本。
3. 语言单元格同时记录“完整文本”和“去掉 `<span>` 的文本”，从 span 缓冲区取出翻译标记。
4. tag 列表按 `tr → td[1] → td[2] → a` 的状态机收集 namespace 与 tag 名，不再为每个
   tag 创建 selection。
5. 解析过程中同时做内容分类：无正文 → `ErrSadPanda`，正文含 IP 封禁提示 → `ErrIPBanned`；
   sad panda 的 igneous 重试逻辑保持不变。
6. 去掉 `io.ReadAll` 整页缓冲，直接从响应流读入上限内的字节后单遍扫描。

回归测试 `TestScrapeGalleryDetailsFields` 覆盖身份、封面、标题、分类、上传者、
日期、父画廊、语言/翻译、大小/页数/收藏、评分、种子数和 tag 列表；
`TestParseGalleryDetailClassifiesAuthPages`、`TestParseGalleryDetailMissingFieldsDoesNotPanic`
覆盖认证页分类与缺字段边界。
基准 `BenchmarkScrapeGalleryDetails` 已纳入 `scripts/bench_guard.sh`（阈值 1.5 ms）。

### 2.9 画廊详情短 TTL 结果缓存（暖路径，新增）

`fetchCache` 原本只缓存解析后的 DOM；重复打开同一画廊时仍要重新跑一遍 selector。
现在 `ScrapeGalleryDetails` 通过同一个 `fetchOnce` 缓存 `model.GalleryDetail`：

- key：`<client>|DETAIL|<galleryURL>`，按用户 HTTP client 隔离。
- TTL：沿用 `fetchCacheTTL`（10 s），条目上限共用 128，避免无界内存。
- 只缓存成功结果；失败仍走原错误路径。
- 冷路径不变：首次请求仍需抓取 + 解析。

| 基准 | 优化前 | 优化后 | 提升 |
|---|---:|---:|---:|
| `ParseGalleryDetail`（仅 tokenizer） | 181 µs, 2,318 allocs | — | — |
| `ScrapeGalleryDetailsWarm`（结果缓存命中） | — | **0.30 µs, 2 allocs** | **~600×**（解析层） |
| `GalleryDetailsEndpoint`（handler + JSON，mock 上游） | 41.3 µs, 175 allocs | **11.1 µs, 68 allocs** | **3.7×**（端到端暖路径） |

暖路径的端到端收益受 JSON 编码下限约束（~10 µs）；画廊 tag 越多，selector 节省越大。
回归测试 `TestScrapeGalleryDetailsCachesResult` 断言同一 URL 两次调用只触发一次上游请求。
基准 `BenchmarkGalleryDetailsEndpoint` 已纳入 `scripts/bench_guard.sh`（阈值 50 µs）。

代价：详情最多陈旧 10 s；对评分/收藏数这类缓慢变化的字段可接受。冷路径已由
tokenizer 进一步降到 285 µs（相对原实现 2.05×），但 tokenizer 仍需逐 token 扫描，
不会接近“100×”。

## 3. Profile 证据

### `CropDecoded` CPU（7.47 s 采样）

| 位置 | flat% | 说明 |
|---|---:|---|
| `webp.(*module).fn264/254/273/243/260/259…` | ~40% | libwebp 的 WASM 编解码内核 |
| `image/color.NYCbCrA.RGBA` + `image.(*NYCbCrA).NYCbCrAAt` | ~9% | `draw.Draw` 读取源像素 |
| `imageproc.opaqueBounds` | 2.95% | 透明边裁剪扫描 |
| `runtime.memmove` | 2.81% | 像素拷贝 |

### `CropDecoded` 分配（3.43 GB 采样）

| 位置 | alloc_space% |
|---|---:|
| `webp.memory_grow` | **78.31%** |
| `image.NewNRGBA` | 14.88% |
| `webp.newModuleRaw` | 6.54% |

> WebP 编码是绝对主导项；`opaqueBounds` 和 `draw` 都不是优化重点。

### `GetMany100` CPU（7.47 s 采样）

| 位置 | flat% / cum% |
|---|---|
| `modernc.org/sqlite/lib._yy_reduce` | 1.61% flat / **22.76% cum** |
| `_sqlite3VdbeExec` | 2.28% / 6.56% |
| `modernc.org/libc.Xpthread_mutex_lock` | 4.15% / 5.22% |
| `database/sql.convertAssignRows` | 1.61% / 3.88% |

> `_yy_reduce` 是 SQLite 的语法分析器。100 组 `OR(AND(gallery_id=?, token=?))` 生成了超长 SQL，每次执行都要重新解析。

## 4. 热点排序与优化空间

按「收益 / 风险」排序，**下一阶段建议从 1 和 2 开始**。

### ① 缩略图结果缓存（收益最大，风险最低）

同一 sprite 的同一格在网格滚动、刷新、多用户访问时会反复裁剪 + 编码。当前 `page_thumbnail` 路径已有 MinIO 缓存时，这一层应优先确认命中率；未命中时才付 3.5 ms。
**验收**：同一 `(gallery, page)` 第二次请求 P95 < 20 ms，且 CPU 不再进入 WebP encode。

### ② `GetMany` SQL 形状（已完成，实测 1.74×）

原实现是 N 组 `AND` 再 `OR`，SQL 文本随 N 线性膨胀并重复解析。已改为 `gallery_id IN (...)` 走复合主键前缀索引，再在内存中按 token 过滤。
**结果**：`GetMany100` 1.50 ms → **0.87 ms**（1.74×），`GetMany20` 0.49 ms → **0.23 ms**（2.14×），分配减少约 45%。
仍可继续尝试分批或临时表，但 3× 目标未达成，收益递减。

### ③ 单行 `Get` 的固定开销（5–10× 可期）

79 µs/次对点查偏高，主要来自 Ent 的查询构建 + SQL 解析 + `database/sql` 反射扫描。
可评估：预编译语句、`sql.DB` 直查、或对高频 `(gallery_id, token)` 加进程内 LRU。
**注意**：进程内缓存会引入一致性/内存上限问题，必须带 TTL 和容量上限，不能裸加 map。

### ④ WebP 运行时本身

`gen2brain/webp` 的 WASM 内核占 CPU 绝对大头。可评估：

- 复用编码 buffer / 降低 `DefaultCropQuality`（80 → 70，体积与 CPU 双降）；
- 评估 cgo `libwebp` 或系统库绑定（部署复杂度上升）；
- 预生成尺寸固定的缩略图，避免每次从原图裁剪。

**不建议**在没有基准的情况下换库：当前 3.5 ms/格在缓存命中后通常不是瓶颈。

### ⑤ 前端

主包 441 kB（gzip 139 kB）对 React 19 + 路由 + 组件库属正常范围。`db.text.js` 1.75 MB 已是按需加载（见 `App.tsx` 注释）。
可做的低风险项：确认 `ReaderPage` 的 comimi 依赖是否可进一步延迟加载；给 `index` 包设 budget 防止回归。

### ⑥ 二进制 69.5 MB

主要来自 `modernc.org/sqlite`（纯 Go SQLite）、WebP WASM、WebAuthn。对容器镜像可接受；若在意冷启动/镜像体积，可评估 `-ldflags="-s -w"` 与多阶段压缩，但不影响运行时性能。

## 5. 「100×」可行性结论

| 路径 | 现实目标 | 依据 |
|---|---|---|
| 重复裁剪同一缩略图 | 缓存命中后趋近 ∞ | 消除重复计算 |
| 100 格 sprite 处理（并发） | 已实现 ~19× | 实测 429 ms vs 8.2 s |
| 100 格 sprite 处理（顺序） | 已实现 ~21× | 8.2 s → 0.39 s |
| `GetMany` 批量查 | 已完成 1.74× | 实测 1.50 ms → 0.87 ms（100 refs） |
| Bookshelf 列表冷加载 | 已完成 8.1× | 10k 行 17.24 ms → 2.13 ms |
| 画廊 pages 冷加载 | 已完成 3.25× | 50 页合成基准 122.0 ms → 37.5 ms |
| 画廊详情冷解析 | 已完成 2.05× | 200 tags 584 µs → 285 µs |
| 画廊详情暖路径 | 已完成 3.7× | handler 41.3 µs → 11.1 µs |
| 单行 `Get` | 5–10× | 固定开销为主 |
| 整个系统 | **不承诺倍数** | 受网络、上游、图片体积支配 |

因此，正确的目标不是「提升 100 倍」，而是：
**P95 延迟、缓存命中率、每请求 CPU 时间、内存峰值** 四项指标各自设阈值，并用本报告的 benchmark 守住回归。

## 6. 复现命令

```bash
# 后端构建 / 测试
cd backend
go build -trimpath -o /tmp/manga-reader-baseline ./
go vet ./...
go test ./... -count=1

# 新增微基准 / 端到端基准
go test ./internal/imageproc ./internal/gallerycache ./internal/handler ./internal/exhentai \
  -run '^$' -bench . -benchmem -benchtime=2s -count=1

# Profile
go test ./internal/imageproc -run '^$' -bench 'BenchmarkCropDecoded$' \
  -benchtime=5s -cpuprofile=/tmp/crop-cpu.prof -memprofile=/tmp/crop-mem.prof
go tool pprof -top -nodecount=15 /tmp/crop-cpu.prof
go tool pprof -top -alloc_space -nodecount=10 /tmp/crop-mem.prof

go test ./internal/gallerycache -run '^$' -bench 'BenchmarkGetMany100$' \
  -benchtime=5s -cpuprofile=/tmp/db-cpu.prof
go tool pprof -top -nodecount=15 /tmp/db-cpu.prof

# 前端
cd ../frontend
bun install --frozen-lockfile
bun run lint
bun run test
bun run build
du -sh dist
```

## 7. 下一阶段建议

1. **回归护栏已落地**：`backend/scripts/bench_guard.sh` 已接入
   `.github/workflows/ci.yml` 的 Backend Tests job，覆盖
   `GetMany20 / GetMany100 / CropDecoded / CropSpriteCached / BookshelfListColdPage / ScrapeGalleryDetails / GalleryDetailsEndpoint`。阈值为本机基线的 3–5 倍，
   用于捕获数量级退化，不追求压住 benchmark 噪声。
2. **后续优化前先补真实流量 trace**：线上 P50/P95/P99、缓存命中率、上游耗时占比，
   再决定是否值得继续投入 WebP 层或单行 `Get`。
3. **涉及一致性或依赖变更的优化**（如 TOTP 重放防护、跨实例恢复码）必须先写 ADR，
   与性能改动分开评审。
4. 任何优化都必须带「改前/改后」同一台机器、同一 benchmark 的对照数据，否则不合并。

---

**说明**：本报告的图片基准确认了现有「共享解码」设计的价值，但不代表线上真实流量分布。下一阶段应补一组真实请求的 trace（P50/P95/P99、缓存命中率、上游耗时占比），再决定是否值得改 WebP 层。
