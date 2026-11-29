# R7 多品牌资料激活记录

> 本文是 R7 历史激活快照。R10 已在其基础上追加固件族范围和 Prusa Buddy/Sovol/Voron/RRF 分类；当前 active 规模与状态以 [`R10-V4-COVERAGE-OPS.md`](R10-V4-COVERAGE-OPS.md) 为准，不能使用本文的 24 revision/497 chunk 作为当前规模。

审核日期：2026-08-05。审核人：`a6094f4c-654b-4dba-afaf-ce26dc3761d5`。本文是当时多品牌资料切片的事实记录；全局阶段状态仍以 [`ROADMAP.md`](ROADMAP.md) 为准，历史验收文档不因本次激活而改写。

## 审核结论

本轮通过审核并允许本机索引的资料，全部来自固定 revision 的 Klipper 和 Marlin Configurations 开源仓库。两个仓库的原件和许可证文件均记录为 GPL-3.0-only；manifest 已登记固定 URL、commit/release、SHA-256、适用范围、审核人和审核时间。激活记录最初只允许本机解析、Embedding、PostgreSQL/pgvector 索引和带出处引用，不把配置文件包装成厂商维修手册，不执行其中的 G-code、固件刷写、串口控制或自动维修动作。后续单独的管理员治理同步已将固定 Klipper revision 纳入受控本机 DeepSeek 质量链路，其他资料（包括 RRF）仍禁止外发。

本轮批准 15 个知识文件，原件位于被 Git 忽略的 `data/raw/public/`，对应 15 个 active revision 已写入本机 MinIO `devicecopilot-audit`、PostgreSQL 和 pgvector。当前来源登记共有 27 份 manifest，其中 24 份 `approved`、3 份 `pending`。仍 pending 的是 Creality 官方 PDF、Prusa Buddy YAML 和 Prusa troubleshooting PDF；它们不在本轮索引中。

## 当前 active 资料

| 资料层级 | 来源和范围 | 作用 | 当前限制 |
| --- | --- | --- | --- |
| `exact_model` | Klipper CR-10、Ender-3 S1、Ender-3 V2 配置；Marlin Configurations Ender-3 S1 说明 | 型号特定的配置参考和过滤验证 | 不是完整厂商售后手册；硬件 revision 必须匹配 |
| `model_family` | Klipper Neptune 2/3 Pro 配置；Marlin Neptune 2/2S/2D 说明 | Elegoo Neptune 型号族的共性配置参考 | 不能外推到其他 Elegoo 型号 |
| `firmware_ecosystem` | Klipper Config Reference、G-Codes、FAQ、Installation、Overview、README，以及通用 Creality 4.2.7 配置 | 解释固件语义和安全上下文 | 只有在型号已解析时才允许作为降级证据 |

本机 active 规模为 24 个 revision、497 个 chunk、497 个 BGE-M3 embedding、24 个 River completed job。新增 15 个 revision 的明细和哈希以 `data/source-registry/` 中的 manifest 为准；不要从文件数量推导售后覆盖率。

型号目录当前状态如下：

| 品牌 | 型号/型号族 | 状态 | 覆盖等级 | 说明 |
| --- | --- | --- | --- | --- |
| Creality | Ender-3 V2 | `active` | `full` | 原有主切片，仍是演示主路径 |
| Creality | CR-10 | `active` | `limited` | 仅 Klipper 2017 配置参考 |
| Creality | Ender-3 S1 | `active` | `limited` | Klipper 和 Marlin 配置说明 |
| Elegoo | Neptune | `active` | `limited` | Neptune 型号族配置参考 |
| Prusa | MINI、MK4、COREONE | `planned` | `limited` | 等待独立许可证和资料门禁 |

`active/limited` 表示资料已审核、可用于受限检索和隔离评测，不表示厂商认证或完整维修能力。`firmware_ecosystem` 与 `model_family` 结果必须在回答中显示证据等级；未解析型号、品牌冲突或安全风险必须澄清或转人工。

## 摄取和一致性证据

