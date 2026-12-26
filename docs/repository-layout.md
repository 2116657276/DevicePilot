# 仓库目录与依赖方向

> 当前默认分支为 `main`（已合入原 `low-mem` 分支）。`cmd/` 中仅 `cmd/api`、`cmd/worker`、`cmd/migrate`、`cmd/configcheck` 为核心运行与运维入口；其余 `cmd/eval-*`、`cmd/r10-*`、`cmd/load-voron-fixture` 等为阶段性离线评测、资料审核与回归验证工具，不参与在线请求链路。

当前目录按生产代码、契约、评测资料和本机生成物分区。资料生命周期目录 `data/raw/`、`data/normalized/`、`data/annotations/` 可以保留为空；生产源码目录不再使用无意义的 `.gitkeep`。R11/R12/R13 已在既有分层中完成 capability/evidence gate、单 Agent、质量报告 provenance、结果反馈和管理员质量面板；`apps/web` 是诊断工作台与管理员质量/资料控制台入口。R9 的本机原生入口继续可用。独立的 OrbStack Fixture 入口位于 `deploy/orbstack` 和 `scripts/devicepilot-orbstack.sh`。

```text
api/
├── openapi.yaml
└── mcp/
    └── README.md

cmd/
├── api/
├── ingest/
├── migrate/
├── worker/
├── load-voron-fixture/
├── reconcile-objects/
├── eval-retrieval/
├── eval-agent/
├── eval-r6-agent/
├── eval-r6-demo/
├── eval-r7-gate/
├── eval-multibrand/
├── eval-r7-agent/
├── eval-r8-events/
├── eval-r9-local/
├── eval-portfolio-quality/
├── eval-portfolio-quality-real/
├── eval-capability-release/
├── eval-failure-matrix/
└── retry-knowledge/

internal/
├── domain/
│   ├── capability/       # 版本化能力切片与 manifest 领域校验
│   ├── identity/
│   ├── device/
│   ├── knowledge/
│   ├── diagnosis/
│   ├── attachment/       # 受控文本附件的媒体、状态与对象关联不变量
│   ├── workorder/
│   │   └── collaboration.go
│   └── audit/
├── application/          # 用例、端口、能力解析和设备/工单分页查询
│   ├── service.go        # Service、依赖组装、共享 readiness/审计辅助
│   ├── identity.go       # 注册、登录、认证、登出
│   ├── diagnosis.go      # 设备、诊断会话、历史、消息、结果脱敏和反馈
│   ├── attachment.go     # 附件上传、列表、下载、引用校验和状态处理
│   ├── task.go           # River 低敏任务查询与受控重试
│   └── work_order.go     # 工单查询、确认、协作、状态和维修结果
├── adapters/
│   ├── http/
│   │   ├── server.go         # Server、OpenAPI wrapper 和路由装配
│   │   ├── middleware.go     # 鉴权、上下文、安全响应头、恢复和统一响应
│   │   ├── identity_handlers.go
│   │   ├── diagnosis_handlers.go
│   │   ├── outcome_handlers.go  # 用户三态反馈和管理员聚合
│   │   ├── work_order_handlers.go
│   │   ├── knowledge_handlers.go
│   │   ├── attachment_handlers.go
│   │   ├── task_handlers.go
│   │   ├── types.go          # DTO、分页游标和领域对象转换
│   │   ├── openapi_types.gen.go
│   │   ├── metrics.go
│   │   └── login_rate_limit.go
│   ├── memory/           # 单元测试替身，不是生产事实存储
│   ├── postgres/
│   │   ├── store.go          # 连接生命周期、共享扫描和基础 readiness
│   │   ├── identity.go
│   │   ├── devices.go
│   │   ├── diagnosis.go
│   │   ├── attachments.go
│   │   ├── work_order.go
│   │   └── sqlcgen/      # 当前只生成已登记查询
│   ├── minio/
│   ├── river/
│   ├── ai/
│   ├── capability/       # manifest、来源登记和 R10 快照适配器
│   ├── mcp/             # 默认关闭的只读 Knowledge MCP 适配器
│   └── agent/
├── integration/          # 显式环境变量守护的真实纵向验收
└── platform/

services/ai/
├── pyproject.toml
├── uv.lock
├── README.md
├── app/
│   ├── main.py            # 版本化内部解析 endpoint
│   ├── parsing/
│   └── embeddings/        # BGE-M3 和离线向量任务
└── tests/

services/agent-runtime/
├── package.json / package-lock.json
└── src/                  # 唯一在线 Pi Runtime、协议和只读工具限制

db/migrations/
└── *.sql                  # goose 追加迁移；历史迁移不可删除；0018 诊断附件，0020 幂等预占，0021 检索索引
db/queries/
data/
├── source-registry/
├── fixtures/
├── models/           # 本机 BGE-M3 权重缓存被 Git 忽略
├── local/            # 忽略的 OrbStack 配置、语料及中间制品
├── raw/              # 默认不提交；按 public/private/self-captured/rejected 分类
├── normalized/       # 可重建的文档中间表示
└── annotations/      # 图片、案例和评测标注

eval/
├── capability/
│   └── capability-release-v1.json
├── retrieval/
├── agent/
│   ├── portfolio-quality-v1.json  # R12/R13 Fixture
│   └── real-ablation-v1.json      # 实验 3 冻结题集
├── demo/
│   ├── r6-agent-v1.json
│   ├── r6-2-demo-v1.json       # 历史 R6.2 追溯 fixture
│   └── fixture-demo-v1.json    # 当前本机 Voron Fixture 演示
├── r7/
│   └── prusa-gate-v1.json
├── multibrand/
│   ├── multibrand-v1.json          # 历史 scaffold，保持不变
│   ├── r7-multibrand-v1.json       # 历史 R7 bound/frozen 数据集
│   ├── r10-open-firmware-v1.json       # R10 scaffold
│   └── r10-open-firmware-v1-bound.json # R10 真实 source/revision/chunk 绑定
└── reports/

docs/progress-audit.md         # 发布版本与实验结果
docs/r10-open-firmware.md      # R10 历史资料边界与评测记录
docs/evaluations/              # 实验 1–3 与 2026-08 历史脱敏报告
deploy/orbstack/               # 基础 Compose 与 eval、chaos、ablation 覆盖文件

raw-materials/                  # 被 Git 忽略的本机原始工作副本
├── prusa/buddy/
├── sovol/sv06/
├── sovol/sv06-plus/
├── voron/v2.4/
└── reprapfirmware/duet3d/

apps/web/             # 诊断工作台与管理员质量/资料控制台；React/Vite/Ant Design/TanStack Query
├── src/api/          # OpenAPI 生成类型、轻量 HTTP Client 和诊断 SSE
├── src/app/          # 路由、应用壳与角色导航
├── src/features/     # 认证、诊断、协作、质量概览与来源治理
└── tests/e2e/        # Playwright mock 与真实 API 流程

scripts/
├── devicepilot-demo.sh  # R6.2 本地 Go/Pi/前端 fixture 演示入口
├── devicepilot-local.sh  # R9 本机原生服务生命周期和综合验证入口
├── r7-agent-eval.sh       # R7 隔离端口 Go/Pi Fixture 评测入口
├── eval-hnsw-recall.go    # HNSW 范围过滤召回对照
├── eval-river-chaos.go    # Worker 恢复与对象对账演练
├── eval-exp3-ablation.go  # 40 题双组消融
├── load-exp3-corpus.go    # 授权评测语料装载
└── release-scan.sh        # 来源、许可证元数据和敏感信息发布前扫描
```

