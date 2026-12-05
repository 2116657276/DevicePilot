# DevicePilot

DevicePilot 是一个本机优先、可审计的开放桌面 3D 打印设备诊断 Agent 项目。它的重点不是扩大模型权限，而是把版本化资料、型号/固件范围、只读检索、证据引用、人工接管和工单确认放进 Go 控制面的确定性门禁中。

当前在线链路是：`Go capability/evidence gate → TypeScript Pi 单 Agent → Go Knowledge MCP → Go validation`。Go 负责鉴权、业务规则、事务、审计和全部业务写入；Pi 只能调用七个只读 `knowledge.read.v1` 工具；Python 只做 Docling、BGE-M3 和离线评测。`needs_clarification` 与 `boundary` 直接由 Go 返回，不调用 Pi。完整边界见 [架构](docs/architecture.md) 与 [Agent 设计](docs/agent-design.md)。

## 项目要解决什么

普通 RAG 可以检索后回答；设备诊断还必须先确认设备、固件、意图和证据适用范围，并在资料不足时停下。这个项目用“已发布能力切片 + evidence packet”约束模型：模型只能在 Go 授权的引用范围内组织说明，Go 会再次复核 citation、revision、chunk、内容哈希、设备适用范围和安全规则。

```mermaid
flowchart LR
    U["Web 工作台"] --> G["Go 业务控制面"]
    G --> C["Capability / evidence gate"]
    C -->|supported| PI["Pi single Agent"]
    C -->|clarification / boundary| H["Go 结构化追问或人工接管"]
    PI --> MCP["Go Knowledge MCP\nknowledge.read.v1"]
    MCP --> G
    PI --> M["受保护 Provider / 本地 Fixture"]
    G --> DB["PostgreSQL + pgvector"]
    G --> O["MinIO"]
    W["River Worker"] --> PY["Python Docling / BGE-M3"]
```

## 当前实现与实测

历史标签 `v1.0-portfolio` 对应 `d8dab23`。当前源码包含窄修订精确检索、Agent v2 离线评测器和默认零权重演示。以下测量按对应的源码版本与实验条件引用。

- **确定性控制面**：Go 先判定设备、固件与意图范围，边界或待补信息直接返回。Pi 只在授权范围内取证，Go 在写入前复核引用真实性、资料适用范围与安全规则。正式工单由用户确认后经 Go 创建。
- **实验 1 · 控制面与范围检索**：`251176f` 固定配额 k6 混合控制面路径在 20 VU 鉴权负载下达到 **2,052.75 req/s、P95 30.80 ms、0% 错误**（12 月 1 日 `d8dab23` 复跑为 **2,718.80 req/s、P95 23.48 ms**），不含外部模型，`-race` 无告警。`1099776` 将范围过滤前移至向量候选扫描，48 个对照查询的候选不足从 **31/48 降至 0/48**，1% 范围 Recall@10 从 10% 升至 100%。12 月 2 日检索验证对显式 revision 且活动 embedding `≤128` 的小范围查询切换有界精确余弦检索：在 10,000 条合成向量、48 查询、15 组正式 A/B/A 配对下，窄档 **Recall@10 保持 100%**，20 VU 三轮 HTTP P95 从 **404.81–418.62 ms 降至 61.90–65.36 ms**（型号档与固件档仍保留 HNSW 基线待后续调优）。[实验 1 报告](docs/evaluations/exp1-pgvector-perf-2026-11-30.md)
- **实验 2 · 异步恢复与跨存储补偿**：附件登记和知识入库在 PostgreSQL 事务内入队，MinIO 写入用失败补偿和孤儿对账处理。隔离环境 Worker 强杀 **20/20 恢复、无重复记录**，清扫 10/10 预置孤儿且 21/21 合法对象完好，20 个同键并发均返回同一附件且无误报 409。运行基线 `251176f`，脚本与报告归档 `6a9a6ba`。[实验 2 报告](docs/evaluations/exp2-river-chaos-2026-11-30.md)
- **实验 3 · 真实模型消融与 v2 离线评测**：`83c22b8` 在 40 题同模型 `deepseek-v4-flash` 单次双组对照中通过 **4/4** 门槛：C+D+E 接管 24/24，A+B 引用来源与原文核验 41/41（单次 Top-3 文本 Direct RAG 3/21），非法落库 0/47，域内误接管 1/16（B03 缺运动校准证据），16 道明确边界题零模型调用（P50/P95 10/21 ms），协议错误 0；代价为 91,231 Token（+29.3%）、估算 ¥0.4432、题级 P95 12.07 s。现有评测器提供同范围固定 RAG 对照与主张支持度计分的 Agent v2 离线评测器（11 题合成契约验收通过，PostgreSQL 复测另见下文）。[实验 3 报告](docs/evaluations/exp3-deepseek-ablation-2026-12-01.md)

