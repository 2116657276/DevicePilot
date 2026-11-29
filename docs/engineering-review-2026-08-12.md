# DeviceCopilot 工程评审与分阶段改进计划

> 历史基线：本文评审的是 ADR 0010 之前的 Go + Python/PydanticAI 架构。当前 Pi Runtime 迁移以 [`adr/0010-PI-AGENT-RUNTIME.md`](adr/0010-PI-AGENT-RUNTIME.md)、[`ARCHITECTURE.md`](ARCHITECTURE.md) 和 [`AGENT-DESIGN.md`](AGENT-DESIGN.md) 为准；本文原有发现与验证记录保留，不回写为新架构事实。

评审日期：2026-08-12
评审视角：资深全栈工程师、技术面试官
评审范围：Go API / Worker、Python AI 边车、React 前端、数据库迁移、测试与交付文档

本文是本轮评审的当前事实入口。历史验收报告、R10 评测快照和资料治理记录仍然保留原始口径，不因本次工程改进而重写。

> 历史快照说明：下文的问题清单、追问和批次记录保留 2026-08-12 评审时的背景；涉及当前在线 Agent 的架构事实，以本节修正后的 TypeScript Pi Runtime 描述及 [`ARCHITECTURE.md`](ARCHITECTURE.md) 为准。

## 1. 当前架构总结

项目采用本机优先的模块化单体。React + TypeScript 前端通过 OpenAPI 生成类型调用 Go HTTP API 和 SSE；Go 负责身份、RBAC、业务状态机、事务、幂等、审计、知识治理、检索和工单写入；PostgreSQL + pgvector 保存业务事实与向量索引，MinIO 保存版本化原件，River 驱动文档处理任务；Python 只作为受限的 Docling、Embedding 和离线评测数据服务，不直接连接业务数据库；TypeScript Pi Runtime 承担唯一在线 Agent，且只能通过 Go 提供的只读 Knowledge MCP 读取证据。

核心链路是“设备上下文 → 受控诊断 → Go 再验引用 → 安全建议或人工接管 → 一次性确认工单 → 协作、状态流转和维修记录”。当前明确不执行真实打印机控制、G-code、固件刷写或自动维修动作。资料边界、来源、版本、哈希、许可证和外发权限由 Go 侧事实与治理流程控制。

当前代码不是微服务集合，而是边界清晰但文件偏大的模块化单体：领域规则基本纯 Go，应用层负责用例编排，适配器负责 HTTP/MCP/PostgreSQL/MinIO/River/AI 协议。初始评审时前端虽已有诊断结果、引用、工单草稿、协作评论、维修结果和管理员资料控制台骨架，但工单状态闭环、会话状态恢复、错误处理和部分表单状态仍未达到“可完整演示”的完成度；这些触点已在本轮批次 2 中补齐，仍保留明确的演示 catalog 边界。

## 2. 主要优点

### 架构与后端

- Go 是业务事实的唯一写入者，权限、事务、审计、状态迁移和幂等集中在可追踪的应用/领域边界内；Python 没有绕过 Go 直接写库。
- Agent 结果进入 Go 后会重新校验结构、引用、型号/版本和安全降级条件，模型输出不会直接成为工单或资料事实。
- 资料摄取具备 source/revision、SHA-256、许可证、适用范围、可见性和外发边界，索引可以重建，引用记录可审计。
- 工单草稿、一次性确认、状态机、协作评论、维修结果、SSE 事件和历史补偿已经形成可解释的业务链路，明显高于只展示聊天框的 Demo。

### 工程实践

- Go 单元测试、race 检查、Python pytest/Ruff、前端 Vitest/Playwright、OpenAPI 生成物和结构门禁较齐全；现有本机检查基线全部通过（Python 依赖审计除外，见“验证状态”）。
- 文档、ADR、路线图和评测报告保留了覆盖受限、历史快照不能混算、固定评测不能外推为生产质量等边界，技术叙事相对诚实。
- 安全设计中已有 Bearer 与 actor 绑定、只读工具、受控外发、请求体限制、引用再验证和危险意图降级等明确约束。

## 3. 主要问题与面试风险

