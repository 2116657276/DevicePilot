# R1 真实知识摄取操作手册

## 目的和当前结论

本文是 R1 真实资料摄取的复现手册。2026-08-02 已使用真实 Python 3.12、Docling、BGE-M3、MinIO、PostgreSQL/pgvector 和 River 完成纵向 smoke；测试中的 revision 进入 `active`，随后按设计清理临时对象和数据库记录。R1 门禁已经通过；当前持久 R2 演示统一使用项目根目录 `.env`、Go `18080` 和 Python `18090`。如果重新执行，必须以本手册的专用环境为准，不依赖历史端口或旧命令。

首轮验收推荐只运行受控的 `TestRealKnowledgeIngestion`。该测试会在指定的临时 PostgreSQL 中创建临时管理员、登记来源、启动 River worker、调用真实 Python 解析/Embedding 服务、验证 active revision、审计、原件哈希、chunk/Embedding 和幂等，然后清理数据库记录和 MinIO 对象。它不需要先启动 Go API、`cmd/worker` 或前端，也不会自动下载互联网资料。

本手册中的测试数据库必须是专用验收对象；MinIO 也优先使用专用验收 bucket。当前持久 R2 演示使用 `devicecopilot_r1_20260802` 和 `devicecopilot-audit`，重新执行时不得直接把这两个持久对象当作可删除的测试对象。不要把真实用户资料、未审核的第三方文件、模型权重或密钥提交 Git、写入公开报告或上传到默认业务 bucket。

## 已固定的 R1 资料

本次审查把首个真实 smoke 的资料固定为 Creality 官方 Ender-3 V2 产品切片。Marlin 是该设备固件的上游项目，不作为硬件品牌混入过滤条件：

```text
manifest:
  data/source-registry/creality-ender3-v2-readme.json

原始文件:
  raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/README.md

source_id:       creality-ender3-v2-readme
revision:        commit-88a603b396d09607f4b25bf1bd1c5881092380c
media type:      text/markdown
bytes:           3705
content_sha256:  e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff
license:         GPL-3.0-only
brand:           Creality
models:          Ender-3 V2; Ender-3 V2 (4.2.7 mainboard)
external use:    false
```

manifest 已完成本机技术初审，许可证、固定 commit、适用型号、哈希和本地处理边界均已登记。`reviewer_id` 是本机 smoke 占位 UUID；在正式环境前必须换成真实管理员账号。真实 smoke 已验证该 manifest 能通过 MinIO→PostgreSQL/River→Python→pgvector 链路并进入 `active`。

Prusa 的 `buddy-error-codes.yaml`（SHA-256 `65ac620231ead12a1d34650e11b3409a4cd927005374d9f0466f7a66500d4089`）保留为后续独立品牌语料；当前媒体类型适配器会把 YAML 作为受控文本候选，但它仍不作为本次真实 smoke 的主文件。Prusa 故障排查 PDF 的许可条款未能从本地文件和公开入口确认，也不进入本次 R1。完整审查表见 [`raw-materials/README.md`](../raw-materials/README.md)。

## 已完成的准备项与重新执行要求

首轮验收所需的 manifest、原件、模型缓存和 Python 配置均已准备并验证。下面保留字段规则和复现命令，供新机器或新增 revision 使用；它们不是当前 R1 的未完成阻塞项。

### 1. manifest JSON

manifest 是来源和许可证登记，不是模型输入提示。它必须描述一个固定版本的单一原始文件，并且 `content_sha256` 必须与本地文件的实际 SHA-256 完全一致。首轮已经固定为上节的 Creality Markdown 文件；以后新增资料时仍不要先导入完整源码树、二进制 LCD 资源、Open Repair 或许可证不明确的图片。

下面是以后新增资料使用的模板，不能直接运行。首轮执行应直接使用 `data/source-registry/creality-ender3-v2-readme.json`；只有更换资料时才需要填写 `REPLACE_*`。

```json
{
  "source_id": "marlin-public-reference",
  "title": "Marlin public reference document",
  "publisher": "Marlin Firmware",
  "canonical_url": "https://example.org/fixed-source",
  "terms_url": "https://example.org/terms-or-license",
  "retrieved_at": "2026-08-02T00:00:00Z",
  "revision": "tag-or-commit-REPLACE",
  "license": "REPLACE_WITH_LICENSE",
  "allowed_use": "local indexing and citation; no redistribution of the original file",
  "content_sha256": "REPLACE_WITH_64_LOWERCASE_HEX_SHA256",
  "applicable_brands": ["Creality"],
  "applicable_models": ["REPLACE_WITH_MODEL_OR_FAMILY"],
  "document_type": "manual",
  "file_media_type": "application/pdf",
  "language": "en",
  "allow_external_processing": false,
  "visibility": "public",
  "review_status": "approved",
  "reviewer_id": "00000000-0000-0000-0000-000000000001",
  "reviewed_at": "2026-08-02T00:00:00Z",
  "notes": "Fixed public revision; verify the landing page and license before use."
}
```

