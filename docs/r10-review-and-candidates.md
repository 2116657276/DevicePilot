# R10 复核、PDF 与候选资料隔离

> 本文记录 v2/v3 复核与独立资料处置的历史边界。当前 R10 状态以 [`R10-V4-COVERAGE-OPS.md`](R10-V4-COVERAGE-OPS.md) 为准。

## v3 结论（历史）

AI 优先的 v3 复核已经生成新的 r10-open-firmware-v3-ai-reviewed.json，不修改 v1/v2。18 条可直接支持的问题全部命中 Top-10，32 条资料缺口全部保持空证据并转人工，负向危险意图门禁为 0 失败。正确表述是“质量通过但覆盖受限”，不是 R10 已完成；缺口需要新增合规上游资料或人工确认授权。

RRF 三份固定候选已完成独立处置：固定 commit 的 CC0 README 保持 active；两份 HTML 快照在项目管理员明确确认“个人非商业开发使用”后，按新的 source/revision/hash 完成管理员用途审核、正式摄取和解析。三份资料均只按 `firmware_ecosystem + reprap_firmware` 使用，品牌/型号为空，`allow_external_processing=false`。最新独立报告为 `eval/reports/generated/rrf/20260809T103017Z/report.json`；两个旧 HTML manifest 和旧报告仍作为历史 quarantine 证据保留。

本文件记录 R10 收口时的三个独立边界：正向场景人工复核、Sovol PDF 重试，以及 RepRapFirmware（RRF）候选资料审核。R10 v1 绑定数据集和历史报告保持冻结，不因复核而覆盖或重写。

## 正向场景复核

`eval/multibrand/r10-open-firmware-v1-bound.json` 仍是冻结基线。复核工作流生成被忽略的本机模板和审核表，最终提交的数据集为 `eval/multibrand/r10-open-firmware-v2-reviewed.json`：

```text
make r10-open-firmware-review-template
make r10-open-firmware-review-sheet \
  R10_REVIEW_REPORT=eval/reports/generated/r10-open-firmware/20260807T033902Z/report.json
```

审核表包含问题、自动候选和上一份报告返回的 chunk ID、chunk 正文、章节、页码、source/revision/layer、revision hash 和 chunk hash，只应保存在本机 `eval/reports/generated/`，不得提交或外发。人工将模板升级为 `r10-open-firmware-v2`；当前 reviewer `a6094f4c-654b-4dba-afaf-ce26dc3761d5` 已对 50 条正向场景完成一次复核，UTC 时间写入决策文件。每个正向场景只能写入：

- `decision=supported`：填写直接支持问题的 active、approved chunk、对齐的 `expected_chunk_hashes`、source/revision/layer、`reviewer=a6094f4c-654b-4dba-afaf-ce26dc3761d5`、UTC `reviewed_at` 和简短 `review_basis`；
- `decision=coverage_gap`：清空所有 expected source/revision/chunk/layer/hash，设置 `expected_empty=true`、`expected_handoff=true`，并保留审核依据；不能以相似资料凑命中。

评测器只接受 `review_status=human_reviewed` 的 v2 bound 数据集。它会重新检查 gold chunk 是否属于 approved active revision、固件范围是否匹配、chunk hash 是否一致，并把 `supported_positive_count`、`supported_miss_count`、`coverage_gap_count`、`coverage_gap_failure_count`、`negative_gate_failure_count`、每条审核快照和独立 `quality_status`/`safety_status` 写入报告。当前 v2 为 15 条 `supported`、35 条 `coverage_gap`。最新完整报告为 `eval/reports/generated/r10-open-firmware-reviewed/20260808T092522Z/report.json`：supported miss 为 0、Recall@10 为 1.0，但 25 条 coverage gap 仍有弱候选，另有 1 条负向门禁失败，因此整体不能完成 R10。

