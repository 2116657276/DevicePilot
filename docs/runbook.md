# 本机运行与维护手册

这份手册面向维护者和评测执行者。第一次体验项目请先读 [本机使用指南](user-guide.md)；日常启动只需要 `make up`、`make status` 和 `make down`（默认采用本机原生进程，不自动启动容器；需要独立隔离环境时请使用 [仓库首页的 OrbStack 隔离运行入口](../README.md#orbstack-隔离运行)）。

阅读协议时不要把版本号理解成全局发布号：公开客户端使用 `/v1`；当前在线 Pi 使用 `agent.request.v3` / `agent.result.v3` 和 `/internal/v3/agent/run`；Runtime 的 v2 解码仅保留给旧契约测试；Python 只提供 `/internal/v1/documents/parse`、`/internal/v1/embeddings`；Pi 的知识访问使用 `knowledge.read.v1`。这些契约独立演进，完整定义见 [API 契约](api-contract.md)。

## River 队列切换

关闭旧 API 和入队脚本，并等待旧 Worker 停止领取任务，在途任务完成或退出。执行正常迁移入口，将旧解析任务从 `default` 移到 `knowledge_parse`。迁移 23 保留 ID、状态、尝试次数、计划时间和唯一键。随后启动同一版本的 API 和单个 Worker，确认两条队列都在消费。回退时同样先停入队和 Worker，再按迁移 23 的 Down 段将解析任务移回 `default`，随后启动旧二进制。

`RIVER_MAX_WORKERS` 控制 `default` 附件队列的并发，默认 2。`knowledge_parse` 每个 Worker 进程运行 1 份解析任务。低内存配置使用单个 Worker 和单个 Python 进程。Worker 收到 SIGTERM 后停止领取，给在途任务 30 秒软停窗口，Compose 等待最多 45 秒。解析 HTTP 超时比 job 超时少最多 5 秒，给状态写回留时间。服务过载或超时由 River 重试，输入超限取消该任务。

`DIAGNOSTIC_MAX_CONCURRENT`、`AGENT_MAX_CONCURRENT_RUNS`、`MCP_MAX_CONCURRENT` 和 `MCP_CALLBACK_MAX_CONCURRENT` 默认各为 2，分别约束 Go 诊断、Pi 执行、普通 MCP 请求和经过授权的诊断回调。Go 和 MCP 额度满时返回 429，Pi 返回 503，响应均含 `Retry-After: 1`。额度为进程内上限。解析占用 Python 执行槽时，在线向量请求仍使用 Python 的有界等候和 Go 的文本检索回退。

## 常用命令

| 命令 | 用途 | 是否调用外部模型或写入资料 |
| --- | --- | --- |
| make up | 检查依赖，启动 PostgreSQL、MinIO、Python AI、Go API、Worker 和前端；仅在 `AGENT_ENABLED=true` 时启动 Pi Runtime | 默认不调用 DeepSeek；不发现或摄取资料 |
| make status | 查看托管服务状态 | 否 |
| make restart | 停止后重新启动托管服务 | 不调用 DeepSeek；不发现或摄取资料 |
| make down | 停止本项目启动的进程；只关闭本次脚本自动启动的 PostgreSQL | 否，不删除数据 |
| make doctor | 校验配置（不显示配置值），检查命令、数据库、对象存储和服务状态 | 否 |
| make install-govulncheck | 将固定的 `govulncheck v1.7.0` 安装到被忽略的 `bin/` | 否 |
| make check | Go、OpenAPI、迁移、Python、前端和数据集结构检查；缺少固定漏洞扫描工具时失败 | 否 |
| make local-verify | 完整本机验证：迁移、race、PostgreSQL 集成、R8、发布扫描与 mock/真实 API E2E | 自动使用确定性 Pi Fixture，生成脱敏报告，不调用 DeepSeek |
| make clean | 清理 Python 测试缓存和 Playwright 临时工件 | 不删除原始资料、迁移或当前验收报告 |
| make release-scan | 校验 manifest、许可证元数据、密钥模式与本机配置权限 | 否 |

网页入口为 http://127.0.0.1:18100；Go API 为 18080，Python AI 为 18090，Pi Agent Runtime 为 18110，MinIO 控制台为 19001。运行日志位于被忽略的 data/local/runtime/logs/，评测报告位于 eval/reports/generated/。

## 第一次准备

安装 Go 1.26.11、Python 3.12、uv、Node.js 26/npm、PostgreSQL（带 pgvector）、MinIO、mc 和 curl。复制本机配置并准备 Python 依赖、Pi Runtime 依赖、固定漏洞扫描工具与离线模型：

~~~bash
cp .env.example .env
cd services/ai && uv sync --locked --extra models
cd ../agent-runtime && npm ci
cd ../..
make install-govulncheck
make prepare-model
~~~

.env 是本机私有配置，不能提交。默认 `AGENT_ENABLED=false`、`MCP_ENABLED=false`，普通 `make up` 不启动 Pi，也不要求 DeepSeek Key。若启用 Agent，必须配置 `DEEPSEEK_API_KEY`，`PI_AGENT_SERVICE_URL` 必须是本机 HTTP 地址（示例为 `http://127.0.0.1:18110`），同时必须启用 MCP。`make status` 始终显示 Pi Runtime 状态，即使它按默认配置为 stopped。BGE-M3 固定模型缓存位于被忽略的 data/models/bge-m3/，运行时离线加载，缺失或校验失败时服务必须明确降级，不能使用随机向量代替。

## 服务生命周期与安全边界

make up 只管理本项目启动的本机进程。make down 不删除 PostgreSQL 数据、MinIO 对象、模型缓存、原始资料或历史报告，也不会停止项目外手动启动的同名服务。

Go 是业务事实、资料状态、权限、审计与工单写入的唯一控制面。Python 通过内部协议处理文档与 Embedding，不提供在线 Agent 或 MCP Client。TypeScript Pi Runtime 是唯一在线 Agent，并只调用 Go 的只读 MCP。两个边车都不能连接业务数据库、MinIO 或 Redis。Agent 和 MCP 只读；工单必须经 Go 的确认流程创建。

当 PostgreSQL、MinIO、模型、解析器或外部模型不可用时，正确行为是返回明确依赖错误或人工 handoff。不要直接改数据库状态、删除 River 任务、伪造 citation，或绕过来源审核。

## 资料维护

新资料默认先保存在 data/raw/ 或被忽略的 raw-materials/ 工作目录。进入索引前，每个文件都必须有来源登记：固定 URL/revision、哈希、许可证与 terms、媒体类型、适用品牌/型号/固件、审核状态与外发开关。来源与许可规则见 [数据来源](data-sources.md) 和 [溯源规则](provenance.md)。

已完成审核的本地文件可通过既有 Go 流程登记：

~~~bash
scripts/devicepilot.sh ingest \
  --manifest data/source-registry/example.json \
  --file data/raw/public/example.txt \
  --actor-id "管理员 UUID" \
  --content-type text/plain
~~~

该流程计算并校验哈希，将原件写入 MinIO，再以 PostgreSQL 事务登记 revision、审计和 River 任务。失败 revision 只能用既有 retry/revoke 接口处理。用户资料、内部案例、RRF 和未经批准的资料默认不得外发给 DeepSeek。

## 质量与评测

常规代码检查（结构重构或文档变更后也执行）：

~~~bash
make check
go test -race ./... -count=1
make release-scan
~~~

完整本机质量验证：

~~~bash
make local-verify
~~~

它会临时停止托管 Worker，以避免它改变集成测试中的 revision 状态；随后以确定性 Pi Fixture 启动必要服务，执行迁移、常规检查、race、PostgreSQL 集成、数据集检查、事件验收、发布扫描和前端 mock/真实 API E2E，并在真实附件 E2E 前再启动 Worker。报告保存在 eval/reports/generated/r9-local/。若端口上已有未受本脚本管理的服务，命令会明确失败，避免复用错误的运行模式得到假阳性结果。

R10、Sovol、RRF 与严格 DeepSeek 是相互独立的显式入口：

~~~bash
make r10-v4-cycle R10_V4_ARGS=--dry-run
R10_COVERAGE_ACTOR_ID="管理员 UUID" make r10-v4-cycle
make sovol-pdf-eval
make rrf-eval
make deepseek-quality
~~~

R10 v4 的真实周期会发现受控候选、登记本地资料并重跑评测，因此只有管理员在确认依赖与范围后才能执行。它只处理官方白名单内的固定版本文本，且未通过直接证据门的资料不会成为 active gold。详情见 [R10 v4 资料覆盖运营闭环](r10-v4-coverage-ops.md)。

make deepseek-quality 会先同步已审核的外发治理字段，再启用严格质量模式并运行四条固定问题。外部请求最多包含三段已批准证据、citation 元数据和脱敏问题。未批准资料、用户资料、RRF 和内部案例不能进入请求。普通 make check、make up、网页刷新均不会触发这个流程。

### R12 标杆能力记分卡与结果反馈

R12 的离线评测固定使用 8 条旅程、每条 20 次 Fixture 运行：

~~~bash
make install-govulncheck
make portfolio-quality
make portfolio-quality-real   # 可选；治理或凭据不满足时应如实输出 not_run
~~~

`make portfolio-quality` 的脱敏报告位于 `eval/reports/generated/portfolio-quality/<run-id>/report.json`，只用于冻结控制面质量、边界 handoff 和本机性能观察，不是生产准确率或 SLA。运行前会验证 published release、manifest 和 release case set；报告会记录 release、来源/审核/Embedding、工具、迁移与 payload hash。管理员质量控制台只显示脱敏聚合及可展开的截断 provenance，不显示报告路径或正文。真实抽样必须在干净工作树、完整门禁通过后由明确审核的环境触发；不得通过临时打开外发开关、替换来源 manifest 或伪造报告绕过 `knowledge-egress.v1`。

用户在结果卡选择“已解决 / 继续排查 / 需要人工”后，Go 通过 `PUT /v1/diagnostic-messages/{messageId}/outcome` 做幂等更新。若页面刷新，历史消息会恢复已保存选择；管理员通过 `GET /v1/quality/diagnostic-outcomes` 只看聚合计数。反馈不进入知识库、评测集、manifest 或 release；样本不足会显示“观察数据”。

## 故障处理

| 现象 | 先做什么 | 不应做什么 |
| --- | --- | --- |
| 页面无法访问 | make status，然后 make doctor | 直接删除 pid、数据库或 MinIO 目录 |
| PostgreSQL 不可连接 | 检查 DATABASE_URL；本机 Homebrew 环境可由 make up 尝试启动 | 用测试连接串覆盖持久演示库 |
| 模型或解析失败 | 运行 make prepare-model，检查日志与依赖；按 retry 流程处理 revision | 把失败 revision 直接改为 active |
| 诊断转人工 | 检查是否缺少直接证据、触发危险意图或外部模型发生超时/协议错误 | 强制输出无引用诊断 |
| R10 周期被阻塞 | 查看 coverage-queue.json 的 blocker，按来源规则处理 | 放宽品牌/型号/固件过滤或抓取任意网页 |

## 文档职责

- 用户操作： [本机使用指南](user-guide.md)
- 版本、结果与适用范围见 [版本与实测结果](progress-audit.md)。
- 评测规则： [测试与评测计划](evaluation.md)

历史报告、来源 manifest、迁移和验收文档均为追溯证据，不应删除或以当前指标覆盖。
