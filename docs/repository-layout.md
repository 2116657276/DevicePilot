# 仓库目录与依赖方向

首版固定使用以下目录。只有确实承担后续边界的空目录才保留 `.gitkeep`；已经有源码的目录不保留冗余占位文件。后端 R5 门禁、R6.1 历史最小前端、R6.2 可复现演示、R7.1—R7.4 确定性范围、R8.1 协作业务和 R8.2 事件补偿已完成；`apps/web` 已重构为诊断工作台与管理员质量/资料控制台入口。R9 采用本机原生交付，不引入 Docker Compose。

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
├── eval-retrieval/
├── eval-agent/
├── eval-r6-agent/
├── eval-r6-demo/
├── eval-r7-gate/
├── eval-multibrand/
├── eval-r7-agent/
├── eval-r8-events/
├── eval-r9-local/
├── eval-failure-matrix/
└── retry-knowledge/

internal/
├── domain/
│   ├── identity/
│   ├── device/
│   ├── knowledge/
│   ├── diagnosis/
│   ├── workorder/
│   │   └── collaboration.go
│   └── audit/
├── application/          # 用例、端口和设备/工单分页查询
├── adapters/
│   ├── http/
│   │   ├── openapi_types.gen.go
│   │   ├── metrics.go
│   │   └── login_rate_limit.go
│   ├── memory/           # 单元测试替身，不是生产事实存储
│   ├── postgres/
│   │   └── sqlcgen/      # 当前只生成已登记查询
│   ├── minio/
│   ├── river/
│   ├── ai/
│   ├── mcp/             # 默认关闭的只读 Knowledge MCP 适配器
│   ├── agent/
│   └── realtime/
├── integration/          # 显式环境变量守护的真实纵向验收
└── platform/

services/ai/
├── pyproject.toml
├── uv.lock
├── README.md
├── app/
│   ├── main.py            # 版本化内部解析 endpoint
│   ├── agent/
│   ├── mcp/
│   ├── parsing/
│   ├── embeddings/
│   └── providers/
└── tests/

db/migrations/
├── 0010_open_firmware_scope.sql
└── 0011_open_firmware_catalog_backfill.sql
db/queries/
data/
├── source-registry/
├── fixtures/
├── models/           # 被 Git 忽略；本机 BGE-M3 权重缓存
├── raw/              # 默认不提交；按 public/private/self-captured/rejected 分类
├── normalized/       # 可重建的文档中间表示
└── annotations/      # 图片、案例和评测标注

eval/
├── retrieval/
├── agent/
├── demo/
│   ├── r6-agent-v1.json
│   └── r6-2-demo-v1.json
├── r7/
│   └── prusa-gate-v1.json
├── multibrand/
│   ├── multibrand-v1.json          # 历史 scaffold，保持不变
│   ├── r7-multibrand-v1.json       # 历史 R7 bound/frozen 数据集
│   ├── r10-open-firmware-v1.json       # R10 scaffold
│   └── r10-open-firmware-v1-bound.json # R10 真实 source/revision/chunk 绑定
└── reports/

