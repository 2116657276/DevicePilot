# 检索评测集

当前冻结数据集为 [`r2-ender3-v2-v1.json`](r2-ender3-v2-v1.json)，共 60 条问题：50 条属于当前 Creality/Marlin Ender-3 V2 切片，10 条用于验证无结果、转人工、错误版本/型号和品牌隔离（其中包含 Prusa 查询）。每条样本记录问题、期望 revision/chunk、过滤条件和审核人，不把模型生成的答案直接当作金标准。该数据集的正向证据只适用于当前切片；扩展到 Prusa 或其他品牌必须新建 dataset version。

最新报告目录：`eval/reports/generated/r2-ender3-v2-v1/20260802T150402Z/`。报告指标和运行配置以该目录中的 `summary.md`、`retrieval.json` 和 `config.json` 为准。