P0：本轮没有发现必须立即停止演示或会导致核心数据不可恢复的 P0 问题。

### P1：优先修复

| 问题 | 证据与影响 | 面试官可能追问 |
| --- | --- | --- |
| 公共注册与诊断入口缺少完整资源控制 | 注册默认开放；诊断可触发 Agent/检索链路，现有主要是 IP 登录限流，缺少注册/诊断维度的稳定配额与并发上限 | “如果放到局域网，如何防止低权限用户耗尽 AI、数据库和 CPU？” |
| MCP JSON-RPC batch 没有消息数量和共享预算上限 | body 只有 1 MiB 限制，任意非空数组会串行执行；每个工具调用独立 deadline，批次没有总预算 | “为什么单工具有超时，批处理却可以放大成本？” |
| 一次性确认 token 随完整诊断结果写入长期 JSON | `diagnostic_messages.result_json` 和 `idempotency_records.response_json` 保存包含 token 的结果；读取时脱敏不能消除 at-rest 暴露 | “一次性 secret 为什么仍然进入历史和幂等表？网络重试语义如何保证？” |
| HTTP 默认绑定 `:18080` | `.env.example` 与配置默认会监听所有接口，与本机优先定位不一致 | “本机 Demo 为什么默认暴露到局域网？如何解释安全边界？” |

### P2：影响可维护性和 Portfolio 完成度

| 问题 | 证据与影响 | 优先处理方式 |
| --- | --- | --- |
| 前端工单与队列闭环不完整（初始 finding） | 初始评审时已有 assign/comment/repair API，但界面没有状态流转入口和工作人员队列；用户无法从提交到处理、解决、关闭完成演示 | 已通过状态操作、协作面板和最小客服队列批次闭合；高并发运营能力仍 deferred |
| 前端跨工单切换存在旧表单状态风险 | 协作面板的工程师、维修字段以首次 `order` 初始化，切换工单时可能沿用上一个工单 | 工单 ID 改变时重置并从已有维修结果回填 |
| 前端部分错误/加载/空状态不一致 | 核心工作台对 devices/work-orders/history 查询缺少统一错误与重试反馈；401 不会集中结束会话 | 增加可操作错误态、空态、会话失效处理 |
| 路由鉴权是路径前缀 allowlist | 新增受保护 API 如果忘记加入前缀，会默认公开 | 改为显式公开路由 + 默认保护，补未知受保护路径测试 |
| 结构性大文件和过宽 Store 接口 | `internal/adapters/http/server.go`、`application/service.go`、PostgreSQL store 与 Agent runner 偏大，业务域聚合在少数文件 | 只在修改触点附近抽取小组件/端口，不做全仓重构 |
| 检查门禁仍有缺口 | `make check` 没有 Go race/govulncheck、前端 lint/typecheck 显式门、Python 类型检查；E2E 依赖绝对路径 | 增加轻量、可本机运行的门禁，不引入大框架 |
| 前端产品目录与覆盖文案硬编码 | 当前规模可演示，但容易被问“产品目录的事实来源是什么” | 把演示 catalog 集中为带覆盖边界的配置，避免伪装成完整产品主数据 |

### P3：展示与叙事

- README 的架构图、截图/演示路径、角色矩阵和“已完成/明确未做”不够突出；现有指标较多，但第一次阅读者不容易看出如何在 5 分钟内完成一条业务闭环。
- 技术选型和演示说明曾分散在独立文档中并存在少量历史表述，现已分别收回系统架构和本机使用指南，当前入口应以这两份文档为准。
- 当前工作区不是 Git 仓库，无法向面试官展示提交历史、分支策略或变更审计；这不是代码缺陷，但会降低 Portfolio 的工程证据密度。

## 4. 面试官视角判断

最能体现工程能力的部分是 Go/Python 责任边界、引用与资料治理、状态机与幂等事务、Agent 只读工具限制、SSE 断线补偿，以及对覆盖受限和评测边界的诚实记录。它们说明作者理解“模型输出不是业务事实”，也理解把风险收敛在控制面。

