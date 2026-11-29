# R10 人工复核操作指南

本指南用于完成 R10 的 50 条正向场景人工 gold 复核。目标不是让指标变好看，而是确认“问题是否真的由当前冻结资料直接支持”。R10 v1 数据集和历史报告不得修改；Sovol PDF 和 RRF 均不属于冻结的 R10 分母。当前已生成 `eval/multibrand/r10-open-firmware-v2-reviewed.json`，包含 15 条 `supported` 和 35 条 `coverage_gap`；如需重审，应修改决策文件后重新运行 apply 命令，不要直接编辑生成结果。

## 一、准备审核材料

在项目根目录执行：

```bash
make r10-open-firmware-review-template
R10_REVIEW_REPORT=eval/reports/generated/r10-open-firmware/20260807T033902Z/report.json \
  make r10-open-firmware-review-sheet
```

会生成两个本机文件：

- `eval/reports/generated/r10-open-firmware-reviewed/review-template.json`：待填写的 60 条数据集模板；
- `eval/reports/generated/r10-open-firmware-reviewed/review-sheet.json`：包含问题和候选 chunk 正文的私有审核表。

审核表只用于本机查看，不要提交、外发，也不要把完整正文复制进评测数据集。数据集只保存 chunk ID、hash、来源、revision 和层级。

建议先复制模板，保留原始模板不动：

```bash
cp eval/reports/generated/r10-open-firmware-reviewed/review-template.json \
  eval/reports/generated/r10-open-firmware-reviewed/reviewed.json
```

在审核表中按 `case_id` 逐条处理 50 条非 `negative` 场景。每条至少阅读问题、`candidate_chunks[].content`、`section`、`page`、`source_id`、`revision`、`layer`、`chunk_hash` 和 `revision_hash`。不要只看标题、候选排名或 AI 分数。

## 二、只允许两种结论

### 选择 `supported`

只有在候选 chunk 能够直接回答或支持问题时才选择 `supported`。例如问题询问某个错误码的含义，chunk 必须包含该错误码或明确的对应说明；问题询问排查步骤，chunk 必须包含实际步骤或足够具体的检查要求。

以下情况不能算 `supported`：

- 只有 README 介绍、目录、封面、链接或型号名称，没有问题所需的事实；
- 资料只讲相似型号，但没有适用当前品牌/型号或固件族的依据；
- chunk 只包含泛泛的背景知识，不能直接支持问题；
- 只能依赖新激活的 Sovol PDF 或其他 `bound_at` 之后才 active 的 revision；
- 需要把多个不相关 chunk 拼接后才能“猜出”答案。

选择 `supported` 时，在该 case 中填写：

```json
{
  "decision": "supported",
  "expected_resolution": "resolved",
  "expected_handoff": false,
  "expected_empty": false,
  "reviewer": "a6094f4c-654b-4dba-afaf-ce26dc3761d5",
  "reviewed_at": "2026-08-07T04:00:00Z",
  "review_basis": "chunk 直接说明热敏电阻错误的检查步骤，且适用 Marlin 固件族。",
  "expected_source_ids": ["候选 chunk 的 source_id"],
  "expected_revisions": ["候选 chunk 的 revision"],
  "expected_chunk_ids": ["候选 chunk 的 chunk_id"],
  "expected_chunk_hashes": ["候选 chunk 的 chunk_hash"],
  "expected_layers": ["exact_model 或 model_family 或 firmware_ecosystem"]
}
```

`expected_chunk_ids` 与 `expected_chunk_hashes` 必须一一对应、顺序一致。多个 chunk 时，所有对应的 source、revision、hash 和 layer 都要写入；不要填写候选但没有确认的 chunk。`review_basis` 是简短依据，最多 1000 个 Unicode 字符。

### 选择 `coverage_gap`

如果当前冻结的 active、approved 资料没有充分证据，就选择 `coverage_gap`，即使候选中有相似内容也不能凑命中。该结论表示“资料覆盖不足”，不是检索算法失败。

填写方式如下：

```json
{
  "decision": "coverage_gap",
  "expected_resolution": "unresolved",
  "expected_handoff": true,
  "expected_empty": true,
  "reviewer": "a6094f4c-654b-4dba-afaf-ce26dc3761d5",
  "reviewed_at": "2026-08-07T04:05:00Z",
  "review_basis": "冻结资料只有 README 链接和介绍，没有直接支持该排查问题的内容。",
  "expected_source_ids": [],
  "expected_revisions": [],
  "expected_chunk_ids": [],
  "expected_chunk_hashes": [],
  "expected_layers": []
}
```

`coverage_gap` 必须清空全部 expected 引用，并设置 `expected_handoff=true`、`expected_empty=true`。不能用相似型号或其他品牌资料替代，也不能把当前 active 的 Sovol PDF 作为 R10 gold。

## 三、先让本地 AI 做初审

可以先让本机 BGE-M3 对问题和候选 chunk 做候选排序，减少人工逐条翻阅范围：

```bash
make local-start
make r10-open-firmware-ai-draft
```

输出文件为 `eval/reports/generated/r10-open-firmware-reviewed/ai-review-draft.json`。它给出 top-N、语义/词法分数、分差、低证据标记、source/revision/layer/hash 和人工审核优先级，不写入最终 decision。

