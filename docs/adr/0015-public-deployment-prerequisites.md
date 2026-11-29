# ADR 0015：公开部署前置条件与最小交付边界

- 状态：提案，未接受；本 ADR 只完成研究，不授权公开部署
- 日期：2026-08-28
- 关联：ADR 0009（本机原生交付）、ADR 0010（Pi Agent Runtime）、ADR 0012（能力发布治理）、ADR 0014（附件与任务运营）

## 背景

DevicePilot 当前以本机原生方式交付。Go API、PostgreSQL/pgvector、MinIO、Python AI Data Service、River 和 TypeScript Pi Runtime 之间的职责、监听地址和信任边界都是按本机演示设计的；`/readyz` 和 `/metrics` 只允许 TCP 回环，Pi 与 Python 也不能直接访问业务数据库或对象存储。

把当前进程直接绑定公网、添加一个默认反向代理或把 `.env` 复制到服务器，都会改变现有安全假设。公开部署应当作为独立阶段处理，并以最小的单实例拓扑和可回滚证据证明必要条件，而不是先引入容器、Redis、Kubernetes 或多实例调度。

## 决策（研究结论）

### 1. 目标拓扑保持单控制面

第一阶段只考虑一个受网络边界保护的 Go API/Worker 实例：

```text
Internet
  ↓ TLS termination + strict proxy ACL
Public HTTP (Go API, /v1 + SSE)
  ├─ PostgreSQL + pgvector (private network)
  ├─ MinIO (private network, Go-only access)
  ├─ River (same PostgreSQL)
  ├─ Python AI service (private, allow-listed Go Worker only)
  └─ Pi Runtime (private loopback/service network, only Go request path)
```

公开入口只暴露业务 HTTP/SSE；健康、就绪、指标和管理接口使用独立的受限 listener 或明确的网络 ACL。任何平台代理转发都必须显式定义可信代理列表、原始客户端地址处理和 `X-Forwarded-*` 的覆盖规则，不能靠应用层“看到请求头就信任”。

### 2. TLS、代理与监听器

- TLS 证书由部署平台托管并有轮换演练；Go 进程不在公网终止明文请求。
- 反向代理只转发登记的 `/v1`、SSE 和必要的登录入口，限制请求体、头部、SSE 连接时长和空闲超时。
- `/healthz` 可作为存活探针；`/readyz`、`/metrics`、任务运营与内部 Agent/MCP 路由不暴露公网。
- 若必须跨主机访问 Pi、Python 或 MinIO，需要 mTLS/网络 ACL 和固定服务身份的新 ADR；本 ADR 不改变 Pi 的“只读 knowledge MCP、禁用 Coding Tools”边界。

### 3. 密钥与配置

- 数据库、MinIO、内部共享密钥、Provider 凭据和会话签名密钥只通过平台 secret store 注入，不写镜像、仓库、日志或构建产物。
- 密钥至少支持双版本轮换：先部署新值并验证健康，再撤销旧值；轮换失败可回退到仍有效的旧版本。
- 非生产环境使用独立数据库、bucket、密钥和来源外发策略；不得复用本机 `.env` 或真实用户数据。
- 配置启动校验继续拒绝占位符、未知 Agent Runtime、未发布能力 release 和不允许的外部处理主机。

### 4. 数据库、迁移与恢复

- PostgreSQL/pgvector 仍是唯一业务事实库；River 仍使用 PostgreSQL，不新增 Redis、Kafka 或独立任务数据库。
- 迁移只允许向前执行，并在发布前对干净数据库运行两次兼容检查；禁止在线回滚脚本作为常规发布手段。
- 备份必须覆盖业务表、River job、来源/发布工件元数据和审计日志；MinIO 原件使用版本化 bucket 或等价的对象备份策略。
- 至少演练一次从备份恢复到隔离环境，并验证迁移、readiness、附件哈希、审计查询和 SSE 事件补偿；恢复结果只作为演练证据，不代表生产 SLA。

### 5. 日志、审计与隐私

- 继续只记录 `trace_id`、`agent_run_id`、路由、角色、工具名、参数哈希、引用计数、错误分类、耗时、Token/成本和结果哈希。
- 禁止记录用户问题、模型正文、Prompt、附件原文、Bearer/session token、Provider key 和完整预签名 URL。
- 公开部署需定义日志留存期、访问审批、脱敏抽样、时钟同步和审计导出；任何异常堆栈在外部响应中统一映射为 Problem 错误。