最像 Demo 或教程的部分是前端仍有固定演示 catalog、工单状态动作没有接到 UI、部分文件过大、质量控制台更像报告浏览器而不是完整运营流程，以及对资源配额和 token at-rest 语义的处理还没有闭合。这些问题不会否定项目，但会使面试官把重点放在“哪些是真闭环、哪些只是展示层”上。

最值得准备的追问包括：为什么选择模块化单体而不是微服务；Go 如何防止 Agent 绕过权限写工单；引用在检索、返回和持久化三个时点分别如何验证；幂等重放如何处理一次性 token；MCP batch 和 Agent 工具预算如何共同限制资源；SSE 断线后如何避免事件丢失或重复；前端 server state 与本地交互状态如何分工；为什么 R10 的 3/47 不能写成准确率；以及在没有 Docker 的本机交付中如何保证依赖和数据可重复。

## 5. 改进优先级与验收标准

### Batch 1：安全与正确性基础

1. 默认 HTTP 仅监听 `127.0.0.1`，补配置回归测试和示例配置。
2. 为注册和诊断增加明确的资源控制：按来源/actor 的请求限流、诊断并发上限和可解释的 429 错误；不改变 Go 业务权限边界。
3. MCP batch 最多 8 条消息，批次共享截止时间/预算，超限整批拒绝；补 9 条拒绝、批次预算和通知兼容测试。
4. 重新定义一次性 token 的持久化边界：历史结果与幂等响应不保存明文 token；初始请求仍能完成确认，重放语义通过测试和 API 文档明确。

### Batch 2：前端完整业务闭环

1. 完成客户“设备登记 → 受控诊断 → 引用/风险 → 人工接管 → 确认工单”路径。
2. 完成客服/工程师“选择工单 → 分派 → 状态流转 → 评论/内部备注 → 维修结果 → 解决/关闭/重新打开”路径。
3. 为每个查询、写操作、SSE/轮询补 loading、error、empty、success 和会话失效反馈；工单切换重置局部状态并回填维修结果。
4. 保持现有 OpenAPI/TanStack Query/Ant Design 技术栈，不引入全局状态库或新的 UI 框架；补 Vitest 和关键 Playwright 流程。

### Batch 3：有限结构收敛

只抽取修改触点附近的 catalog、状态文案、资源控制和查询 hooks；不把大文件改造成没有需求支撑的多层架构，不替换数据库、队列或 Agent 框架。

### Batch 4：可重复验证门禁

补前端 lint/typecheck、Go race/govulncheck（在本机可用时）、Python 类型检查或明确记录不采用的理由；修正 E2E 的绝对路径；保持 `make check` 为最终入口。依赖审计若受 ML 依赖解析时间限制，必须在报告中写明“未完成”，不能冒充通过。

### Batch 5：Portfolio 文档与最终 review

更新 README、演示脚本、架构/路线图当前状态、角色矩阵和限制说明；用一条可复现的本机流程验证前后端闭环，再从面试官视角重新评审。只有在用户明确授权后才考虑 Docker Compose 验证。

## 6. 当前验证基线

初始只读审计基线已另行记录；最终门禁结果见下一节。Python `pip-audit` 在 ML 依赖解析时长时间卡住后被中断，因此目前只能记为未完成，不能记为通过。

Dockerfile、Compose 和 CI 中的数据库 service 仅作静态评审，未执行 Docker、Docker Compose、OrbStack、容器 build 或容器 run。

## 7. 进度记录

本文件先记录评审事实；具体每个任务的测试先行步骤、涉及文件和验收命令见 [`superpowers/plans/2026-08-12-devicecopilot-portfolio-improvement.md`](superpowers/plans/2026-08-12-devicecopilot-portfolio-improvement.md)。后续每个 batch 完成后在此追加结果与剩余风险，不覆盖历史报告。

## 8. 本轮已完成与最终复评（2026-08-12）

### 已完成的改进

