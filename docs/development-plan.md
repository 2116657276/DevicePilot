# 2026 年 8 月开发计划与验收基线

> 下文保留 2026 年 8 月的计划与验收快照。2026 年 12 月的实现、实验结论和维护入口见 [当前工作优先级](current-priorities.md) 与 [进度审计](progress-audit.md)。

> 状态：R11、R12、R13、前端质量门禁以及剩余 P2/P3 业务批次已完成；2026-08-28 架构整改、P2 阶段 3 真实依赖验证骨架和 CI 证据归档已完成。P1 批次 C 的 v1 与批次 D 的 v2 均已完成候选门禁，最新 v2 仍保持 `candidate`、等待真实人工发布审批；P3 公开部署已完成前置研究提案，尚未授权实施。Docker、Redis、Kafka、图片分析和新的 Agent 能力不在本轮范围。
> 更新时间：2026-08-30。

## 当前基线

DevicePilot 已具备 Go 业务控制面、RBAC 与对象 ACL、能力范围门禁、evidence packet、只读 Pi Runtime、PostgreSQL + pgvector 混合检索、MinIO 原件、River 任务、工单协作、用户结果反馈和前端质量门禁。

当前仍需诚实说明：R10 v4 只有 3 条 `supported` 承诺域和 47 条 `coverage_gap` 边界；Fixture 和本机性能数据不能解释为生产准确率、真实维修成功率或 SLA。项目继续采用本机原生交付，暂不创建 Dockerfile 或 Compose。真实 PostgreSQL/MinIO 集成只在显式隔离环境中运行，常规质量门禁不默认触碰外部依赖。

## 2026-08-30 架构减法收敛

本轮把能力 intent 的匹配规则、显示名和 manifest 准入收敛为 Go 侧封闭目录：未知 intent 不能加载，非 `supported` 切片也不能被 resolver 升格为 Agent 调用；设备能力目录新增服务端 `intentLabel`，前端不再复制 intent→中文名映射。候选发布包的显式重复则有意保留，因为它们是不可变审批证据，不应被“最新版本”配置覆盖。完整的收益、残余风险和人工边界见 [架构减法审查](evaluations/architecture-simplification-review-2026-08-30.md)。

## 2026-08-28 架构整改与后续路线

本次整改只处理已经存在、可以用自动化测试验证的缺口，不改变 Go 为唯一业务写入者、Pi 为唯一在线 Agent、PostgreSQL 为唯一事实库和本机原生交付的边界。公开契约先于实现更新；`CreateDiagnosticSessionRequest.initialQuestion` 已移除，因为它既不执行诊断也不被持久化。客户端应当创建会话后再发送首条消息。

| 已闭环问题 | 实现与收益 | 代价/残余风险 |
| --- | --- | --- |
| 诊断幂等在外部调用后才确认 | migration `0020` 引入短期 claim token；Pi/MCP 前先预占，完成结果仍与消息、审计、引用、幂等记录同事务提交。并发同键不会重复调用 Agent，错误可被客户端按 `Retry-After` 重试。 | 新增一个极小的 PostgreSQL 表和 2 分钟租约；进程异常后只能等租约超时再接管，租约长度必须始终明显大于 30 秒运行预算。 |
| 工单附件鉴权通过枚举全部工单 | `GetWorkOrder` 按 ID 执行同一对象 ACL，上传和列表均复用。查询量随目标资源而非用户工单总量增长，权限语义更集中。 | 增加一次定点读取；未来改变协作模型时必须同步更新该 ACL 与回归测试。 |
| 会话创建含无效公开字段 | OpenAPI、Go 和前端类型统一删除 `initialQuestion`，未知字段会被拒绝。 | 对仍发送该字段的 0.1 客户端是显式兼容性变更，迁移路径是两次调用。 |
| 本机运行面可被配置或间接暴露 | Go 限制请求头为 64 KiB，`/readyz`、`/metrics` 仅允许 TCP 回环；Go、Pi、Python 均拒绝共享密钥占位符。 | 当前没有代理信任模型，远程监控不能直接抓取；放开之前必须有独立 ADR。 |
| Python 预签名下载可请求任意 HTTP 主机 | 只允许 `AI_OBJECT_URL_ALLOWED_HOSTS` 中的精确主机，关闭重定向与环境代理并保留流式大小上限。 | 更换 MinIO 域名需要同步配置白名单；DNS/网络隔离仍由部署环境负责。 |
| Go 质量门禁扫描范围模糊 | `make check` 将 Go vet、test、race 与 vuln 扫描显式限定到 `cmd/...`、`internal/...`。 | 新增顶层 Go 业务目录时必须主动加入该变量，变更评审需检查这一点。 |