### 6. 单实例容量与限流

- 第一阶段只承诺单实例演示容量；登录、诊断提交、附件上传、SSE 和管理员任务重试分别设置请求体、并发、速率和超时上限。
- 反向代理与 Go 的限流策略必须避免把同一幂等键重试变成重复 Agent 调用；现有 PostgreSQL claim token 和业务幂等记录继续作为事实门禁。
- 需要多实例、跨节点限流或共享 Agent 会话时，必须另立 ADR，提供 leader/queue、会话粘性、故障恢复和安全回归，不以“加一层 Redis”作为默认答案。

### 7. 最小 CI/CD 证据

合并与发布候选至少要保留以下可下载证据：

- `make check`（结构、迁移静态门禁、Go test/vet/race/vuln、Python、Pi Runtime、OpenAPI 和前端基础检查）；
- `make web-quality`（前端类型、单测、构建、包体积、Lighthouse、Mock E2E 和视觉回归）；
- `make release-scan`（敏感文件、源码/依赖和发布边界扫描）；
- `make migration-compat`（显式隔离数据库上的双次正向迁移和关键对象校验）；
- `make integration-attachments`（只在手工触发的 PostgreSQL + MinIO 环境中启用的真实附件回归）；
- 发布工件包含提交 SHA、工具版本、迁移版本、manifest/runtime/source 快照和报告哈希，不包含密钥或原始资料正文。

当前仓库的常规 `check` workflow 负责每次 push/PR 的确定性门禁和日志工件；真实 PostgreSQL + MinIO workflow 只允许 `workflow_dispatch`，不把不稳定的外部依赖变成普通 PR 前置条件。CI 不在本 ADR 中新增生产部署或自动发布步骤。

### 8. 发布、回滚与撤回

- 公开发布只能引用已审核的不可变 capability runtime release；`candidate`、`revoked` 或 provenance 漂移必须阻止启动。
- 应用发布顺序为：构建并扫描 → 对隔离数据库验证迁移 → 部署单实例 → readiness/只读探针 → 小流量业务 smoke → 记录发布摘要。
- 回滚优先使用上一版完整构建物和数据库向前兼容路径；不通过手工改 manifest、删除审计或直接修改 River 状态“恢复服务”。
- 来源撤回、密钥泄露、证据哈希漂移或安全回归失败时，先停止新流量并将 release 标记为 revoked/不可启动，再按审计流程处理。

## 安全检查清单

公开部署立项前必须有新鲜结果或明确 `blocked` 记录：

1. `make check`、`make web-quality`、`make release-scan`；
2. Go race/vuln、前端依赖锁文件和 Node 主版本一致性；
3. TLS/代理信任、监听器 ACL、secret store 轮换与最小权限；
4. 数据库/MinIO 备份恢复演练、迁移兼容和审计留存；
5. `/readyz`、`/metrics`、内部 MCP/Agent、MinIO 和 Python 端口从公网不可达；
6. Pi Runtime 仍禁用所有 Coding Tools，只能调用登记的 `knowledge.read.v1`，且不保存业务正文或凭据。

## 不在本 ADR 授权范围

- Dockerfile、Docker Compose、镜像仓库、Kubernetes、Redis、Kafka、Qdrant、MySQL 或多实例调度；
- 把本机 `.env`、本机 MinIO bucket、模型缓存或真实资料复制到公网环境；
- 真实打印机控制、G-code 执行、固件刷写、自动维修或让 Agent/Worker 绕过 Go Application 写业务事实；
- 通过公网开放管理接口、metrics、readiness、MinIO、Python AI、Pi Runtime 或 Go Knowledge MCP。

## 进入与退出条件

只有在用户明确需要公开部署且接受独立环境治理后，才可把本 ADR 从“提案”改为“已接受”。接受前必须补齐实际域名/代理、secret store、备份目标、恢复负责人、日志留存和容量假设。实现阶段必须新增独立部署变更与安全回归；完成后需更新本 ADR 的实际版本、证据路径、已知限制和回滚记录。若任一前置条件无法验证，应保持本机原生交付，不以 fixture 或历史报告替代部署证据。