生产链路位于 `cmd/api`、`cmd/worker`、`internal/`、`services/agent-runtime` 和 `services/ai/app/`；`cmd/migrate` 只负责显式迁移。评测与资料运营命令集中在 `cmd/eval-*`、`cmd/r10-*`、`cmd/review-source*`、`cmd/retry-knowledge` 及其对应的 `eval/`、`data/source-registry/` 和 `eval/reports/`，不属于在线业务入口。R0–R10 的验收文档、旧评审和历史报告保留在 `docs/` 与 `eval/reports/`，引用时必须以报告日期、数据集和来源快照为准。

当前 `data/normalized/` 和 `data/annotations/` 仅保留目录约定，R1 的中间结果和索引事实实际写入 PostgreSQL/MinIO；本机生成报告写入被忽略的 `eval/reports/generated/`，提交的脱敏报告见 [实验与评测](evaluation.md)。`apps/web` 仍只消费公开 OpenAPI 和诊断 SSE；管理员质量控制台只读取后端筛选后的脱敏快照、release/tool/report 指纹、结果反馈聚合和 River 低敏任务状态，资料管理复用既有 Go 写入流程，不包含工单 WebSocket、附件正文外发或浏览器侧外发审批。R8.1 的数据库增量为 `db/migrations/0008_work_order_collaboration.sql`；批次 A 的附件元数据通过追加迁移写入 PostgreSQL，原件保存在 MinIO；R7 保护性 DeepSeek 观察使用 `eval/reports/generated/r7-agent/` 下的脱敏报告，不能当作模型质量指标。

