# 本机模型缓存

此目录只保留目录说明，实际模型文件默认不进入 Git。运行：

```text
scripts/devicepilot.sh prepare-model
```

命令会把固定版本的 `BAAI/bge-m3` 下载到 `data/models/bge-m3/`，随后在离线模式加载并验证 1024 维归一化向量。Docling 的布局模型使用独立的 `data/models/docling-cache/huggingface/` 缓存，不得与 BGE-M3 目录混用；下载过程中被中断时可以重复执行，只有校验通过后，Python 服务才会使用对应缓存。

模型权重约 2.3 GB，不上传 MinIO、不提交 Git，也不放入 `raw-materials/`。模型的名称、revision、来源和许可证仍需记录在评测报告中；更换模型或 revision 必须重新生成 Embedding 并重新评测。

当前验收固定 snapshot：`5617a9f61b028005a4858fdac845db406aefb181`。服务至少需要 `config.json`、`modules.json`、`1_Pooling/config.json`、tokenizer 文件和 `pytorch_model.bin`（或等价的完整权重文件）；不要只检查 `refs/main`、`.no_exist` 或缓存目录大小。最终判断以 `prepare-model` 的离线加载和 1024 维向量校验为准。

项目根目录的 `scripts/devicepilot-env.sh` 会在 BGE-M3 目录存在时自动导出 `EMBEDDING_MODEL_PATH`，并把 `HF_HOME` 指向 Docling 缓存。如果要迁移到另一台机器，只复制完整的本机缓存并再次执行校验；不要把模型放入 `raw-materials/`、MinIO 业务 bucket 或公开 Git 仓库。

Compose 默认关闭两个模型。完整配置使用 `DEVICEPILOT_ORBSTACK_MODELS=1`，从 `data/models/bge-m3/` 和 `data/models/docling/` 只读挂载离线资源。已经具备完整 Docling artifacts 的环境可直接通过 `DEVICEPILOT_DOCLING_MODEL_DIR` 指定资源目录，通过 `DEVICEPILOT_BGE_MODEL_DIR` 指定 BGE-M3 snapshot。Docling artifacts 目录应包含布局模型以及预下载的 OCR、表格识别等组件，具体配置见 [模型叠加配置](../../deploy/orbstack/compose.models.yaml)。