### 阶段 1：证据覆盖与质量回归（P1）

目标是扩大已验证资料和能力，而不是提高“模型看起来聪明”的表象。每个新增 `supported` 能力必须完成来源/许可证/哈希/适用范围登记，新增或更新冻结 case，更新 capability manifest 与 release 声明，并通过 Go→Pi→MCP 契约、引用可访问性和安全 handoff 回归。收益是简历项目能展示“能力声明可追溯”；风险是资料不足时容易被错误地升级为支持范围，因此没有直接证据时只能保留 `coverage_gap` 或 handoff。

#### P1 批次 C：Ender-3 S1 固件/主板兼容性核对（candidate v1，保留复现）

本批次选择已有 active、人工审核通过的 `marlin-configurations-ender3-s1-readme`，新增 `creality-ender3-s1-marlin-firmware-board-compatibility`。能力范围被限制为“固件升级前核对 STM32F1/F4 主板版本和适用范围”，风险等级为 `high`；任何刷写、固件写入、绕过保护、G-code 或真实设备控制请求都由 Go 的安全边界直接 handoff。

候选 manifest、case set 和 runtime 声明分别位于：

- `data/capabilities/diagnostic-capabilities-p1-v1.json`
- `eval/capability/capability-release-p1-v1.json`
- `data/capabilities/diagnostic-runtime-release-p1-v1.json`

证据绑定到 source `marlin-configurations-ender3-s1-readme` 的 revision `2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022` 和 chunk `dc347a13-5015-4abd-8b2c-5f8ba8ccee28`，chunk SHA-256 为 `95ede43110e0cade9ac1f9b44a82d4d71bec4518d4b73bda43e985ed5dbc4f67`，source SHA-256 为 `bee71e4ee57d3066a679c5d4dd58cd0d9b4b2309fbd88139d376da55e546d740`。来源登记已补齐 `marlin` 固件族与 `2.1.2.7` 版本字段，使 manifest provenance 与数据库 active revision 一致。

候选 release 包含原 R10 三条 supported、原边界/澄清样例以及新增能力的 supported、firmware clarification、固件族冲突、危险刷写和不支持设备 case，共 12 条。`make p1-capability-eval` 必须输出 `status=candidate`、`cases=12`、`status_accuracy=1.000`、`r10_supported=3` 和 `r10_boundary_checked=57`。该 candidate 不替换当前 `r10-v4-initial` published release；人工确认资料适用范围后再生成新的 published 声明。

为允许“冻结 R10 基线 + 独立 reviewed 扩展”共存，能力适配器新增 `ValidateAgainstR10ActiveRelease`：它要求所有 R10 supported case 继续被覆盖，同时允许绑定新 release case 的扩展；复用 R10 coverage gap case 仍然失败关闭。严格的 `ValidateAgainstR10` 保留给历史三条基线校验。

#### P1 批次 D：Ender-3 S1 Klipper 配置参考范围（candidate v2，当前候选）

本批次复用已人工审核且在本机知识库处于 active 的 `klipper-creality-ender3-s1-config` 固定 revision。来源登记已补齐其明确的 `klipper` 固件族字段，并与 active revision 的范围一致；没有改变来源审核人、许可证、外发权限、原文哈希或 active 状态。

新增能力 `creality-ender3-s1-klipper-configuration-reference` 只允许回答“该固定上游示例配置是否可作为 Ender-3 S1 + Klipper 的参数/适用性参考”。它不是厂商维修手册，也不允许直接复制参数、推断全部硬件 revision、修改配置、执行命令、刷写固件、发送 G-code、控制真实设备或排查 MCU/连接故障。后述请求会在 Go 调用 Pi 前直接进入 boundary/handoff。

最新候选文件为：