R5 的确定性 Agent 数据集文件为 `eval/agent/r5-agent-v1.json`，执行入口为 `cmd/eval-agent`/`make r5-agent-eval`；故障和评测规格统一位于 [R5 Agent 评测](r5-agent-evaluation.md) 与 [评测规范](evaluation.md)。生成报告目录位于被 Git 忽略的 `eval/reports/generated/`；报告必须包含规定的脱敏文件，不能用空目录或 `.gitkeep` 宣称评测已完成。
R5 的故障矩阵执行入口为 `cmd/eval-failure-matrix`/`make r5-fault-matrix`；最近一次报告记录 11 项通过、0 项阻塞和 0 项失败，F-01 包含真实 PostgreSQL 事务证据，F-11 包含诊断历史与 SSE 事件恢复证据。
R6.0 的受保护证据入口为 `cmd/eval-r6-agent`/`scripts/devicepilot.sh r6-agent-evidence`，固定数据为 `eval/demo/r6-agent-v1.json`。`make demo` 的当前真实 API 验收为 `make demo-eval`，固定数据为 `eval/demo/fixture-demo-v1.json`，它复用 R6.2 的三类受控旅程并绑定当前 R10 已发布 Voron 范围；历史 `eval/demo/r6-2-demo-v1.json` 和 `make r6-demo-eval` 保留用于追溯。两类报告只保存脱敏摘要，真实账号、令牌、确认令牌、模型请求正文和原始资料不进入报告。
R7 的候选门禁入口为 `cmd/eval-r7-gate`/`make r7-gate`，固定数据为 `eval/r7/prusa-gate-v1.json`；它只做本地 manifest、原件哈希和品牌隔离预检，不写活动索引。`make r7-ready-check` 只有在人工审核字段和许可证条件完成后才允许通过。

R7 多品牌技术底座的目录检查入口为 `cmd/eval-multibrand`/`make multibrand-dataset-check`，历史 scaffold 为 `eval/multibrand/multibrand-v1.json`，真实 bound/frozen 数据为 `eval/multibrand/r7-multibrand-v1.json`。`make r7-multibrand-eval` 执行真实 PostgreSQL/pgvector 检索并生成脱敏报告；`cmd/eval-r7-agent`/`make r7-agent-eval` 执行跨进程确定性 Go→Pi→MCP 场景，`make pi-local-eval` 执行 15 条简单题、15 条复杂题和 10 条安全题的固定路由集；`make r7-agent-protected` 仍是显式受保护的历史 DeepSeek 抽样入口。R7 报告只保存 ID、哈希、指标和错误分类；真实模型抽样标为 observation-only，不保存原始问题、完整响应、令牌或模型思维过程。

## 文件生命周期