- 后端默认 HTTP 绑定改为 `127.0.0.1:18080`；注册按来源 IP 限流，诊断增加按 actor 的请求限流和并发上限（默认 2），超限返回带 `Retry-After` 的 `429/rate_limited`。
- HTTP 鉴权改为 `/v1/` 默认保护，仅 `/v1/auth/login` 与 `/v1/auth/register` 显式公开；新增版本化敏感路由不会因为忘记加入前缀白名单而意外匿名暴露。
- MCP JSON-RPC batch 限制为最多 8 条消息，并为合法 batch 建立共享 15 秒执行预算；超限在执行工具前拒绝，通知消息仍不产生响应。
- 一次性确认 token 只在首次诊断响应的内存路径中返回；诊断历史、幂等重放和 PostgreSQL 持久化结果使用脱敏副本，不再保存明文 token。客户端丢失首次响应时必须使用新的幂等键重新发起诊断，语义已写入 API 文档。
- 前端工作台已完成客户与工作人员的展示闭环：集中演示 catalog、设备/工单 loading/error/empty/retry、诊断 composer、工单草稿确认、合法状态流转与危险动作确认、客户/工作人员权限视图、协作评论、维修结果回填，以及 401 会话失效清理和 429 重试提示。
- 协作面板进一步区分评论、工程师目录和维修记录的加载失败与空数据；可恢复查询提供显式重试，尚无维修记录的 404 保持为空状态，不伪装成系统故障。
- 管理员资料控制台在资料列表失败时保留可操作重试；诊断工作台和管理员控制台采用路由级懒加载，入口包从约 1.35MB 降至约 0.82MB。构建仍报告 Ant Design 依赖块超过 500kB 的 warning，未通过调高阈值掩盖。
- 质量门禁增加了命名的 `web-typecheck`、`web-test`、`web-build`、Go race 和可选 `govulncheck` 入口；Playwright 不再依赖个人绝对路径，E2E 使用配置的 `baseURL`。

### 最终验证状态

- `make check` 通过：Go 普通测试、`go vet`、模块校验、race、结构/OpenAPI/迁移/禁用依赖、数据集校验、Python `uv lock --check`/57 条 pytest/Ruff、前端 typecheck/31 条 Vitest/Vite build 均通过；`govulncheck` 本机未安装，门禁明确输出 skipped。该段记录的是队列批次前的基线，最新队列批次结果见第 10 节。
- 前端当前没有已安装的 ESLint/Prettier 依赖，本轮没有为了增加一项表面门禁而引入新工具；前端以 strict TypeScript、Vitest、Vite build 和 Playwright 回归作为适用检查，Go `vet` 与 Python Ruff 继续承担对应的静态质量检查。
- Playwright mock/无容器 E2E 的历史基线为 4 条通过、1 条真实 API 场景按设计跳过；管理员权限、资料治理、响应式宽度和严重级别可访问性检查通过。队列批次新增客服角色场景后，最新结果为 5 条通过、1 条真实 API 场景按设计跳过。`make release-scan` 通过。
- `npm audit --omit=dev` 为 0；完整开发依赖审计受 npm advisory endpoint 的 TLS/网络失败影响，且 `npm ci` 输出 2 个开发依赖高危提示，未在缺少可核验 advisory 详情时盲目升级依赖。`pip-audit` 仍未完成。
- PostgreSQL/MinIO/Python 真实服务、Docker、Docker Compose、OrbStack、容器 build/run 均未执行。真实 API E2E 仍需本机依赖就绪后单独运行。

### 最终面试判断

项目目前已经足够作为“可审计的 AI 设备诊断与工单协作控制面”简历项目展示：架构边界、权限/状态/幂等/审计、引用治理、资源控制、工作人员队列和前端角色闭环都有可追问的实现与测试证据。仍不应包装成生产级平台，剩余主要是多进程/跨实例限流、高并发/运营级客服队列、工单 WebSocket、附件/图片能力、依赖审计闭合和 Ant Design bundle 优化。

面试官最可能追问：为什么模块化单体优于微服务；Go 如何重新验证 Agent 引用并阻止写入；一次性 token 为何不进入幂等重放、丢失后怎样处理；MCP batch 与诊断并发预算如何防止资源放大；客服队列为何复用工单查询而不引入消息队列、摘要统计如何保证与 ACL 一致；SSE/轮询补偿如何去重；前端 server state 与局部表单状态如何分工；R10 的 `3 supported / 47 coverage gap` 为什么不能当准确率；以及没有 Docker 的本机交付如何保证依赖和资料边界可复现。