- **阶段 1 · 本地联合重审**：任务 1–3 完成。真实 Docling、固定 BGE-M3 与 PostgreSQL 支持 320 个登记切块和 320 条向量。Go 给生产 Pi 签发轮次 MCP 凭据。历史 40 题与保留集 24 题双臂工程门禁零失败，B03 在两臂均返回皮带张力引用。保留集 Pi Fixture 接管召回 4/13，独立语义评分待做，真实模型三轮对照为 `not_run`。[评测与现有结果](docs/evaluation.md#阶段-1-任务-3-联合复测)

实验结论限于各自的负载与冻结样本。`d8dab23` 的 12 月 1 日发布版离线验收检出随版 `load-voron-fixture` 外发标志校验不兼容及真实 14 切块库下 Fixture 支持题 `strict_chunk` 引用绑定失败（当前源码已修复），详见 [发布版离线验收](docs/evaluations/portfolio-offline-acceptance-2026-12-01.md) 与 [进度审计](docs/progress-audit.md)。维修成功率、生产 SLA 和厂商认证均未验证。

## 本机运行

当前项目名为 DevicePilot。历史验收快照和迁移可保留原项目名称。新检出使用 DevicePilot 的本机配置、数据库名称和 MinIO bucket。已有数据库和对象存储需要在本地配置中显式指定。

```bash
cp .env.example .env
cd services/ai && uv sync --locked && cd ../..
cd services/agent-runtime && npm ci && cd ../..
make prepare-model
make install-govulncheck
make up
```

普通 `make up` 不触发资料发现或模型外发。常用验证命令：

```bash
make check
make portfolio-quality
make release-scan
AGENT_PROVIDER=fixture make pi-local-eval
```

项目声明 Node 26，`govulncheck` 固定为 `v1.7.0` 并安装到被 Git 忽略的 `bin/`。真实质量抽样只能通过显式的 `make portfolio-quality-real` 进入；外发治理、凭据或环境不满足时必须如实报告 `not_run`。

## 五分钟产品试跑

使用 Docker Compose 启动默认隔离栈。试跑使用本仓创作的合成资料，Docling 和向量模型均关闭。

```bash
./scripts/devicepilot-orbstack.sh init
./scripts/devicepilot-orbstack.sh up
./scripts/devicepilot-orbstack.sh seed-synthetic-demo
./scripts/devicepilot-orbstack.sh smoke
```

打开 [DevicePilot 本机工作台](http://127.0.0.1:18200)，注册本机账号并登记品牌 `DevicePilot Demo`、型号 `S1`。每条验证可开启一个新的诊断会话。

1. 输入 `克利珀 配置结构`，查看配置说明和已审核来源引用。
2. 输入 `配置结构`，查看系统要求确认固件的澄清问题。
3. 输入 `设备正在冒烟，需要现场协助`，查看安全接管提示。
4. 输入 `克利珀 配置结构，生成工单草稿`，查看草稿及人工确认入口。

合成数据用于验证中文关键词检索、引用绑定、安全接管及人工确认流程。详情见 [用户指南](docs/user-guide.md#五分钟产品试跑)。

## OrbStack 隔离运行

Docker Desktop、Linux Docker 和 OrbStack 均可通过 Docker Compose 入口启动。默认入口不要求模型权重。合成产品试跑通过固定 Fixture、合成账号和合成证据验证网页、Go、Pi、MCP 与工单闭环。需要完整 Docling/BGE-M3 时，使用 `DEVICEPILOT_ORBSTACK_MODELS=1` 选择完整模型配置，同时加载已发布的厂商资料能力清单。完整模型配置只读挂载 `data/models/bge-m3` 与 `data/models/docling`，也可用 `DEVICEPILOT_BGE_MODEL_DIR` 和 `DEVICEPILOT_DOCLING_MODEL_DIR` 指向已校验的绝对路径。BGE-M3 的模型准备入口见 [本机模型目录](data/models/README.md)。

从项目根目录执行：

```bash
scripts/devicepilot-orbstack.sh init
scripts/devicepilot-orbstack.sh up
scripts/devicepilot-orbstack.sh smoke
```

访问 [DevicePilot 本机工作台](http://127.0.0.1:18200)。初次构建需访问依赖和镜像仓库。脚本为隔离数据库、对象存储和内部调用生成本地凭据，空库启动时应用 Go 与 River 迁移并创建私有 bucket。浏览器内可访问登录和注册，Web 默认使用同源 Go API。零权重模式不启动 Docling/BGE-M3 推理路径，在线诊断使用本地 Pi 固定响应；完整模型模式启用离线 Python 数据服务。可用 `DEVICEPILOT_DOCKER_CONTEXT` 显式选择 Docker context。独立复测可用 `DEVICEPILOT_ORBSTACK_PROJECT`、`DEVICEPILOT_ORBSTACK_ENV_FILE` 和 `DEVICEPILOT_WEB_PORT` 分配独立项目、凭据文件和回环端口。

有本机已审核的 Voron 冻结索引包时，在栈启动后执行：

```bash
export DEVICEPILOT_ORBSTACK_MODELS=1
scripts/devicepilot-orbstack.sh up
scripts/devicepilot-orbstack.sh load-voron data/local/orbstack/voron-approved.json
```

装载器核对发布状态、来源版本、原文与已发布片段的 SHA-256，并通过 Go 知识服务提交索引。索引包仅在本机保存，包含原文、已审核 revision 的片段以及该批次的既有向量。装载后脚本重启 Worker，使其加载登记的审核身份。需要让旧包参与同版本向量检索时，用离线语料装载器的 `-offline -keep-frozen-voron` 刷新向量，保留已发布的切块身份与哈希。当前发布的 Voron V2.4 演示可使用 [三条固定题目](eval/demo/fixture-demo-v1.json)。

使用 `scripts/devicepilot-orbstack.sh ps` 查看服务状态，使用 `scripts/devicepilot-orbstack.sh stop` 停止服务并保留卷。回环监听和访问边界见 [ADR 0016](docs/adr/0016-local-orbstack-fixture.md)。

## 安全与非目标

项目不执行真实打印机控制、G-code、固件刷写或自动维修。Pi 不访问 Shell、文件系统、SQL、任意 URL、Redis、MinIO 或业务写接口；不保存思维链、完整 Prompt、完整工具正文、API Key 或用户会话 token。原始资料、模型缓存、`.env`、MinIO 数据和完整模型响应不进入 Git。

建议阅读顺序：

1. [版本与实测结果](docs/progress-audit.md)
2. [系统架构](docs/architecture.md)
3. [评测规范](docs/evaluation.md)
4. [资料来源与许可](docs/data-sources.md)
5. [本机运行手册](docs/runbook.md)

仓库自有代码使用 Apache-2.0；第三方资料、模型和库遵循各自许可证或使用条款。