| 类别 | 目录/文件 | 是否提交 | 清理规则 |
| --- | --- | --- | --- |
| 业务源码和测试 | `cmd/`、`internal/`、`services/ai/app/`、`services/ai/tests/` | 是 | 通过测试和引用审计后再删除 |
| 契约和迁移 | `api/`、`db/migrations/`、`db/queries/` | 是 | 迁移只追加；历史契约和迁移不删除 |
| 来源登记 | `data/source-registry/` | 是 | 保留 approved、pending 和历史 revision，撤销通过状态表达 |
| 原始资料 | `data/raw/`、`raw-materials/`、MinIO | 否 | 按许可证和保留策略处理，不能用 Git 清理替代审核 |
| 模型缓存 | `data/models/bge-m3/` | 否 | 由 `prepare-model` 重建；不得上传 MinIO 或报告 |
| 评测数据和摘要 | `eval/retrieval/`、`eval/agent/`、`eval/reports/README.md`、`docs/r5-agent-evaluation.md`、`docs/evaluation.md`、`docs/progress-audit.md` | 是 | 冻结数据集、报告格式和实验结果 |
| 生成报告 | `eval/reports/generated/` | 否 | 只保留当前认可报告，旧 run 先在进度文档记录后再清理 |
| 本地生成物 | `__pycache__/`、`.pytest_cache/`、`.ruff_cache/`、日志 | 否 | 使用 `make clean-python` 或按范围删除，不影响源码和锁文件 |

当前保留的空目录只有资料生命周期边界：`data/raw/`、`data/normalized/` 和 `data/annotations/`。HTTP adapter 内的 SSE handler 已承担 R8.2 事件补偿，不存在独立的实时适配器目录；Python 也不再保留 provider 占位目录，在线 Agent 只位于 `services/agent-runtime`。`cmd/eval-r8-events` 负责生成脱敏验收报告，`cmd/eval-r9-local` 负责汇总本机数据规模和性能证据。

## Go 分层职责

`cmd/api`、`cmd/migrate` 和 `cmd/worker` 只负责组装配置、依赖和生命周期；不能放业务规则。`internal/domain` 使用纯 Go 表达不变量、值对象、状态转移和领域错误。`internal/application` 编排用例、事务和端口；它可以依赖 Domain，但不能依赖具体数据库或模型 SDK。`internal/adapters/memory` 只用于单元测试和 HTTP 纵向替身，不得用于生产。`internal/adapters` 实现端口，按外部边界分为 HTTP（含 SSE）、PostgreSQL、MinIO、River、AI、MCP 和 Agent。`internal/platform` 放配置、日志、时钟、随机 ID、trace 和运行时工具。

数据库迁移通过 `cmd/migrate` 显式执行，SQL 来源在 `db/queries`，数据库适配器只使用参数化 PostgreSQL 查询；当前 sqlc 已生成基础身份查询，其余领域查询仍在 adapter 内以参数化 SQL 实现，下一阶段继续收敛到生成代码。OpenAPI 模型和 server interface 已由 oapi-codegen 生成并接入 HTTP adapter，少量手写 DTO 仅负责兼容领域值与公开 JSON；生成代码不能被领域层导入。

## Python 分层职责

`services/agent-runtime` 放唯一在线 Pi 单 Agent、官方 TypeScript MCP Client、结构化协议和执行限制；`services/ai` 只保留 `app/parsing` 的 Docling 文档处理中间表示、`app/embeddings` 的 BGE-M3 适配和离线数据任务。Python 服务没有在线 Agent/MCP 子包，也不连接正式业务数据库。历史 PydanticAI 结果只以脱敏报告形式保存，不构成第二套 Runtime。

## 依赖规则

依赖关系固定为：

```text
HTTP / MCP / Worker
        ↓
Application
        ↓
Domain
        ↓
Adapters / Platform
```

更准确地说，Domain 和 Application 定义端口，Adapters 实现端口；“向下”表示调用方向，不表示领域层依赖基础设施。跨模块调用必须经由 Application 用例或公开的领域接口，不能绕过边界访问另一个模块的表。

## 生成文件和数据文件

OpenAPI、sqlc、oapi-codegen 和评测报告的生成物要标注生成来源、版本和命令。原始资料放在 `data/raw/` 或 MinIO，模型权重放在被忽略的 `data/models/`，默认都不提交；仓库只提交来源登记、哈希、少量许可明确的夹具和脱敏评测样本。
