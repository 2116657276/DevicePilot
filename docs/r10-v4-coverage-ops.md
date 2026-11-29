# R10 v4 资料覆盖运营闭环

本文说明 R10 v4 的本机、单次、有界资料覆盖流程。v1、v2、v3、Sovol 和 RRF 历史报告不被改写；v4 只保留通过官方来源策略、许可证检查、真实摄取和直接证据门的新增绑定。

## 它解决什么问题

R10 v3 已经证明 18 条 supported 场景可以稳定命中，剩余 32 条是资料覆盖缺口，不应拿相似 chunk 凑成“命中”。v4 将其中 13 条高风险场景放进可审计队列：AI 只能从固定的官方上游仓库、固定路径和固定文本类型中发现候选；候选必须解析为 40 位 commit、内容 SHA-256、明确 SPDX 许可证、适用品牌/型号/固件范围和 local-only 用途。完成摄取后还要通过一次真实 Go 检索和直接证据门，才会绑定为 supported。

v4 会从当前来源快照重新生成 reviewed decision，而不是把 v3 gold 原样迁入；最近一次运行中，v3 的 18 条 supported 只有 3 条仍通过 v4 的直接证据门，另外 15 条变为 `coverage_gap + handoff`。因此 v4 的 3/47 是更严格的独立快照，不是对 v3 18/32 的可比“召回提升”或“覆盖下降”指标；两份报告必须并列保留并注明口径差异。

最近一次真实周期 `20260809T160518Z` 已完成：v4 保留 3 条原有直接证据为 supported，47 条继续 `coverage_gap + handoff`；13 条首轮高风险项均记录为阻塞，未登记未经证据验证的新 revision。最终 60 条评测、1000 次/固件切片性能批次、负向门禁和 citation 校验均通过。详情见 [`report.json`](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json) 与 [`coverage-queue.json`](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/coverage-queue.json)。

```mermaid
flowchart LR
    A[冻结的 v3 60 条场景] --> B[高风险 13 条预评测]
    B --> C{官方白名单候选}
    C -->|无候选/策略拒绝| Q[脱敏 coverage queue]
    C -->|固定 commit + hash + license| D[Go 正式登记与 River 摄取]
    D --> E{真实检索 + 直接证据门}
    E -->|通过| S[v4 supported gold]
    E -->|不通过| Q
    S --> F[v4 全量 60 条 + 性能批次]
```

## 本轮边界

首轮只处理以下 13 个高风险 case：

`r10-marlin-02/03/07/09/10`、`r10-klipper-03/06`、`r10-sovol-02/07/10`、`r10-voron-05/06/09`。

官方来源策略在 [`data/source-registry/official-upstreams.json`](../data/source-registry/official-upstreams.json) 中版本控制。它只允许 CrealityOfficial、MarlinFirmware、Klipper3d 和 VoronDesign 的指定仓库路径；HTML 包装层、浮动分支、二进制和论坛资料会被拒绝。Sovol PDF 可以参与本地 v4 检索，但不通过官方上游发现流程，也不会进入 DeepSeek payload；RRF 继续是 `firmware_ecosystem + reprap_firmware` 的独立本地资料，不绑定品牌或型号。

AI 审核身份是 `local-ai-reviewer-v1`。它由发起本轮的真实管理员幂等创建，不能登录、不能复用人工 reviewer UUID、不能授予 `allow_external_processing=true`。外发许可仍需管理员针对固定 source/revision/hash 单独签署。

## 常用命令

先做不联网、不连接数据库、不写入来源的队列预览：

```bash
make r10-v4-cycle R10_V4_ARGS=--dry-run
```

这会重新生成 v4 种子数据集和脱敏 `coverage-queue.json`。它不会把 gap 变成 supported，也不会代替最终评测。

执行真实的一次有界周期前，先用 `make up` 启动 PostgreSQL、MinIO、AI、Go API、Worker 和网页，并确认 `.env` 中的 `R10_COVERAGE_ACTOR_ID` 或命令行身份是一个真实管理员 UUID：

```bash
R10_COVERAGE_ACTOR_ID="管理员 UUID" make r10-v4-cycle
```

可调参数均有上限：

```bash
R10_COVERAGE_ACTOR_ID="管理员 UUID" \
R10_V4_MAX_CANDIDATES=3 \
R10_V4_MAX_NEW_REVISIONS=16 \
R10_V4_WAIT_SECONDS=180 \
R10_V4_PERFORMANCE_ITERATIONS=1000 \
make r10-v4-cycle
```

周期会在 `eval/reports/generated/r10-open-firmware-v4-coverage-ops/<run-id>/` 写入脱敏的 `report.json`、`ai-review.json`、`coverage-queue.json` 和 `cycle-summary.json`。原始候选与 manifest 工作副本写入被 Git 忽略的 `raw-materials/r10-v4/<run-id>/`；数据库状态只通过既有 Go Application、事务、审计和幂等流程更新。

如果某个候选未通过规则，队列会保留机器可读 blocker，例如：

- `no_allowed_candidate`：没有符合品牌/型号/固件范围的官方候选；
- `awaiting_human_license`：需要真实管理员补充外发或复用许可；
- `rejected_policy`：来源、路径、媒体类型、terms、hash 或范围不合规；
- `no_direct_evidence`：候选存在，但真实检索没有形成直接证据；
- `ingestion_failed`：正式摄取失败；
- `blocked_dependency`：数据库、AI、MinIO、River 或 Worker 依赖不可用。

这些结果都不是“质量失败”。只有直接证据、品牌/型号/固件过滤、层级、版本、citation 和负向安全门全部通过，case 才能升级为 supported；否则继续 `coverage_gap + handoff`，并把最小人工处理项留在队列中。

## 管理员控制台

管理员打开 `/operations` 后可以看到动态的 R10 数据集版本和“高风险覆盖队列”。浏览器只接收 case ID、品牌/型号/固件族、风险、缺失证据类型、候选数、候选 source ID、状态和 blocker code，不接收问题原文、chunk 正文、excerpt、模型输出、报告路径或密钥。点击候选 source ID 只会打开现有来源详情抽屉，重试和撤销仍走既有 Go 审计与幂等接口。

v4 报告或 coverage queue 缺失/损坏时，管理员控制台会回退展示最新可解析的 v3 R10 快照，并把 v4 覆盖队列显示为不可用；不会拼接不同运行的半成品数据。

## 验收口径

```bash
make check
go test -race ./...
cd services/ai && uv run pytest && uv run ruff check app tests
cd ../../apps/web && npm test && npm run build
cd ../.. && make web-e2e-mock
make release-scan
```

真实 v4 周期是显式操作，不属于普通 `make check`，也不由前端刷新触发。已验收的最近周期同时包含 60 条最终报告、13 条队列结果、1000 次/固件切片性能批次和来源审计。后续周期仍必须重复检查这些门禁；不能因为队列从 13 条变成 0 条就跳过 direct evidence、citation 或安全门禁。