docs/r10-open-firmware.md      # R10 资料边界、评测指标和后续收口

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
├── devicecopilot-demo.sh  # R6.2 本地 Go/Python/前端 fixture 演示入口
├── devicecopilot-local.sh  # R9 本机原生服务生命周期和综合验证入口
├── r7-agent-eval.sh       # R7 隔离端口 Go/Python fixture 评测入口
└── release-scan.sh        # 来源、许可证元数据和敏感信息发布前扫描
```

当前 `data/normalized/` 和 `data/annotations/` 仅保留目录约定，R1 的中间结果和索引事实实际写入 PostgreSQL/MinIO；持久评测报告位于被忽略的 `eval/reports/generated/`。`apps/web` 仍只消费公开 OpenAPI 和诊断 SSE；管理员质量控制台只读取后端筛选后的脱敏快照，资料管理复用既有 Go 写入流程，不包含工单 WebSocket、附件或浏览器侧外发审批。R8.1 的数据库增量为 `db/migrations/0008_work_order_collaboration.sql`；R7 保护性 DeepSeek 观察使用 `eval/reports/generated/r7-agent/` 下的脱敏报告，不能当作模型质量指标。

R5 的确定性 Agent 数据集文件为 `eval/agent/r5-agent-v1.json`，执行入口为 `cmd/eval-agent`/`make r5-agent-eval`；故障和评测规格分别位于 [`docs/r5-agent-evaluation.md`](r5-agent-evaluation.md) 与 [`docs/failure-matrix.md`](failure-matrix.md)。生成报告目录位于被 Git 忽略的 `eval/reports/generated/`；报告必须包含规定的脱敏文件，不能用空目录或 `.gitkeep` 宣称评测已完成。
R5 的故障矩阵执行入口为 `cmd/eval-failure-matrix`/`make r5-fault-matrix`；最近一次报告记录 11 项通过、0 项阻塞和 0 项失败，F-01 包含真实 PostgreSQL 事务证据，F-11 包含诊断历史与 SSE 事件恢复证据。
R6.0 的受保护证据入口为 `cmd/eval-r6-agent`/`scripts/devicecopilot.sh r6-agent-evidence`，固定数据为 `eval/demo/r6-agent-v1.json`；R6.2 的本地演示入口为 `make demo`，真实 API 验收为 `make demo-eval`，固定数据为 `eval/demo/r6-2-demo-v1.json`。两类报告只保存脱敏摘要，真实账号、令牌、确认令牌、模型请求正文和原始资料不进入报告。
R7 的候选门禁入口为 `cmd/eval-r7-gate`/`make r7-gate`，固定数据为 `eval/r7/prusa-gate-v1.json`；它只做本地 manifest、原件哈希和品牌隔离预检，不写活动索引。`make r7-ready-check` 只有在人工审核字段和许可证条件完成后才允许通过。

R7 多品牌技术底座的目录检查入口为 `cmd/eval-multibrand`/`make multibrand-dataset-check`，历史 scaffold 为 `eval/multibrand/multibrand-v1.json`，真实 bound/frozen 数据为 `eval/multibrand/r7-multibrand-v1.json`。`make r7-multibrand-eval` 执行真实 PostgreSQL/pgvector 检索并生成脱敏报告；`cmd/eval-r7-agent`/`make r7-agent-eval` 执行跨进程确定性 Agent 场景，`make r7-agent-protected` 执行受保护的真实 DeepSeek 安全抽样。R7 报告只保存 ID、哈希、指标和错误分类；真实模型抽样标为 observation-only，不保存原始问题、完整响应、令牌或模型思维过程。

## 文件生命周期

| 类别 | 目录/文件 | 是否提交 | 清理规则 |
| --- | --- | --- | --- |
| 业务源码和测试 | `cmd/`、`internal/`、`services/ai/app/`、`services/ai/tests/` | 是 | 通过测试和引用审计后再删除 |
| 契约和迁移 | `api/`、`db/migrations/`、`db/queries/` | 是 | 迁移只追加；历史契约和迁移不删除 |
| 来源登记 | `data/source-registry/` | 是 | 保留 approved、pending 和历史 revision，撤销通过状态表达 |
| 原始资料 | `data/raw/`、`raw-materials/`、MinIO | 否 | 按许可证和保留策略处理，不能用 Git 清理替代审核 |
| 模型缓存 | `data/models/bge-m3/` | 否 | 由 `prepare-model` 重建；不得上传 MinIO 或报告 |
| 评测数据和摘要 | `eval/retrieval/`、`eval/agent/`、`eval/reports/README.md`、`docs/r5-agent-evaluation.md`、`docs/failure-matrix.md`、`docs/current-priorities.md`、`docs/resume-project-review.md` | 是 | 冻结数据集、报告格式、当前优先级和简历口径保留 |
| 生成报告 | `eval/reports/generated/` | 否 | 只保留当前认可报告，旧 run 先在进度文档记录后再清理 |
| 本地生成物 | `__pycache__/`、`.pytest_cache/`、`.ruff_cache/`、日志 | 否 | 使用 `make clean-python` 或按范围删除，不影响源码和锁文件 |

当前保留的空目录只有后续能力边界：`data/raw/`、`data/normalized/`、`data/annotations/`、`internal/adapters/realtime/` 和 `services/ai/app/providers/`。它们没有运行时代码，不能被误认为功能已经实现。R8.2 已在现有 HTTP adapter、Application、内存/PostgreSQL Store 和前端 API Client 中完成事件补偿，没有新增 WebSocket 或实时适配器代码；`cmd/eval-r8-events` 负责生成脱敏验收报告，`cmd/eval-r9-local` 负责汇总本机数据规模和性能证据。

## Go 分层职责

`cmd/api`、`cmd/migrate` 和 `cmd/worker` 只负责组装配置、依赖和生命周期；不能放业务规则。`internal/domain` 使用纯 Go 表达不变量、值对象、状态转移和领域错误。`internal/application` 编排用例、事务和端口；它可以依赖 Domain，但不能依赖具体数据库或模型 SDK。`internal/adapters/memory` 只用于单元测试和 HTTP 纵向替身，不得用于生产。`internal/adapters` 实现端口，按外部边界分为 HTTP、PostgreSQL、MinIO、River、AI 和实时通道。`internal/platform` 放配置、日志、时钟、随机 ID、trace 和运行时工具。

数据库迁移通过 `cmd/migrate` 显式执行，SQL 来源在 `db/queries`，数据库适配器只使用参数化 PostgreSQL 查询；当前 sqlc 已生成基础身份查询，其余领域查询仍在 adapter 内以参数化 SQL 实现，下一阶段继续收敛到生成代码。OpenAPI 模型和 server interface 已由 oapi-codegen 生成并接入 HTTP adapter，少量手写 DTO 仅负责兼容领域值与公开 JSON；生成代码不能被领域层导入。

## Python 分层职责

`app/agent` 放 PydanticAI Agent、结构化输出和执行限制；`app/mcp` 放只读 Knowledge MCP 客户端和工具 Schema；`app/parsing` 放 Docling、文本质量门禁和中间表示；`app/embeddings` 放 BGE-M3 等 Embedding 适配；`app/providers` 放 DeepSeek、Unlimited-OCR 和其他外部服务适配。Python 测试使用假 MCP、假模型和固定文档，不连接正式业务数据库。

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
