# 当前开发计划

> 状态：R11、R12、R13、前端质量门禁以及剩余 P2/P3 业务批次已完成；当前主线为受控诊断与可审计运营体验。Docker、Redis、Kafka、图片分析和新的 Agent 能力不在本轮范围。
> 更新时间：2026-08-24。

## 当前基线

DeviceCopilot 已具备 Go 业务控制面、RBAC 与对象 ACL、能力范围门禁、evidence packet、只读 Pi Runtime、PostgreSQL + pgvector 混合检索、MinIO 原件、River 任务、工单协作、用户结果反馈和前端质量门禁。

当前仍需诚实说明：R10 v4 只有 3 条 `supported` 承诺域和 47 条 `coverage_gap` 边界；Fixture 和本机性能数据不能解释为生产准确率、真实维修成功率或 SLA。项目继续采用本机原生交付，暂不创建 Dockerfile 或 Compose。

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
- 公开契约已先更新 `api/openapi.yaml` 并重新生成 Go/TypeScript 类型；未新增数据库迁移或运行时基础设施。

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
git diff --check
```
