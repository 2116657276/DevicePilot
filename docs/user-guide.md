# DeviceCopilot 本机使用指南

这份文档面向第一次运行项目的用户。项目采用本机原生进程，不需要 Docker；`make up` 负责检查并启动依赖、后端和前端，完成后自动打开网页。

## 第一次准备

请先准备 Go、Python 3.12、uv、Node.js/npm、PostgreSQL（启用 pgvector）、MinIO、`mc` 和 `curl`。macOS 用户可以使用 Homebrew 安装本机依赖。进入项目目录后执行：

```bash
cp .env.example .env
cd services/ai && uv sync --locked
cd ../..
make prepare-model
```

然后编辑 `.env`，至少确认 `DATABASE_URL`、MinIO 配置、`INTERNAL_SHARED_SECRET`、`DEEPSEEK_API_KEY` 和 `DEEPSEEK_MODEL`。如果暂时只体验本地诊断页面，DeepSeek 相关配置可以留空；普通启动不会调用外部模型。

## 日常启动与关闭

```bash
make up       # 检查依赖，必要时启动本机 PostgreSQL、MinIO、AI、Go、Worker 和前端，并打开网页
make status   # 查看服务状态；不会显示密钥
make restart  # 关闭后重新启动
make down     # 关闭本项目启动的进程；只关闭本次由脚本自动启动的 PostgreSQL
```

网页默认地址是 <http://127.0.0.1:18100>。Go API 使用 18080，Python AI 使用 18090，MinIO 控制台使用 19001。`make down` 不会删除数据库、MinIO 对象、模型缓存或评测报告，也不会停止用户在项目外手动启动的同名服务。

如果启动失败，先执行：

```bash
make doctor
```

它会列出缺少的命令、PostgreSQL 连接状态和已运行服务。项目不会在启动过程中偷偷下载依赖；缺少 `minio`、`mc`、Node 依赖或模型时，请按提示完成安装或准备后再次执行 `make up`。

## 运行质量验证

常规代码检查不会访问 DeepSeek：

```bash
make check
```

如果要执行真实的 DeepSeek 严格质量场景，使用：

```bash
make deepseek-quality
```

该命令会先通过 Go 管理员治理流程同步 12 个固定、已审核且允许受控外发的 Klipper revision，再重启严格质量模式并运行 4 条固定设备问题。外部请求只包含本地 MCP 已签发批准标记的最多 3 个证据片段、引用信息和脱敏评测问题；RRF、用户上传资料、内部案例和未批准来源不会进入请求。结果保存为脱敏报告，命令返回非零表示质量门禁没有通过。

也可以分开执行：

```bash
make allow-deepseek  # 只同步固定来源的外发治理字段，不重新摄取资料
make quality-up      # 启动严格 DeepSeek 质量模式，不自动修改来源治理
make r7-agent-real-quality
```

R10、RRF 和 Sovol 是相互独立的验证入口。v3 命令只用于复现历史快照；当前 v4 覆盖周期的 dry-run 与显式执行方式见下方：

```bash
make r10-open-firmware-v3-eval  # 历史 v3 快照复现，不是当前状态
make rrf-eval
make sovol-pdf-eval
make local-verify
make release-scan
```

R10 的 `quality_passed_coverage_limited` 表示已确认的 supported 场景质量通过，但仍有资料覆盖缺口；RRF 和 Sovol 的结果不改变 R10 评测分母。

如果要运行一次有界的 R10 v4 资料覆盖周期，先用 dry-run 查看 13 条高风险队列，不会联网、连接数据库或写来源：

```bash
make r10-v4-cycle R10_V4_ARGS=--dry-run
```

确认本机依赖已启动、`.env` 中配置了真实管理员 UUID 后，再显式运行真实周期：

```bash
R10_COVERAGE_ACTOR_ID="管理员 UUID" make r10-v4-cycle
```

v4 只从官方白名单发现固定 commit 的文本资料，最多每个缺口 3 个候选、每轮最多登记 16 个新 revision；未通过直接证据门的资料不会进入 active gold。完整约束、队列 blocker 和审计产物见 [`docs/r10-v4-coverage-ops.md`](r10-v4-coverage-ops.md)。

## 网页入口

登录后，普通用户进入诊断工作台，可以登记设备、提问、查看引用、转人工并处理自己的工单。客服、工程师和管理员额外可以打开“客服队列”，按队列范围、状态、优先级和负责人筛选工单，并在详情中完成既有的分派、状态流转、评论/内部备注和维修结果操作。管理员还可以打开“质量与资料控制台”，查看脱敏的 R10、RRF、Sovol 和严格 Agent 快照，以及上传、重试或撤销资料 revision。质量控制台只读取已有报告，不会从网页触发评测、Docling 解析、DeepSeek 调用或外发许可批准。

## 常见问题

- 页面打不开：执行 `make status`；如果前端依赖未安装，先在 `apps/web` 执行 `npm ci`，再执行 `make up`。
- PostgreSQL 不可用：执行 `make doctor`。当 `DATABASE_URL` 指向本机且已安装 Homebrew PostgreSQL 时，`make up` 会尝试自动启动它；远程数据库需要手动保证可连接。
- 诊断返回人工接管：这通常表示没有合规直接证据、模型超时、JSON 协议错误或安全规则触发，不代表系统伪造了一个答案。查看最新脱敏报告和本机日志即可。
- DeepSeek 未启动：确认 `.env` 中的 API key、模型名和 `INTERNAL_SHARED_SECRET` 已配置，然后重新执行 `make deepseek-quality`。

本机运行日志位于被忽略的 `data/local/runtime/logs/`，评测报告位于 `eval/reports/generated/`。请不要把 `.env`、API key、完整原始资料或模型缓存提交到仓库。