字段规则如下：`canonical_url` 和 `terms_url` 必须是没有用户名和密码的 HTTP(S) 地址；`revision` 应是 release、tag 或 commit，而不是“latest”；`license`、`allowed_use`、适用品牌/型号、媒体类型和语言不能为空；公开资料使用 `visibility=public` 且不填 `owner_id`；`review_status=approved` 必须同时有 `reviewer_id` 和 `reviewed_at`；用户资料或仅限本机资料不能伪装成 public。`allow_external_processing` 首轮固定为 `false`，因为解析和 Embedding 都在本机完成。

集成测试会把 manifest 的 `source_id` 加上临时后缀，并用测试创建的管理员覆盖审核人字段；因此 manifest 中的审核人只需是格式正确的 UUID。手工执行 `cmd/ingest` 时，已批准 manifest 的 `reviewer_id` 必须改成实际管理员账号的 ID，否则 Go 会拒绝登记。

### 2. 与 manifest 匹配的本地原始文件

文件必须是下载或接收后未经修改的原件。建议把它放到项目外的临时目录，确认哈希后再复制到 `data/raw/public/<source_id>/<revision>/<sha256>/`；`data/raw/` 默认不提交 Git。原始文件名只用于人工归档，MinIO 对象键由 Go 根据来源、revision 和哈希生成。

macOS 示例：

```text
export SOURCE_ID=creality-ender3-v2-readme
export SOURCE_REVISION=tag-or-commit-REPLACE
export ORIGINAL_FILE=/absolute/path/to/reviewed-original.pdf

export CONTENT_SHA256="$(shasum -a 256 "$ORIGINAL_FILE" | awk '{print $1}')"
mkdir -p "data/raw/public/$SOURCE_ID/$SOURCE_REVISION/$CONTENT_SHA256"
cp "$ORIGINAL_FILE" "data/raw/public/$SOURCE_ID/$SOURCE_REVISION/$CONTENT_SHA256/"
printf 'content_sha256=%s\n' "$CONTENT_SHA256"
file --mime-type -b "$ORIGINAL_FILE"
```

把输出的 64 位小写哈希写入 manifest，并把 `file --mime-type` 的结果写入 `file_media_type`。如果下载文件经过解压、转换、OCR、编辑或重新保存，必须把处理后的文件视为新的 revision，不能继续使用原文件的 manifest。

本次执行不需要复制或重命名原件，直接设置以下两个绝对路径即可；复制到 `data/raw/` 只适用于后续需要统一归档的场景：

```text
export MANIFEST_FILE="$PWD/data/source-registry/creality-ender3-v2-readme.json"
export ORIGINAL_FILE="$PWD/raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/README.md"
export CONTENT_SHA256="e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff"

test "$(shasum -a 256 "$ORIGINAL_FILE" | awk '{print $1}')" = "$CONTENT_SHA256"
jq -e '.content_sha256 == "'"$CONTENT_SHA256"'" and .review_status == "approved" and .allow_external_processing == false' "$MANIFEST_FILE"
```

当前 Python 适配器已完成媒体类型感知：`text/markdown` 以 `.md` 交给 Docling，PDF 以 `.pdf` 交给 Docling，INI/YAML/C/C++ 和纯文本以受控 `.txt` 候选处理，ZIP 和未知类型拒绝。普通契约测试已验证这条边界；真实 smoke 仍必须使用真实 Docling/BGE-M3，不能用改扩展名伪造类型、关闭 Docling 或换成假解析器。

### 3. BAAI/bge-m3 模型缓存

当前 Python 适配器支持显式的 `EMBEDDING_MODEL_PATH`。项目验收统一将模型放在被 Git 忽略的 `data/models/bge-m3/`，从本地目录以 `local_files_only=true` 加载；这样不会在真实请求中隐式联网。模型权重不放入 Git、MinIO 或原始资料目录。`EMBEDDING_MODEL_VERSION` 是写入索引的版本标签，不是下载锁定参数；评测报告还必须记录模型仓库 revision 或缓存 snapshot。

准备或重新验证项目内缓存：

```text
scripts/devicecopilot.sh prepare-model
```