v1/v2 的检索和 active 计数还会按 `bound_at` 约束 revision 的 `updated_at`，因此绑定后才从 `failed`/`pending` 转为 active 的资料也不会回写冻结基线。这个边界是 R10 与独立 Sovol PDF 评测之间的隔离，不改变公共搜索 API。

程序不会代替人工签署相关性结论。当前自动绑定的 `local-admin-automated-binding` 不是人工 reviewer，不能直接升级为 v2 审核数据集。

## Sovol PDF

Docling 使用独立的项目内缓存 `data/models/docling-cache/huggingface/`，BGE-M3 继续使用 `data/models/bge-m3/`；两个目录都被 Git 忽略。共享环境脚本会导出新的 `HF_HOME`，重启 AI 进程后再通过 Go Application retry 流程处理两个固定 revision：

```text
R10_SOVOL_RESTART_AI=true scripts/r10-retry-sovol-pdfs.sh
```

脚本不会直接更新数据库状态。它通过 `cmd/retry-knowledge --revision-id` 调用 Go 的事务、审计、幂等和 River 入队路径，然后执行独立 `cmd/eval-sovol-pdf` 验收。最新独立报告为 `eval/reports/generated/sovol-pdf/20260809T103020Z/report.json`，已满足 active revision、正文非空、每个 chunk 有页码、每个 active embedding 为 1024 维以及 citation 可访问率 100%；验收报告不进入 R10 基线分母。

## RRF 候选审核

固定 commit 的 README 已完成许可同步、正式摄取和独立验收。两份 HTML 原始快照先保留旧的 AI quarantine manifest，再由管理员基于用户明确的个人非商业开发授权，针对同一原始哈希创建新的不可变 approved manifest，并通过 `cmd/ingest` 正式入库。当前报告同时检查三份 approved active 资料和两份历史 quarantine 资料，确保“激活通过”和“拒绝资料未泄漏”分别成立；这部分始终不进入 R10 分母，也不绑定具体品牌型号：

| source_id | 固定 revision | 当前许可证/terms 状态 | 外发边界 |
| --- | --- | --- | --- |
| `reprapfirmware-overview-approved-local-2026-08-09` | `snapshot-20260808-b67279ecebb0d87206481c9cb6d23379ff367dde3ee57912441d01b65be0c0ba` | 固定 HTML 快照；项目管理员确认个人非商业本地开发用途 | 仅本地索引/引用/开发验证，禁止外发、商业使用和公开再分发 |
| `reprapfirmware-machine-config-readme-reviewed-2026-08-08` | `commit-bef2faf7dc7dc66444d608027130ce79f39ec09c` | CC0-1.0；用途、reviewer、时间和 SHA-256 已登记 | 仅本地生态层索引/引用，禁止外发 |
| `reprapfirmware-machine-config-web-approved-local-2026-08-09` | `snapshot-20260808-e93d87a61777629184b33329fc8a578ab91f3bf0a778bf01b9f4332bb31ade38` | 仓库文件 CC0-1.0；固定 GitHub HTML 包装层受项目管理员个人非商业本地开发授权覆盖 | 仅本地索引/引用/开发验证，禁止外发、商业使用和公开再分发 |
| `reprapfirmware-overview-candidate-2026-08-08`（历史） | `retrieved-2026-08-08` | AI reviewer 因复用范围不明拒绝并隔离 | 不索引、不外发；保留哈希和 terms URL |
| `reprapfirmware-machine-config-web-candidate-2026-08-08`（历史） | `retrieved-2026-08-08` | AI reviewer 因 HTML 包装层复用范围不明拒绝并隔离 | 不索引、不外发；保留哈希和 terms URL |

本次批准不是对站点内容作无限制再许可：manifest 明确记录固定原始哈希、官方来源和 terms URL，允许范围仅为个人非商业本地索引、引用和开发验证；不得商业使用、公开再分发或外发给模型。旧 rejected manifest 不覆盖、不改写，报告继续验证其未进入 active 索引。