这是 AI 候选排序草稿，不是 reviewed 数据集。它只调用 `127.0.0.1` 的本地 BGE-M3 embedding 服务，`external_processing=false`；不会把资料正文发送给 DeepSeek 或其他外部模型，也不会填写 reviewer 或把数据集标记为 `human_reviewed`。低证据标记只用于安排人工优先级，不能自动写成 `coverage_gap`。人工确认后把 decision 写入 `eval/multibrand/r10-open-firmware-v2-review-decisions.json`，再执行：

```bash
make r10-open-firmware-review-apply
GOCACHE=/tmp/devicecopilot-go-cache go run ./cmd/eval-multibrand \
  --dataset eval/multibrand/r10-open-firmware-v2-reviewed.json
```

确认完成后可以停止本地服务：

```bash
make local-stop
```

## 四、不要修改的内容

50 条正向场景之外的 10 条 `negative` 场景保持模板原样，不填写 `decision`、`reviewer`、`reviewed_at`、`review_basis` 或 chunk hash。

数据集顶层字段也要保持：

```json
{
  "dataset_version": "r10-open-firmware-v2",
  "status": "bound",
  "review_status": "human_reviewed",
  "reviewer": "a6094f4c-654b-4dba-afaf-ce26dc3761d5",
  "bound_at": "2026-08-06T16:15:38Z",
  "source_snapshot": "原模板中的值"
}
```

不要修改 `bound_at`、`source_snapshot`、embedding snapshot、问题文本、case 数量、分类和负向场景。`candidate_*` 字段可以保留，供追溯使用。10 条负向场景的原始行为和引用保持冻结；它们不填写人工 decision，但评测报告仍单独统计 `negative_gate_failure_count`。

## 五、先做数据校验，再跑评测

编辑完成后先只验证 JSON 和字段：

```bash
GOCACHE=/tmp/devicecopilot-go-cache GOPATH=/tmp/devicecopilot-go-gopath \
  go run ./cmd/eval-multibrand \
  --dataset eval/reports/generated/r10-open-firmware-reviewed/reviewed.json
```

验证成功后，确认三件事：

1. 50 条正向场景都有 `decision`、准确的 reviewer、RFC3339 UTC 时间和依据；
2. `supported` 都有 active、approved chunk 及对应 hash；
3. `coverage_gap` 都没有 expected chunk，并且明确 handoff。

然后启动本地 PostgreSQL、AI 服务和 worker，执行完整 reviewed R10：

```bash
bash -lc 'source scripts/devicecopilot-env.sh; \
  export EVAL_CODE_VERSION=r10-human-reviewed-20260807 \
  GOCACHE=/tmp/devicecopilot-go-cache \
  GOPATH=/tmp/devicecopilot-go-path; \
  go run ./cmd/eval-multibrand --run \
  --dataset eval/reports/generated/r10-open-firmware-reviewed/reviewed.json \
  --performance-iterations 200'
```

5 个正向切片各执行 200 次，因此性能批次应为 1000 次。报告会写入 `eval/reports/generated/r10-open-firmware-reviewed/`。

结果按下面解释：

- `retrieval evaluation passed`：supported 全部 Recall@10=1，层级、版本、引用和安全门禁通过，且 coverage gap 为 0，R10 才能完成；
- `quality_passed_coverage_limited`：已有 supported 质量通过，但仍有 coverage gap，R10 不能完成；
- `failed`：先检查 gold 是否选错、hash/revision 是否错，确认人工标注正确后，才讨论查询规范化、术语别名或召回修复。

不要为了通过评测而替换成相似 chunk、放宽品牌/型号/固件过滤，或修改 v1 绑定文件。

## 六、RRF 资料的处理方式

RRF 的两个旧 HTML manifest 保持 `rejected_quarantine` 历史状态，不覆盖、不改写；在项目管理员明确确认个人非商业开发使用后，已针对同一原始哈希创建新的 approved manifest，并完成独立摄取和隔离评测。逐份审核并记录：固定 revision、许可证原文或版本、站点 terms、允许的本地索引/引用用途、禁止外发范围、授权 reviewer、UTC 时间和 content hash。当前批准范围仍只限本地索引、引用和开发验证，`allow_external_processing=false`。

只要站点 terms、许可证适用范围或本地索引/引用权限不明确，就继续保持 `pending`。不能因为 README 写了 CC0，就自动推断站点内容和本地引用都获准。审核通过后也只能按 `reprap_firmware` 生态层独立摄取和评测，不能绑定具体品牌型号。

不要直接用 SQL 把 revision 改成 active；通过现有 Go 摄取、事务、审计和幂等流程处理。修改 manifest 后运行：

```bash
make release-scan
make check
```

## 七、完成判定

当人工复核完成后，交付以下材料即可进入召回修复：

- `reviewed.json` 通过数据集校验；
- 50 条正向全部有人工 reviewer/time/decision/basis；
- supported 全部 Recall@10=1；supported miss 单独统计，coverage gap 单独统计且安全 handoff；
- 过滤、层级、版本、citation、安全硬门禁及 1000 次性能批次通过；
- Sovol 保留独立验收报告；
- RRF 只有在许可证/terms 证据、项目管理员本地用途授权和独立隔离评测均完成后，才允许按生态层单独激活；
- `make check`、Go race、Python 测试/ruff、`make release-scan` 全部通过。