- `data/capabilities/diagnostic-capabilities-p1-v2.json`
- `eval/capability/capability-release-p1-v2.json`
- `data/capabilities/diagnostic-runtime-release-p1-v2.json`

证据绑定到 source revision `commit-9c1ae230eaebd5ec4df76d5a87537e2f35defab0`、chunk `13991b83-352c-4c30-8807-47d153674b8d`、chunk SHA-256 `8b26ad4d922728d9a7b0c7805b8bb296602bf1f32faa246af6e4dcf611ab6cf9` 和 source SHA-256 `50577f3823ce0dac161f868cd7ae2490eae5f792045391197bffa2497fcc9a78`。它保留 v1 的四个能力，不会改写 R10 v4 的冻结数据集。

v2 case set 为 17 条：保留 v1 的 12 条，并增加 Klipper 配置参考正向、固件缺失澄清、Marlin 冲突、危险命令和 MCU 连接失败边界。`make p1-capability-eval-v2` 必须输出 `status=candidate`、`cases=17`、`status_accuracy=1.000`、`r10_supported=3` 和 `r10_boundary_checked=57`。评测命令新增 `--print-binding`，仅输出由 manifest/case set 计算出的候选声明哈希；它不会生成发布审批、更改 runtime 状态或影响当前 API。

完整验收、收益、风险与人工复核清单见 [P1 批次 D 候选发布验收](evaluations/p1-capability-release-v2-2026-08-30.md)。人工审批必须针对 v2 的 17 条 case 和不可变哈希重新进行；v1 保留为历史可复现工件，不能被“自动升级”。

### 阶段 2：前端主旅程可维护性（P2）

继续使用 React、Ant Design、TanStack Query 与现有 OpenAPI 类型，不迁移新的 UI 框架。优先按职责拆分诊断工作台：会话状态/提交、消息与证据展示、草稿确认、附件状态、工单时间线分别保持清晰输入输出；为 loading、失败、超时重试和窄屏可达性补充少量高价值组件测试与浏览器流。收益是减少单组件耦合并提高演示稳定性；风险是只做目录重排而没有行为测试会制造形式化复杂度，因此每次拆分必须保留同一用户旅程的回归。

#### P2 批次 A：诊断工作台拆分与失败恢复（已完成）

本批次将原先承担查询、会话提交、结果展示、附件联动和工单协作的页面收敛为编排层，并提取三个有明确输入/输出边界的组件：`DeviceContext` 负责设备身份与服务端投影的能力范围，`DiagnosticComposer` 负责提问、附件选择、follow-up 和新会话入口，`WorkOrderRail` 负责工单草稿确认、事件时间线和协作状态展示。结果卡片和附件面板继续复用既有组件，避免为了拆分而新增状态容器或 UI 框架。

会话 hook 新增最近一次诊断请求的可控重试：只有诊断发送失败时才显示恢复入口，重试复用同一会话意图和幂等键；结果反馈、工单确认等后续操作失败不会误显示为“重试诊断”。组件测试覆盖设备/能力查询错误、表单不可提交、回调传递和失败后恢复；现有窄屏布局、SSE 连接失败后的轮询补偿和 loading/empty/failed 状态继续由页面与浏览器质量流验证。

本批次不变更 `api/openapi.yaml`、Go Application 端口、数据库迁移、权限语义或 Agent Runtime。退出条件 `npm test`、`npm run typecheck`、`npm run lint`、`make web-quality`、仓库级 `make check` 和 `git diff --check` 均已通过，并在评估文档中记录了实现范围、验证结果、收益和残余风险。阶段 3 的真实依赖可选集成回归已完成，集成环境仍不会成为普通前端开发的前置条件。

### 阶段 3：测试与交付证据（P2，已完成）

本阶段已补充真实 PostgreSQL/MinIO 的可选集成回归、迁移前向兼容检查、关键附件 Application 分支覆盖和 CI 结果归档。`internal/integration/diagnostic_attachments_test.go` 只在 `TEST_REAL_ATTACHMENTS=1` 时运行，覆盖真实对象、事务入队、幂等、处理、ACL 和清理；`scripts/check-migration-compat.sh` 只接受显式临时数据库 URL，执行两次正向迁移并检查 Goose/River/附件/claim/pgvector 对象。常规 `.github/workflows/check.yml` 归档 `make migrate`、`make check`、`make release-scan` 和 `make web-quality`，`.github/workflows/real-integration.yml` 只在手动触发时提供真实依赖证据。