命令会使用 `BGE_M3_REVISION` 指定的 snapshot（当前验收固定为 `5617a9f61b028005a4858fdac845db406aefb181`），下载到 `data/models/bge-m3/`，然后在离线模式加载并验证 1024 维归一化向量。中断后重复执行即可继续下载；只有校验通过才算模型可用。已有的用户级 Hugging Face 缓存仍可作为迁移来源，但不再作为项目验收的唯一证据。

如果需要在没有项目缓存的新机器上手动执行，使用项目锁定的 Python 环境触发下载并验证维度：

```text
cd services/ai
UV_CACHE_DIR=/tmp/devicecopilot-uv-cache uv sync --locked
cd ../..
scripts/devicecopilot.sh prepare-model
```

不要为了让测试通过而把模型替换为 `bge-small`、随机向量或其他维度。模型下载通常需要约 2.3 GB 磁盘空间和较长的首次加载时间，第一次 Embedding 请求也可能明显变慢。当前历史用户级缓存中存在部分 `.incomplete` 传输文件，但固定 snapshot 的 `pytorch_model.bin` 已可离线加载；判断依据应是 `prepare-model` 的实际加载校验，而不是单看这些临时文件。

### 4. 启动真实 Python 服务的配置

当前 Python 服务只有两个内部 endpoint：`POST /internal/v1/documents/parse` 和 `POST /internal/v1/embeddings`。它目前没有 `/healthz` 路由，因此不要用 Python 的 `/healthz` 判断 R1 是否就绪；进程存活使用 `/openapi.json`，模型就绪使用带共享密钥的 Embedding 请求。

当前统一配置已经由项目根目录 `scripts/devicecopilot-env.sh` 管理：首次运行 `scripts/devicecopilot.sh ai` 会从 `.env.example` 创建被 Git 忽略的 `.env` 并生成本机共享密钥，不需要手工复制或在终端回显密钥。历史 R1 smoke 使用过下面的独立环境变量方式；重新执行时请使用统一入口：

```text
scripts/devicecopilot.sh ai
```

另开终端进行服务预检。必须继续导出与服务进程相同的 `INTERNAL_SHARED_SECRET`、`NO_PROXY` 和模型缓存变量：

```text
source scripts/devicecopilot-env.sh
curl -fsS http://127.0.0.1:18090/openapi.json >/dev/null

curl -fsS \
  -H "X-Internal-Shared-Secret: $INTERNAL_SHARED_SECRET" \
  -H 'Content-Type: application/json' \
  -d '{"schemaVersion":"text.embed.v1","text":"temperature error on a 3D printer"}' \
  http://127.0.0.1:18090/internal/v1/embeddings | jq '{schemaVersion,model,modelVersion,dimensions,normalized}'
```

预检应返回 `dimensions=1024`、`normalized=true` 和非空 `modelVersion`。如果本机设置了 `http_proxy`/`https_proxy`，没有 `NO_PROXY` 时访问 127.0.0.1 可能被代理返回 502；这不是 Python 服务的真实响应。当前服务未配置真实后端时，内部 endpoint 返回 503 是预期的安全降级。

## 推荐的真实 smoke 顺序

### 第 0 步：准备隔离 PostgreSQL

不要让集成测试写入开发者默认数据库。使用唯一数据库名，执行应用和 River 迁移：

```text
export R1_DB_NAME=devicecopilot_r1_smoke_20260802
export R1_DATABASE_URL="postgres://devicecopilot@127.0.0.1:5432/$R1_DB_NAME?sslmode=disable"

createdb "$R1_DB_NAME"
psql "$R1_DATABASE_URL" -v ON_ERROR_STOP=1 -c 'CREATE EXTENSION IF NOT EXISTS vector;'
DATABASE_URL="$R1_DATABASE_URL" go run ./cmd/migrate
```

如果本机 PostgreSQL 使用密码或不同用户名，只替换连接串，不要改测试逻辑。验收结束后确认没有遗留业务对象，再执行 `dropdb "$R1_DB_NAME"`。

### 第 1 步：确认专用 MinIO bucket

当前本机已有 `devicecopilot-audit` bucket，其中包含持久演示库的 24 个 active 原件对象；R2 初始快照曾只有 9 个对象。重新执行 R1 时建议创建独立的 `devicecopilot-r1-smoke-20260802` bucket；如果确实复用现有 bucket，测试只清理自己创建的对象，也绝不能清空整个 bucket。使用实际本机密钥确认目标 bucket 存在；不要把包含其他项目资料的 bucket 作为未审查的测试目标：

