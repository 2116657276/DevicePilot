# 本地原始资料候选集

本目录是 2026-08-02 下载并审核过的本地原始资料工作副本。它被 `.gitignore` 排除，不是公开数据集，也不会自动进入业务索引；来源、版本、许可证和哈希以 `data/source-registry/*.json` 为准。

## 当前产品切片

当前只做 `Creality / Ender-3 V2 / 4.2.7 mainboard`。Marlin 是上游固件项目，不是硬件品牌；Marlin 文档在 manifest 中仍以 `Creality` 作为适用设备品牌，并与 Prusa 资料隔离。

```text
raw-materials/
├── creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/
│   ├── markdown/README.md                 # R1 主 fixture，已真实 smoke
│   ├── markdown/config-README.md          # 已批准，已导入 R2
│   ├── markdown/dwin-e3v2-README.md       # 已批准，已导入 R2
│   ├── pdf/Ender-3-V2-user-manual-2022-11-08.pdf  # pending，许可证待确认
│   └── license/LICENSE
├── marlin/upstream/tag-2.1.2.7-commit-3b8ab730b259e1388646050855aa133c85a077cb/
│   ├── markdown/{README.md,config-README.md,Maintenance.md,e3v2-README.md}
│   ├── ini/config.ini
│   └── license/LICENSE
├── marlin/configurations/tag-2.1.2.7-commit-0f1288e5d270bc19d964515860300b3e260ed022/
│   ├── markdown/ender-3-v2/README.md      # 旧 R1 fixture，现作为独立 approved revision
│   └── license/LICENSE
├── prusa/error-codes/commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73/
│   ├── yaml/*.yaml                         # pending，后续独立 Prusa 语料
│   └── license/LICENSE
├── prusa/manuals/pdf/printer-troubleshooting_227_guide_108688_en_2026-05-13.pdf # pending
└── excluded/                               # 源码、固件 ZIP、归档，不索引
```

## 当前使用状态

| 类别 | 当前状态 |
| --- | --- |
| Creality Markdown 3 个文件 | `approved`，已导入持久 R2 索引 |
| Marlin 上游 Markdown/INI 5 个文件 | `approved`，以 Creality Ender-3 V2 语境导入 |
| Marlin Configurations 旧 R1 Markdown | `approved`，作为独立 revision 导入 |
| Creality 官方 PDF | `pending`，113,882,774 bytes，许可证待确认，不上传/不索引 |
| Prusa Buddy YAML | `pending`，独立品牌候选，不用于 Creality 诊断 |
| Prusa troubleshooting PDF | `pending`，许可证待确认，不上传/不索引 |
| C/C++ 配置、固件 ZIP、源码归档 | `excluded`，不进入 Parser、Embedding 或活动索引 |

持久演示库实际结果为 9 个 active revision、43 个 chunk 和 43 个 embedding；这 9 个原件目前位于 MinIO `devicecopilot-audit`，不是本目录自动提交的结果。

## R1 主 fixture

| 字段 | 值 |
| --- | --- |
| 文件 | `creality/ender-3-v2/.../markdown/README.md` |
| revision | `commit-88a603b396d09607f4b25bf1bd1c5881092380c` |
| 大小 | 3,705 bytes |
| SHA-256 | `e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff` |
| 许可证 | GPL-3.0-only |
| 处理 | 本机 Docling/BGE-M3、索引和引用；`allow_external_processing=false` |

复现命令见 [`docs/r1-real-ingestion.md`](../docs/r1-real-ingestion.md)。重新使用资料前必须再次计算 SHA-256，并确认 manifest 的 `review_status`、许可证、适用型号和外发权限。

## 使用边界

1. 不把本目录作为公开 API、公开评测附件或默认 Docker 镜像输入。
2. 不从 `latest` 重新下载替换固定 revision；内容变更必须新建 manifest。
3. pending 或 excluded 文件不得进入 MinIO 活动索引。
4. 图片、用户资料和未授权第三方内容必须另行审核，默认本地处理、不外发。