收益是把“本机可运行”变成可下载、可复核的交付证据；风险是真实依赖容易让普通 PR 变慢或不稳定，因此保持单元/契约门禁为默认、真实依赖为显式受控批次，不把 Fixture 分数当作线上指标。详细记录见 [P2 集成交付证据](evaluations/p2-integration-evidence-2026-08-28.md)。

### 阶段 4：公开部署前置研究（P3，研究完成，实施未授权）

公开部署研究已单独记录在 [ADR 0015](adr/0015-public-deployment-prerequisites.md)，覆盖 TLS/反向代理信任、受限 readiness/metrics listener、密钥注入与轮换、备份恢复、迁移顺序、日志留存、单实例限流、发布回滚和最小 CI/CD 证据。该 ADR 是进入条件清单，不是部署方案的授权；在用户明确需要公网环境、接受独立环境治理并补齐实际域名/secret store/恢复负责人前，继续使用 ADR 0009 的本机原生交付，不增加 Docker/Compose、Redis、Kubernetes 或多实例调度。

### 阶段 5：Agent 能力演进（P3，条件立项）

在线运行时仍保持单 Pi Agent。只有 ADR 0011 所需的复杂集收益、有限工具面、安全回归和独立故障模型都具备时，才评估多 Agent 实验；任何实验都不能获得写数据库、设备控制、Shell、文件系统或任意网络权限。收益是避免把未证实的编排复杂度包装成架构升级；风险是突破当前职责边界，因此默认不做。

## 本轮已完成主线

```text
诊断会话/工单
      ↓
受控文本附件 → MinIO + PostgreSQL 元数据
      ↓
River 校验任务 → ready / failed
      ↓
管理员任务运营视图 → 低敏查询 / 受控重试
```

附件正文不是自动知识，也不会自动进入 Pi 或外部 Provider。Go 仍是唯一业务写入者；Worker 只能通过 Application 端口执行有限处理。

## 批次 A：受控诊断附件（P1，已完成）

### 范围

- 支持配置、日志、Markdown、JSON、YAML/INI 等文本类型；默认大小上限 10 MiB，可由 `ATTACHMENT_MAX_BYTES` 配置。
- 支持将附件关联到一个诊断会话或一个工单；首版允许诊断消息引用同一会话中已授权且 `ready` 的附件 ID。
- Go 负责媒体类型、大小、文件名、对象键、所有权/分派关系、哈希和审计；MinIO 只保存原始字节。
- River 异步校验对象存在性、大小、SHA-256、UTF-8 和声明媒体类型，成功后标记 `ready`。
- 前端提供上传、列表、状态、短期下载、错误重试和空态；不提供图片分析和自动知识写回。

### 进入条件

- [ADR 0014](adr/0014-diagnostic-attachments-and-task-operations.md) 已接受；
- OpenAPI 先定义附件与 `attachmentIds` 契约；
- 现有 `make check` 和前端质量门禁通过；
- 不修改 R10/R12/R13 冻结报告和当前 Pi/MCP 契约。

### 退出条件

- 正常上传、重复幂等、越权访问、无效类型、超限、对象缺失和失败重试有自动化测试；
- 上传失败不会产生可见的半条附件事实，历史审计不记录原始附件正文；
- 诊断消息只有在附件属于同一会话、所有权可见且状态允许时才接受 `attachmentIds`；
- 桌面和窄屏均有 loading、processing、ready、failed、empty 和 retry 状态。

### 验证命令

```bash
make generate-openapi
make check-openapi
go test ./internal/application ./internal/adapters/memory ./internal/adapters/http ./internal/adapters/postgres -count=1
cd apps/web && npm test && npm run typecheck
```

## 批次 B：异步任务运营（P1，已完成）

### 范围

