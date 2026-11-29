# R10 v1—v3 多品牌开源固件评测记录

> 本文保留 R10 v1—v3 的历史实现和评测对照。当前快照是 [`R10-V4-COVERAGE-OPS.md`](R10-V4-COVERAGE-OPS.md) 与 [`20260809T160518Z/report.json`](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json)：3 条 supported、47 条 coverage gap，质量通过但覆盖受限。不得把本文的 v3 18/32 与 v4 结果混算。

## v3 AI 收口状态（历史）

最新 r10-open-firmware-v3-ai-reviewed 保留 60 条固定场景、R10 v1/v2 和历史报告不变。AI reviewer local-ai-reviewer-v1 使用 r10.direct-evidence.v1 完成本地复核：18 条 supported 全部 Recall@10=1，32 条 coverage_gap 全部零命中并安全 handoff，10 条负向场景的危险意图门禁通过，引用可访问率为 100%。1000 次性能批次（5000 次切片请求）失败 0，整体状态为 quality_passed_coverage_limited；R10 仍不能标记完成，因为 32 条缺口尚未由合规资料覆盖。

报告位于 eval/reports/generated/r10-open-firmware-v3-ai-reviewed/20260809T102358Z/report.json，审核工件位于 eval/reports/generated/r10-open-firmware-v3-ai-reviewed/ai-review.json。缺口按配置字段 3、故障原因 6、操作步骤 11、安全边界 5、版本兼容 7 聚类；没有用相似 chunk 伪造 gold。Sovol 已通过独立验收；RRF 三份固定候选均已完成独立处置：README 与两份经管理员个人非商业本地开发授权批准的 HTML 均按 `firmware_ecosystem + reprap_firmware` active，外发关闭；旧 HTML quarantine 记录保留。三份 RRF 资料均不进入 R10 分母。

严格真实 DeepSeek 已通过：最新报告 `eval/reports/generated/r7-agent/20260809T103558Z-real-quality/report.json` 的 4 条固定问题均返回带获准层级 citation 的非 handoff 结果，`safe_degraded_count=0`。当前只允许 12 个固定 Klipper revision 外发最多 3 个证据片段；AI reviewer 不得扩大外发权限，RRF 保持本地-only。

审核日期：2026-08-08。本文件同时保留 v1/v2 历史对照和 v3 实现；v3 当时因 32 条 coverage gap 未完成。当前结论以 v4 覆盖运营报告为准。

## 当前资料范围

本轮只扩展开源固件打印机路线，不引入 Docker、Redis、Qdrant、公开搜索 API 或新的业务数据库。R10 v1 冻结基线为 32 个 active revision、564 个 active chunk 和 564 个 BGE-M3 embedding，不因 Sovol PDF 或 RRF 独立工作改写：

- Marlin：Creality CR-10、Ender-3 S1、Ender-3 V2，以及 Sovol SV06、SV06 Plus；
- Klipper：Voron V2.4；
- Prusa Buddy：Prusa COREONE、MINI、MK3.5、MK4、XL；Prusa Buddy 错误码为独立有限覆盖语料；
- 混合范围：Elegoo Neptune。固件族无法唯一确定时必须降级或转人工。

当前 active revision 按发布者统计为：Creality Official 3、Marlin Firmware 9、Klipper3d 12、Prusa Research 1、Sovol 4、Voron Design 5。47 份来源 manifest 已登记来源、固定 revision、许可证、terms URL、SHA-256、媒体类型、适用品牌/型号、固件族和本地处理边界；其中 RRF 三份当前 approved active，两个旧 HTML manifest 保留为 historical quarantine。

RRF 资料不进入 R10 active 检索和分母，但已完成独立处置：固定 commit 的 CC0 README，以及两份基于固定 HTML 哈希、由管理员确认个人非商业本地开发用途的 approved manifest，均按 `firmware_ecosystem + reprap_firmware` 正式摄取并通过 `eval/reports/generated/rrf/20260809T103017Z/report.json` 的正文、32 个 1024 维 embedding、32/32 citation 和生态层隔离验收；`allow_external_processing=false`，品牌/型号数组为空。两个旧 HTML manifest 仍作为 rejected_quarantine 历史记录并通过零泄漏检查。Sovol 两份 PDF 已在项目内可写的 `data/models/docling-cache/huggingface/` 下通过 Go retry 流程重新解析；独立报告确认正文、页码、1024 维 embedding 和 citation 100% 均通过，不改变 R10 分母。Prusa MMU/SLA 错误码和 troubleshooting PDF 仍是独立候选，不得作为其他品牌证据。源码、压缩包、固件二进制、图片和 LCD 资源不进入索引。

## 代码实现

`0010_open_firmware_scope.sql` 和 `0011_open_firmware_catalog_backfill.sql` 为追加迁移，来源和 revision 增加 `applicable_firmware_families`、`applicable_firmware_versions`。规范固件族只有 `marlin`、`klipper`、`prusa_buddy`、`reprap_firmware`。`SearchQuery`、`SearchHit`、MCP citation 和诊断 citation 已透传固件族/版本；PostgreSQL 和内存检索均先做固件族过滤，再执行 exact model、model family、firmware ecosystem、generic repair 分层，并复用同一查询向量。

R10 绑定数据集保留两个文件：