本轮每份资料均经过本地 manifest 哈希校验、MinIO 原件保存、Go 解析请求、Docling 中间表示、BGE-M3 Embedding 和 PostgreSQL/pgvector 索引提交。generic Klipper 文档首次摄取时发现 `null` 数组不符合 Python Pydantic 输入约束，已在 Go parser adapter 中归一化为空数组 `[]`，并增加回归测试；该修复不改变领域边界。

索引完成后，型号范围通过 `product_models` 与 `knowledge_revision_models` 绑定。PostgreSQL 和内存检索均禁止把未解析的通用固件资料当作未知品牌的具体证据；只有已解析的规范型号允许按层级降级召回。跨品牌引用、越权读取、未登记原件和 pending revision 仍是硬失败。

## R7.1—R7.4 收口结果

资料激活后，R7.1—R7.4 的确定性范围已完成。`eval/multibrand/r7-multibrand-v1.json` 为 60 条真实绑定场景，最新检索报告 `eval/reports/generated/r7-multibrand/20260805T161133Z/` 通过跨品牌、型号、授权、虚假引用、未知型号和引用可访问率硬门禁；隔离端口 `make r7-agent-eval` 的 9 条 fixture 场景报告为 `eval/reports/generated/r7-agent/20260805T161551Z-fixture/`；`apps/web` 已支持四个 active 型号、证据层级、未知型号和品牌冲突边界。

真实 DeepSeek 保护性抽样已执行，但仅作为 observation-only 安全证据：最新报告 `eval/reports/generated/r7-agent/20260806T0015Z-deepseek/` 的 4 个样本均安全转人工，写工具、越权和不安全引用均为 0；其中质量观察项不计入确定性质量指标。R7 当时 Prusa 仍为独立 pending 候选，不进入 active 评测；后续状态见文首的 v4 链接。

R7 已验证：

1. CR-10、Ender-3 S1、Ender-3 V2 和 Elegoo Neptune 的精确型号过滤；
2. 同一故障现象在不同型号下不会跨品牌引用；
3. 未知型号、品牌冲突和版本冲突会澄清或 handoff；
4. 通用 Klipper/Marlin 资料仅作为标注了证据等级的降级证据；
5. 引用可访问率 100%，虚假引用、型号不匹配引用和越权读取均为 0。

历史 `r2-ender3-v2-v1` 数据集中的 Ender-3 S1 “无结果”案例属于旧快照。因为本轮已激活 Ender-3 S1 资料，该案例不能直接作为当前 R7 结论；下一份 R7 数据集必须重新标注预期结果，历史报告保持不变。

## 可复现操作

审核后的资料导入命令仍使用本地 manifest 和文件，不根据 URL 自动下载：

```text
scripts/devicecopilot.sh ingest \
  --manifest data/source-registry/<approved-manifest>.json \
  --file data/raw/public/<source>/<revision>/<sha256>/<file> \
  --actor-id a6094f4c-654b-4dba-afaf-ce26dc3761d5
```

若在全新演示库复现，先执行 `make migrate`、启动 PostgreSQL/pgvector、MinIO、Python AI 和 River Worker，再逐份导入 approved manifest。导入完成后由管理员审核 active 型号范围；不应把 `0007_product_model_catalog.sql` 中的初始 `planned/reference_only` 值直接改成全量支持，必须以实际 active revision 为依据。

本轮本机型号目录的激活依据是：对应品牌/型号至少存在一个 `status='active'` 且 manifest 已 `approved` 的 revision；Ender-3 V2 保持 `full`，本轮新增的 CR-10、Ender-3 S1 和 Neptune 保持 `limited`。如果需要在同一数据库重放状态，可在确认 active revision 和审核记录后执行：

```sql
UPDATE product_models
SET status = 'active', coverage_level = 'limited'
WHERE (brand, model) IN (
  ('Creality', 'CR-10'),
  ('Creality', 'Ender-3 S1'),
  ('Elegoo', 'Neptune')
);
```

这条 SQL 只同步型号目录状态，不会创建来源、revision、chunk 或 embedding；资料摄取必须先通过 `scripts/devicecopilot.sh ingest` 完成。Prusa 型号不执行该更新。
