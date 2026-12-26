# DevicePilot

DevicePilot 是一个以 Go 控制面为主导的 3D 打印设备诊断与工单工作流后端（Go `1.26.12` / Chi v5 / `pgx/v5` / PostgreSQL 17 / River / MinIO）。核心业务聚焦设备访问权限校验、确定性诊断门禁、工单两阶段确认、并发上传幂等与同事务异步入队；仓库同时包含扩展的离线文档解析（Python Docling / BGE-M3）与受控只读诊断 Agent（TypeScript Pi / Knowledge MCP）模块。

## Go 核心业务后端与源码导航

| 核心模块 | 实现机制 | 关键源码路径 |
| --- | --- | --- |
| **工单两阶段确认与幂等回放** | 校验设备权限与草稿摘要；事务内 `FOR UPDATE OF wo` 锁定工单并校验一次性确认令牌过期与消费状态，限制同一授权仅消费一次，同幂等键同载荷重试复用成功响应 | [work_order.go](internal/adapters/postgres/work_order.go)、[work_order.go（用例层）](internal/application/work_order.go)、[work_order_handlers.go](internal/adapters/http/work_order_handlers.go) |
| **并发上传幂等与 River 同事务入队** | 显式事务内按 `(actor, action, idempotency_key)` 加 PostgreSQL 事务级咨询锁串行登记，结合上传预留表与 `idempotency_records` 实现同键并发去重，附件记录与 River 任务在同一事务中原子提交 | [attachments.go](internal/adapters/postgres/attachments.go)、[client.go（River）](internal/adapters/river/client.go)、[attachment_jobs.go](internal/application/attachment_jobs.go)、[attachment_handlers.go](internal/adapters/http/attachment_handlers.go) |
| **并发控制与真实依赖回归测试** | 覆盖 20 并发同键工单确认重放、工单状态变更行锁串行化、并发上传附件/任务/对象净增校验与 River 队列排空 | [work_order_concurrency_test.go](internal/adapters/postgres/work_order_concurrency_test.go)、[d0_concurrency_test.go](internal/adapters/postgres/d0_concurrency_test.go)、[diagnostic_attachments_test.go](internal/integration/diagnostic_attachments_test.go) |

## 系统拓扑与边界

```mermaid
flowchart LR
    U["Web 工作台"] --> G["Go 业务控制面（Chi / pgx）"]
    G --> DB["PostgreSQL 17（业务事务 / 咨询锁 / River / pgvector）"]
    G --> O["MinIO（附件与资料对象）"]
    W["River Worker"] --> PY["Python 离线解析（扩展模块）"]
    G -->|supported| PI["Pi 只读 Agent（扩展模块）"]
    PI --> MCP["Go 只读 Knowledge MCP"]
    MCP --> G
```

- **写入归属**：Go 独占鉴权、设备范围门禁、工单状态机、审计日志、幂等回执与全部 PostgreSQL/MinIO 写入。
- **扩展模块边界**：TypeScript Pi 仅能通过只读 `knowledge.read.v1` MCP 工具取证；Python 仅负责离线 Docling 解析与 BGE-M3 向量化。`needs_clarification` 与 `boundary` 由 Go 直接返回，不调用模型。
- **安全与非目标**：不执行真实打印机控制、G-code、固件刷写或自动维修；不保存思维链、完整 Prompt 或用户会话凭证。

## 当前基线与核心验证

当前默认分支 `main` 对应 `v1.2-low-mem`（已合并原 `low-mem` 分支的并发加固、流式上传与低内存基线）：

- **并发与事务回归**：在真实 PostgreSQL 17 上运行 `go test -race` 通过全部工单行锁、租约围栏、20 并发同键确认重放、附件上传幂等（20 并发全返回 HTTP 202，共用同一附件 ID，附件记录、River 任务与存储对象各净增 1 个）及 River 队列排空验证。详见 [低内存与并发集成基线（2026-12-16）](docs/evaluations/low-mem-baseline-2026-12-16.md) 与 [River 异步恢复与并发上传实测](docs/evaluations/exp2-river-chaos-2026-11-30.md)。
- **历史阶段实测**：完整控制面压测、过滤检索与真实模型消融记录按对应 Git SHA 归档于 [版本与实测结果](docs/progress-audit.md) 与 [评测规范](docs/evaluation.md)，不跨版本混拼指标。

## 快速运行与验证

### 1. 五分钟合成栈试跑（Docker Compose，零模型权重）

```bash
./scripts/devicepilot-orbstack.sh init
./scripts/devicepilot-orbstack.sh up
./scripts/devicepilot-orbstack.sh seed-synthetic-demo
./scripts/devicepilot-orbstack.sh smoke
```

启动后访问 [DevicePilot 本机工作台](http://127.0.0.1:18200)（默认零权重模式不启动 Python 模型服务，详见 [用户指南](docs/user-guide.md#五分钟产品试跑) 与 [ADR 0016](docs/adr/0016-local-orbstack-fixture.md)）。需要加载本地模型时参考 [本机模型目录](data/models/README.md) 与 [三条固定题目](eval/demo/fixture-demo-v1.json)。

### 2. 本机开发与门禁校验

```bash
cp .env.example .env
make check
make release-scan
```

项目声明 Node 26，`govulncheck` 固定为 `v1.7.0`（通过 `make install-govulncheck` 安装至被忽略的 `bin/`）。详细多服务配置见 [本机运行手册](docs/runbook.md)。

## 文档导航

### 核心设计文档
- [系统架构](docs/architecture.md) · [仓库目录与依赖方向](docs/repository-layout.md)
- [工单状态机与审批](docs/workflow-and-approval.md) · [数据库设计](docs/database.md) · [API 契约](docs/api-contract.md) · [安全与审计](docs/security-and-audit.md)
- [本机使用指南](docs/user-guide.md) · [本机运行手册](docs/runbook.md)

### 历史实测与阶段归档
- [版本与实测结果](docs/progress-audit.md) · [低内存与并发集成基线（2026-12-16）](docs/evaluations/low-mem-baseline-2026-12-16.md)
- [实验 1 · 控制面与范围检索](docs/evaluations/exp1-pgvector-perf-2026-11-30.md) · [实验 2 · River 与上传幂等](docs/evaluations/exp2-river-chaos-2026-11-30.md) · [实验 3 · 模型消融](docs/evaluations/exp3-deepseek-ablation-2026-12-01.md)
- [Agent 设计](docs/agent-design.md) · [评测规范](docs/evaluation.md) · [资料来源与许可](docs/data-sources.md) · [历史路线图归档（2026-08）](docs/roadmap.md)

仓库自有代码使用 Apache-2.0；第三方资料、模型和库遵循各自许可证或使用条款。