```text
mc ls shareo-local/devicecopilot-audit
mc stat shareo-local/devicecopilot-audit
mc mb --ignore-existing shareo-local/devicecopilot-r1-smoke-20260802
mc stat shareo-local/devicecopilot-r1-smoke-20260802
```

如果在另一台机器执行，先建立独立 alias 和 bucket，并把 endpoint、access key、secret key 和 bucket 名称作为一次性环境变量传给测试。测试会删除自己的对象，但不会自动删除 bucket。

### 第 2 步：准备 manifest 和文件路径

本次直接使用上面固定的 manifest 和原始文件路径；如果在其他机器执行，必须复制原件后重新计算并核对相同 SHA-256，不能从网络重新抓取 `latest`。再次确认：

```text
shasum -a 256 "$ORIGINAL_FILE"
jq -e '.content_sha256 == "'"$CONTENT_SHA256"'" and .review_status == "approved" and .allow_external_processing == false' "$MANIFEST_FILE"
```

`jq` 校验只检查关键字段；最终字段和 unknown-field 检查仍由 Go 的 `ParseSourceManifest` 执行。

R1.0.1 的媒体类型传递已经完成并由真实 smoke 覆盖：`text/markdown` 以 `.md` 交给 Docling，数据库会保留登记的 `file_media_type`；非分页文本不伪造页码，PDF 缺失页码仍进入 `needs_review`。

### 第 3 步：执行受控纵向集成测试

集成测试自己创建临时管理员和 River worker，因此首轮不需要启动 `cmd/api`、`cmd/worker`、前端，也不需要通过注册接口获取管理员角色：

```text
export TEST_REAL_KNOWLEDGE=1
export TEST_DATABASE_URL="$R1_DATABASE_URL"
export TEST_MINIO_ENDPOINT=127.0.0.1:9000
export TEST_MINIO_ACCESS_KEY=minioadmin
export TEST_MINIO_SECRET_KEY=minioadmin
export TEST_MINIO_BUCKET=devicecopilot-r1-smoke-20260802
export TEST_AI_SERVICE_URL=http://127.0.0.1:18090
export TEST_INTERNAL_SHARED_SECRET="$INTERNAL_SHARED_SECRET"
export TEST_KNOWLEDGE_MANIFEST="$MANIFEST_FILE"
export TEST_KNOWLEDGE_FILE="$ORIGINAL_FILE"
export NO_PROXY=127.0.0.1,localhost
export no_proxy=127.0.0.1,localhost

make integration-knowledge
```

成功的最低证据是：revision 进入 `active`；MinIO 对象哈希和文件大小正确；source/document/revision 的许可证、terms URL、媒体类型和审核状态正确；chunk 数量大于 0 且 Embedding 数量相等；模型为 `BAAI/bge-m3`、维度为 1024；River 只有一个唯一任务；审计和预签名 URL 校验通过。2026-08-02 的真实 smoke 已通过：固定 Markdown 生成 5 个 chunk 和 5 个 1024 维 BGE-M3 Embedding，重复登记只保留一个任务和一条登记审计，测试结束清理测试用户、数据库记录、任务和本次测试对象；持久 R2 对象不受影响。

### 第 4 步：按结果处理，不手工改 revision 状态

| 结果 | 处理方式 |
| --- | --- |
| manifest 解析失败 | 先修复 JSON、URL、许可证、reviewer、媒体类型或字段长度，再重新运行；不要把 unknown field 删除到数据库里绕过校验 |
| SHA-256 不一致 | 重新计算原始文件哈希；确认文件没有解压、重命名后重新保存、OCR 或编辑；不修改 manifest 迎合错误文件 |
| Python 401 | 两个进程的 `INTERNAL_SHARED_SECRET` 不一致，重新导出同一个值并重启服务 |
| Python 503/连接失败 | 检查 Python 进程、`NO_PROXY`、Docling 配置、模型缓存和首次加载日志；不要用假向量替代 |
| MinIO 对象不存在或预签名失败 | 检查专用 bucket、endpoint、密钥和 `TEST_MINIO_BUCKET` 是否一致；不要切换到其他项目 bucket |
| revision 为 `failed` | 读取 `failure_reason` 和审计记录；修复依赖后使用受支持的 retry 流程，不能直接 UPDATE 状态 |
| revision 为 `needs_review` | 检查页码、解析警告、OCR 置信度、表格损坏和质量门禁；人工复核后再决定是否重试或撤销 |
| revision 为 `active` | 保存运行配置、manifest 哈希、源 revision、模型缓存 snapshot、迁移版本和命令，随后才能开始 R2 检索评测 |

## 可选的手工应用链路