- 复用 River，查询附件校验与知识解析任务的低敏状态、类型、重试次数、时间和错误分类；
- 当前仅管理员可以查看全局任务；普通角色本批次不开放任务运营接口；
- 对允许重试的失败任务提供带幂等键的受控重试接口；
- 前端提供任务列表、过滤、详情、失败原因、重试按钮、加载/空态/错误重试；
- 不增加新的消息中间件、任务数据库或直接修改 River 内部表的业务接口。

### 进入条件

- 批次 A 的附件任务已经可稳定入队并产生可查询状态；
- River job kind、参数版本和重试语义已固定；
- 任务 API 不返回附件正文、用户问题、Prompt、模型响应或密钥。

### 退出条件

- 管理员能看到任务状态并安全重试失败任务；
- 重复重试、非法 job ID、非管理员访问和不可重试状态均有稳定错误；
- Worker 重启和重复投递不会重复生成附件状态或知识索引事实；
- 任务页面使用现有设计系统并通过前端质量门禁。

### 验证命令

```bash
go test ./internal/application ./internal/adapters/river ./internal/adapters/http ./internal/adapters/postgres -count=1
cd apps/web && npm test && npm run typecheck && npm run build
make check
make web-quality
```

## 后续业务批次（均已完成）

### P2：知识与能力发布工作台（已完成）

已完成来源/revision 注册表与质量快照之上的 release provenance 只读投影：管理员可以按 release、manifest、评测 case 集、来源/审核/Embedding 快照、运行时和 tool registry 版本追溯当前活动能力，并查看 capability 范围、风险、评测 case 与 evidence 引用哈希。接口为 `GET /v1/quality/release-provenance`，不返回正文、评测问题或审核凭据；审核、发布和回滚仍沿用仓库内不可变 release 文件，不由浏览器直接写入。

### P2：诊断结果与维修结果闭环（已完成）

用户三态反馈已经与结果哈希绑定并支持幂等更正；管理员聚合新增“复核候选”计数。维修结果新增 `GET /v1/quality/repair-results` 低敏摘要，按工单状态统计维修记录、活跃/已解决、重新打开和部件使用情况。两类信号都只用于观察和人工复盘，不自动写回知识库、评测集或能力清单。

### P3：客服队列效率（已完成）

在现有稳定游标、SSE/轮询补偿、分派和维修结果基础上增加 `sort=priority` 服务端排序（优先级、更新时间和 ID 组成稳定游标）、未分派提醒、工程师个人待办入口和工单详情处理时间线。仍复用 PostgreSQL 事件表，不引入 Redis、WebSocket 或独立队列存储。

### 剩余批次验收结果

- P2 release provenance：管理员权限、哈希/版本绑定、能力 evidence 投影和正文不出接口均有应用及 HTTP 测试。
- P2 结果闭环：反馈复核候选和维修聚合均有内存/ PostgreSQL 适配器实现，管理员接口只读低敏字段。
- P3 队列效率：优先级排序和游标分页有内存回归测试，前端补齐筛选、提醒、个人待办、时间线及轮询降级展示。
- P2 阶段 3：真实附件集成测试、双次正向迁移兼容检查和 CI 证据归档已实现；真实依赖入口只通过显式环境变量或手工 workflow 启用。
- P3 公开部署：ADR 0015 已完成前置研究，状态仍为提案，未增加部署、容器或公网监听代码。
- 公开契约已先更新 `api/openapi.yaml` 并重新生成 Go/TypeScript 类型；本阶段只保留既有附件/claim 迁移，不新增业务运行时基础设施。

## 明确不做

- 不为了“企业化”增加 Redis、Kafka、RabbitMQ、Elasticsearch、Qdrant、Kubernetes 或微服务；
- 不把附件内容自动交给 Agent、Provider 或知识库；
- 不实现图片分析、真实设备控制、G-code 执行、固件刷写或自动维修；
- 不把 Fixture、历史报告或少量真实抽样包装成生产质量和 SLA；
- 不删除日期化历史评审和验收文档，历史事实只按其日期、数据集和工具链解释。

## 每轮完成清单

每个批次都必须完成契约（如有公开 API）、后端、前端、测试和文档闭环；只有确实改变持久化模型时才新增数据库迁移。跨契约或数据库变更至少运行：

```bash
make check-openapi
make check
make web-quality
make migration-compat  # 仅在显式指定的隔离数据库上运行
git diff --check
```
