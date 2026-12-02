# AGENTS.md — 「今天」(Today) 开发规范

本仓库构建单用户个人调度器「今天」。所有参与编码的 Agent 与开发者必须严格遵守以下五项硬规则。

## 1. 唯一事实源（Single Source of Truth）

- **产品规格**：唯一事实源为 `@docs/PRD.md`（v1.2，覆盖数据模型、`serverSeq` 同步、「排不开」公式、出门时间、通知策略与非目标）。
- **MyGo API**：桌面与移动端 UI、窗口、本地存储及系统能力必须以 `@ref/mygo-ui.txt`、`@ref/mygo.txt`、`@ref/mygo-sqlite.txt`、`@ref/mygo-repo/examples/` 及 `@ref/mygo-repo/docs/` 为准。
- **反幻觉红线**：严禁混用 Fyne、Gio、Wails、Ebiten 或 HTML/DOM 写法；严禁编造未在 `@ref/` 文档中出现的类型、方法签名或链式修饰符。

## 2. 架构与依赖方向

采用轻量领域边界与依赖倒置，单向依赖（`app/` → `shared/` ← `server/`），保持高内聚扁平结构：

- `shared/`：**纯 Go 核心域**（仅允许依赖 Go 标准库，严禁引入 `egoist/mygo`、数据库驱动或第三方库）。承载 `Item` / `Occurrence` / `Coord` 模型、模板展开、「排不开」与出门时间计算、LWW 合并及文本解析器。
- `server/`：**Go 同步/代理/提醒计算服务**（依赖 `shared/`）。承载 `POST /sync`、设备令牌鉴权、百度地图代理、飞常准代理、百度网盘 `Range` 流代理、未来提醒清单计算与凭证存储。所有第三方密钥与 Cookie 仅存服务端。
- `app/`：**MyGo 纯 Go 原生客户端**（依赖 `shared/`、`github.com/egoist/mygo`、`mygo/ui`、`mygo/plugins/sqlite` 等，及后期 `app/kotlin/` 薄插件）。承载今天屏、日历屏、专属卡片、本地 SQLite 缓存、`mygo.Secrets` 与平台定时提醒。
- **反过度设计禁令**：严禁 Java 式重型战术 DDD（禁止拆分多层 Entity / VO / Aggregate / ApplicationService / RepositoryInterface）；严禁无意义的 `Factory`、`Builder`、同名 `DTO`/`BO`/`PO` 拷贝与多层透传 `Service`；接口仅在存在多实现替换时由消费方按需定义（如作业解析器、路程查询），禁止单实现接口包装。

## 3. 零冗余防御编程规范

- **边界单次校验，内部绝对信任**：仅在外部边界（HTTP 入参/响应、SQLite 读写、`.ics`/短信/长文本解析、用户输入提交）做一次校验与归一化；`shared/` 核心域与内部函数绝对信任入参，**严禁层层重复判空**。
- **善用 Go 零值与切片特性**：`nil` 切片与空切片在 `len` 和 `for range` 下行为一致，**严禁在 `for range` 前写多余的 `if s != nil` 或 `if len(s) > 0`**；严禁用 `recover()` 吞掉业务 Bug。
- **值语义与极简签名**：优先使用值语义与 Go 零值（如 `time.Time.IsZero()` 判点事件、`Coord{0,0}` 判缺坐标），非必要不使用标量指针（`*string`、`*int`、`*bool`）；纯内存计算与视图构建函数不强加 `error` 返回值。
- **高代码密度**：按职责内聚组织文件，严禁把几行代码拆碎成过多零散小文件。

## 4. 里程碑隔离与契约先行

- **严格按里程碑交付**：只实现当前指令明确指定的里程碑切片（先 M0 工程骨架与平台探针，再 M1 课程+作业+其他+排不开），严禁提前编写 M2/M3 功能或预留死代码（`TODO` 桩、未用分支/配置）。
- **契约先行与表驱动 TDD**：每个新切片必须先提交 `shared/` 结构体与函数签名等待人工确认，再动手实现；核心规则必须配套表驱动单元测试覆盖边界用例，MyGo 视图优先使用无窗口 `ui.NewTester` 验证。

## 5. 验收门禁（Definition of Done）

每次代码改动后，必须在仓库根目录依次运行以下三条命令，**全部通过且自查清理冗余防御分支**后方可视为完成：

```sh
go vet ./...
go test ./...
golangci-lint run
```

## 6. 已确认的落地边界

- **M1 课表与日历**：解析标准 `.ics`（手填表格兜底）；日历周视图先做点击空白格弹窗新建（预填时刻），桌面拖拽建块放 M1 后期补齐；作业仅做步骤与附件名增删改。
- **M1/M2 Android 原生扩展（`app/kotlin/`）**：M1 交付 `USE_EXACT_ALARM` + `AlarmManager` 精确调度与 `BOOT_COMPLETED` 恢复；M2 航班刷新用常驻通知 + 10–15 分钟链式精确闹钟替代前台服务，并交付 `AppWidgetProvider` 小组件保底（并行验证 `ProgressStyle`）。
- **M3 网盘音乐**：服务端 `/music/stream` 支持 HTTP `Range` 透传，客户端用 `mygo/audio` 原生播放，保持零 WebView。