真实 smoke 通过后，才验证 `cmd/ingest` 和常驻 `cmd/worker`。当前注册接口只创建 `customer`，没有公开的管理员创建接口；本机临时环境可以在注册后使用精确的 SQL 将该用户提升为 `admin`，但这不是生产流程：

```text
curl -sS -X POST http://127.0.0.1:18080/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"r1-admin@example.test","password":"a-long-local-password","displayName":"R1 Admin"}'

psql "$R1_DATABASE_URL" -c "UPDATE users SET role='admin' WHERE email='r1-admin@example.test';"
psql "$R1_DATABASE_URL" -c "SELECT id,email,role FROM users WHERE email='r1-admin@example.test';"
```

将查询得到的 UUID 设置为 `WORKER_ACTOR_ID`，使用同一个数据库、MinIO bucket、Python URL 和共享密钥启动 `cmd/worker`，再执行。当前持久 R2 演示优先使用项目根目录 `.env` 的统一入口，不需要把共享密钥复制到多个终端：

```text
scripts/devicecopilot.sh worker
```

另开终端运行：

```text
scripts/devicecopilot.sh ingest \
  --manifest "$MANIFEST_FILE" \
  --file "$ORIGINAL_FILE" \
  --actor-id <admin-user-uuid>
```

手工链路要求 manifest 的 `reviewer_id` 与 `<admin-user-uuid>` 一致；如果只验证解析/Embedding，不需要重复运行手工链路。手工链路失败时，优先回到 Application、River 和 Python 日志定位，不直接修改数据库状态。

## 完成 R1 后的交接物

本次真实 smoke 已保存的关键运行事实：Python 3.12.13、Docling 本地解析、`BAAI/bge-m3`、1024 维归一化向量；本机模型 snapshot 为 `5617a9f61b028005a4858fdac845db406aefb181`，当前项目缓存位于 `data/models/bge-m3/`，历史用户级缓存位于 `~/.cache/devicecopilot/`。重新执行时应使用独立的 smoke PostgreSQL 和 MinIO bucket；当前持久 R2 演示数据库为 `devicecopilot_r1_20260802`，bucket 为 `devicecopilot-audit`，不得在清理步骤中删除它们。共享密钥只在两个本机进程的环境变量中使用，不写入仓库。

R1 通过后，将以下内容写入 `eval/reports/<dataset-version>/<run-id>/`，并更新 [`ACCEPTANCE-R1.md`](ACCEPTANCE-R1.md)、[`PROGRESS-AUDIT.md`](PROGRESS-AUDIT.md) 和 [`NEXT-PHASE.md`](NEXT-PHASE.md)：

- manifest 文件哈希、原始文件哈希、来源 revision、许可证和审核记录；
- Python、Docling、BGE-M3 模型名与缓存 snapshot、Embedding 版本、维度和批次；
- PostgreSQL migration 版本、River 任务 ID、revision ID、chunk/Embedding 数量；
- 完整命令、运行时间、失败重试和清理结果；
- 真实 active revision 上的第一组引用和检索样本。

上述证据和 R2 的 60 条检索评测已经完成，R4 的受保护真实 Agent 联调、R5.2 的 30 条确定性场景与 11 项故障矩阵、R5.3 管理员知识库 API、R5.4 统一错误/列表游标/Prometheus 指标/登录限流也已完成；当前项目进入 R6 前端前置检查。持久 R2 演示使用 `scripts/devicecopilot.sh r2-ingest` 导入已批准的 Creality/Marlin Ender-3 V2 文本资料，再使用 `scripts/devicecopilot.sh eval --dataset eval/retrieval/r2-ender3-v2-v1.json` 生成指标；Prusa、pending PDF、源码和固件 ZIP 不进入活动索引。R6 前置检查完成前不创建前端业务代码、不启用 WebSocket、不处理未审核用户资料，也不接入正式工单写工具。本文只记录 R1 事实，当前状态以 [`docs/ROADMAP.md`](ROADMAP.md) 和 [`docs/NEXT-PHASE.md`](NEXT-PHASE.md) 为准。

本机已完成上述 R2 历史基线：当时为 9 个 active revision、43 个 chunk/Embedding；60 条问题（50 条切片内问题、10 条无结果/转人工边界问题）最终报告位于 `eval/reports/generated/r2-ender3-v2-v1/20260802T150402Z/`，Recall@5/10 为 1.00，MRR 为 0.99，nDCG@5 为 0.9926，型号过滤、故障码命中、版本一致、引用可访问和无结果准确率均为 1.00，失败样本为 0。该报告不代表当前多品牌资料状态。