在用户明确授权前，本项目不进入 Docker Compose 验证。

## 9. 剩余发现加固批次（2026-08-12）

本批次只闭合能在本机完成、且不改变现有产品范围的工程风险：

- Go HTTP 入口统一设置 `X-Content-Type-Options`、`X-Frame-Options`、`Referrer-Policy`、`Permissions-Policy` 和最小 CSP；HSTS、CSRF 和完整 WebSocket Origin 策略仍按运行环境与能力启用后单独演练。
- Knowledge MCP 在 Bearer actor 认证后增加进程内 actor 并发上限（复用诊断并发配置，默认 2），保留最多 8 条 batch/15 秒共享预算，并对累计序列化响应设置 768 KiB 上限；超限返回可解释的 `429` 或 `413`，不引入 Redis。
- Vite 增加 React vendor 分包，入口主 chunk 从此前约 803 KiB 降至约 544 KiB；仍保留 Ant Design 相关的真实大 chunk warning，没有通过调高阈值隐藏问题，后续可在有实际首屏性能证据时继续拆分。

多进程/跨实例共享限流仍是 deferred risk，因为当前实现按本机优先约束使用进程内有界槽位，Redis 需要单独 ADR；高并发/运营级客服队列、工单 WebSocket、附件/图片扫描和开发依赖审计闭合仍不属于本项目当前 Portfolio 范围或当前可验证条件。上述延期项不影响本机单实例演示，但不能包装成生产级能力。

本批次验证已完成：`make check` 通过（含 Go race、Python 57 条测试/Ruff、前端 typecheck/36 条 Vitest/Vite build）；Playwright mock E2E 在队列批次前为 4 条通过、1 条真实 API 场景按设计跳过，加入客服队列场景后最新为 5 条通过、1 条跳过；`make release-scan` 通过；`npm audit --omit=dev` 为 0。Vite 仍报告约 544 KiB 的入口 chunk warning，作为下一轮有真实首屏性能证据时再继续优化的可见债务。完整开发依赖审计和 Python `pip-audit` 仍受外部 advisory/ML 依赖解析条件限制，不能记为通过。Docker、Docker Compose、OrbStack、容器 build/run 仍未执行。

## 10. 最小客服队列批次（2026-08-12，经用户授权）

### 实施范围

- OpenAPI 先行增加 `queue`、`status`、`priority`、`assigneeId` 查询参数和 `summary` 响应；重新生成 Go/TypeScript 类型，保持 `createdAt + id` 稳定游标格式不变。
- Go Application 统一校验队列范围、角色和筛选组合；内存 Store 与 PostgreSQL Store 共享同一 ACL 语义。工作人员队列只读，不新增业务写入、消息队列或数据库表。
- PostgreSQL 在同一筛选条件下计算总数、活跃、紧急和未分派摘要，再按游标分页读取；内存 Store 用同一规则支撑本机测试和无数据库演示。
- React 新增 `/work-orders` 工作人员页面，按角色提供全部/我的/未分派视图、状态/优先级/负责人筛选、摘要统计、空态、错误重试、游标翻页和协作详情；客户无法从导航或路由进入该页面。

### 验收证据

- Go HTTP 垂直切片覆盖摘要响应、有效筛选、客户越权和非法状态校验；内存 Store 覆盖未分派/紧急摘要、工程师 `mine` 和客户拒绝。
- 前端覆盖 API 查询参数编码、角色导航、队列页面摘要/详情、错误重试和切换 `mine` 视图；TypeScript strict 检查通过。
- 最新本机门禁：`make check` 通过，前端 36 条 Vitest、TypeScript typecheck 和 Vite build 通过；Playwright mock E2E 为 5 条通过、1 条真实 API 场景按设计跳过；`make release-scan` 通过。Vite 仍保留约 544 KiB 入口 chunk warning，完整开发依赖审计和 `pip-audit` 仍未完成。
- 本批次不执行 Docker、Docker Compose、OrbStack 或容器 build/run；高并发跨实例队列、实时队列调度、WebSocket 和附件能力继续 deferred。