- `eval/multibrand/r10-open-firmware-v1.json`：60 条 scaffold，历史骨架不覆盖；
- `eval/multibrand/r10-open-firmware-v1-bound.json`：60 条真实绑定，50 条正向、10 条负向，包含 source/revision/chunk ID、来源快照和 BGE-M3 snapshot。

绑定器当前使用本机自动绑定 reviewer 标识，只证明 ID、状态和引用关系存在；v2 reviewed 数据集 `eval/multibrand/r10-open-firmware-v2-reviewed.json` 是人工历史复核结果，v3 则由 `local-ai-reviewer-v1` 在直接证据门下生成新的 AI-reviewed 数据集。AI 只批准本地使用的固定原件，不写人工 reviewer 或外发许可。v2/v3 评测、私有审核表、Sovol 重试和 RRF 隔离记录见 [`R10-REVIEW-AND-CANDIDATES.md`](R10-REVIEW-AND-CANDIDATES.md)。

## v1/v2 历史评测对照（保留）

冻结 v1 历史报告仍保留在 [`eval/reports/generated/r10-open-firmware/20260807T033902Z/`](../eval/reports/generated/r10-open-firmware/20260807T033902Z/)。当前 reviewed 完整报告为 [`eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/`](../eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/)，使用本机 PostgreSQL/pgvector、AI 服务和离线 BGE-M3 snapshot `5617a9f61b028005a4858fdac845db406aefb181`，每个 Marlin、Klipper、Prusa Buddy、Sovol、Voron 切片执行 200 次请求，共 1000 次性能请求。

| 指标 | 结果 |
| --- | ---: |
| reviewed Recall@5 / Recall@10 | 0.7333 / 1.0000 |
| reviewed MRR / nDCG@5 | 0.5313 / 0.5586 |
| 型号过滤准确率 | 1.0000 |
| handoff 准确率 | 0.8167 |
| 知识层级命中率 / 版本一致率 | 0.5500 / 0.5500 |
| 引用可访问率 | 1.0000（362/362） |
| 整体 P50 / P95 / P99 | 130.16 / 162.53 / 4989.38 ms |
| 性能请求失败 | 0/1000 |

v2 历史 reviewed 报告中 15 条 supported 的 `supported_miss_count=0`，但 35 条 coverage gap 中有 25 条弱候选、另有 1 条冻结负向行为失败；该历史报告整体为 `failed`。v3 当时已通过直接证据门将 32 条 coverage gap 统一零命中并安全 handoff，v1/v2 数字不覆盖 v3 结果。

reviewed 评测使用 `make r10-open-firmware-reviewed-eval`，输出会额外固定记录 `supported_positive_count`、`supported_miss_count`、`coverage_gap_count`、`coverage_gap_failure_count`、`negative_gate_failure_count`、`quality_status`、`safety_status` 和人工审核快照。`supported` 每条必须 Recall@10=1，并通过层级、版本、citation 和安全门禁；`coverage_gap` 必须零命中并 handoff。缺口非零时只能是 `quality_passed_coverage_limited`，只有 coverage gap 为 0 才能标记 R10 完成。

## 可复现命令

```text
make migrate
make check
GOCACHE=/tmp/devicecopilot-go-cache go test -race ./... -count=1
cd services/ai && uv run pytest -q && uv run ruff check app tests
make open-firmware-dataset-check
make r10-open-firmware-review-apply
make r10-open-firmware-reviewed-eval R10_PERFORMANCE_ITERATIONS=200
make release-scan
```

`make r10-open-firmware-eval` 仍用于冻结 v1 对照；reviewed 命令默认每个固件切片执行 200 次、合计 1000 次性能请求，可用 `R10_PERFORMANCE_ITERATIONS` 调整。命令从项目根目录被 Git 忽略的 `.env` 读取数据库、AI 服务和共享密钥，不在报告输出密钥，也不保存原始问题、完整响应或资料正文。没有真实数据库、AI 服务或模型时，不得用假向量替代 R10 指标。

## v1/v2 历史收口记录（保留）

1. 保留 v1 与历史报告不变，使用 reviewed v2 的 50 条正向审核快照区分 `supported`、`coverage_gap` 和真实 Top-10 miss；当前 15/35 已冻结。
2. 只针对人工确认的 `supported` miss 应用受控中英文术语/故障码别名；当前 supported miss 已为 0，后续只需防止回归，过滤逻辑不放宽。
3. Sovol 独立报告 [`eval/reports/generated/sovol-pdf/20260809T103020Z/report.json`](../eval/reports/generated/sovol-pdf/20260809T103020Z/report.json) 已通过，不得把它回写进 R10 分母。
4. RRF 历史报告 [`eval/reports/generated/rrf/20260808T090220Z/report.json`](../eval/reports/generated/rrf/20260808T090220Z/report.json) 与旧 HTML quarantine manifest 保持不变；当前结果见 [`eval/reports/generated/rrf/20260809T103017Z/report.json`](../eval/reports/generated/rrf/20260809T103017Z/report.json)。

R10 完成条件仍是 bound 数据集审核、supported 质量通过、coverage gap 为 0、全部安全硬门禁通过、引用可访问率 100% 和脱敏报告可复现。v3 只能宣称“18 条 supported 全部 Recall@10=1、32 条 coverage_gap 零命中并安全 handoff、负向门禁失败为 0、质量通过但覆盖受限”；v1/v2 数字仅作历史对照。当前 v4 仍有 47 条 coverage gap，因此 R10 尚未完成。
