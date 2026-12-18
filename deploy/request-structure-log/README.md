# 请求结构日志

Sub2API 将白名单字段批量写入鉴权的 Basin Pipelines HTTP 入口。管道按 [字段定义](fields.json) 写入 R2 的 Iceberg 表 `analysis.request_shapes_v1`，查询时再用 Basin SQL 关联用户请求与上游尝试。功能默认关闭。

## 采集范围

- 在「系统设置 → 网关服务」选择全部或指定入口分组。所有命中范围的请求都参与记录，覆盖鉴权后的网关 POST、PATCH 以及 OpenAI Responses WebSocket 生成轮次。REST 的 GET 查询、其他实时语音连接和进入此中间件以前的拒绝不在范围内。
- 入口记录网关向客户端成功写入的部分。上游记录网关读到的部分。透传、连接池、WS 转 HTTP 和 HTTP 转 WS 独立判断两侧结果。网关成功写出不能证明客户端收全。插件内部的再次改写、重试和网络层自动重发不可见。
- 两侧按协议字段白名单分别保留结构。默认只记录指令结构。可单独启用下述指令文本。普通用户消息、助手回复、工具名与参数值、工具输出、推理、原始错误信息和媒体均不采集正文。配置前确认接受按原值保存 User-Agent、会话 ID、缓存键、续接及响应 ID。标识超过 4,096 B 时省略。未提供会话字段时不会用缓存键代填。API Key 只记录内部数字 ID。
- 请求体从已有解析边界或可重放视图提取。入站单字段超过 1 MiB 时跳过该字段。整包提取路径超过 1 MiB 时仅检查开头 16 KiB。上限为 4,096 个结构节点、5 层、每项 64 个成员。响应侧分别限制为 512 个输出项和 512 个内容块，跨读写分片暂存上限 64 KiB。超限或无法解析时查看 `capture_state` 与 `response_capture_state`，`partial` 和 `unobserved` 都不能解释为内容为空。
- `first_output_ms` 是上游首个有效输出时间，`first_visible_ms` 是网关首次成功写入有效输出的时间。两者和 `trace_start_ms` 均为 UTC 毫秒时间戳。流式请求可能先返回 200，再因超时或断连失败。用 `terminal` 判断每侧结果。上游原始用量与下游显示用量分别记录，均不能替代计费表。
- 每个进程独立持有内存队列，最多 8,192 行并按估算的 32 MiB 驻留量限制。临时发送错误最多重试一次，沿用相同标识。关闭时取消待发，正常退出最多等待 3 秒刷新。后台保存后本实例即时更新，其他实例每 5 秒刷新。连续 30 秒未成功刷新会停止采集，恢复后从新请求或下一轮继续。界面状态和丢弃数只反映响应管理请求的实例。

## 按分组保留指令原文

在「系统设置 → 网关服务 → 请求结构日志」中启用日志，选择记录范围。只有确需排查指令改写且已获授权时才打开「保留指令原文」。此开关默认关闭，旧配置升级后也保持关闭。原文范围默认「指定入口分组」，至少选一组后保存，也可明确选择全部分组。每一轮都按**入口分组**取两个范围的交集，换号、重试及协议转换不会扩大范围。

客户端和上游尝试各自按当时的请求内容记录。允许的字段包括 `instructions`、`system`、Gemini 的 `systemInstruction` / `system_instruction`，以及消息数组中直接标为 `system` 或 `developer` 的消息。仅取字符串和普通文本块。协议转换可能把客户端指令移到其他指令字段。指令本身可能包含私有代码、个人信息和凭据，开启前应限制明细查询和导出权限，并确定保留期限。

[lookup.sql](lookup.sql) 返回的 `shape_data` 是 JSON 字符串，按以下方式读取其中可选的 `instruction_data`。无需修改管道、表字段或已有查询。以下示例仅展示请求结构的相关部分。

```json
{
  "instructions": {"type": "string", "bytes": 8},
  "input": [
    {"role": "developer", "type": "message", "content": [{"type": "input_text"}]},
    {"role": "system", "type": "message", "content": {"type": "string"}}
  ],
  "instruction_data": [
    {"field": "instructions", "text": "简洁"},
    {"field": "input", "index": 0, "template": "codex:sha256:6e6fec53f844610a"},
    {"field": "input", "index": 1, "omitted": "too_large"}
  ]
}
```

- `field` 指向原字段。消息的 `index` 和多段指令的 `parts[].index` 从 0 开始，对应原数组的位置。跨字段顺序不固定。普通文本写在 `text` 或 `parts[].text`。缺少 `instruction_data` 也可能表示未授权、没有可采集的文本或结构不完整。
- 完整文本或单个文本块精确匹配内置模板时只写 `template`。网关在启动时为[内置模板](../../backend/internal/requestshape/templates.go)计算版本，内容相同的模板共享标识。可在日志对应的 `gateway_version` 中查找 [Codex 默认指令](../../backend/internal/pkg/openai/constants.go)，取原文和网关实际使用的去首尾空白版本，将 UTF-8 字节的 SHA-256 前 16 个小写十六进制字符与标识末段比对。匹配请求时保留空白差异，不生成自定义指令指纹。
- 单条指令按 JSON 解码后的 UTF-8 字节计，多段文本合计超过 64 KiB 时整条只留结构并标记 `omitted=too_large`。每行 `instruction_data` 编码上限 1 MiB，下一条放不下时停止添加并标记 `instruction_data_omitted=record_limit`。既有结构提取上限仍适用，整包截断或指令所在子树不完整时不提取该处原文。
- 原文采集生效期间更改任一范围或关闭原文时，各实例应用设置后取消旧投递任务，丢弃该批待发记录（包含结构），在途旧轮次不再入队。已投递的记录需按存储保留策略清理。

### 按标识查找内置模板

在对应网关版本的仓库根目录运行下列命令，把参数换成记录里的模板标识。命令只读取仓库文件。找不到时先核对部署版本。

```bash
python3 - codex:sha256:6e6fec53f844610a <<'PYTHON'
import hashlib, json, pathlib, sys

root = pathlib.Path("backend/internal/pkg/openai")
for path in sorted([*root.glob("instructions*.txt"), *root.glob("codex_gpt*.json")]):
    text = path.read_bytes().decode("utf-8")
    if path.suffix == ".json":
        text = json.loads(text)["model_messages"]["instructions_template"]
    for candidate in (text, text.strip()):
        raw = candidate.encode("utf-8")
        if "codex:sha256:" + hashlib.sha256(raw).hexdigest()[:16] == sys.argv[1]:
            print(path, file=sys.stderr)
            sys.stdout.buffer.write(raw)
            sys.exit(0)
sys.exit("No matching template in this checkout")
PYTHON
```

## 创建 Cloudflare 资源

在部署机安装 `cf`、`jq`，登录目标账号。以下命令使用 Bash，从项目根目录执行，适用于默认管辖区的全新私有桶。先检查资源名是否已被占用。[Catalog 输出](https://developers.cloudflare.com/basin-pipelines/sinks/available-sinks/r2-data-catalog/) 会自动建命名空间和表，不能指向已有 Iceberg 表。已有部署直接核对资源和配置，避免重复创建。

- 创建资源的身份需要 R2、Basin Catalog 和 Basin Pipelines 的管理权限。
- 在部署机设置环境变量 `CLOUDFLARE_ACCOUNT_ID` 和 `BUCKET`。前者应与 `cf` 选中的账号一致，后者为新桶名。创建桶后，通过密钥管理工具为当前进程注入 `CATALOG_TOKEN`，供 Cloudflare 输出端访问该桶。按官方要求使用具有 R2 Admin Read & Write 权限的独立令牌，确认令牌的实际授权范围。专用桶本身不会限制账号级管理员权限。
- 网关仅使用 [Basin Pipelines Send](https://developers.cloudflare.com/basin-pipelines/streams/writing-to-streams/#authentication) 令牌。查询端另行配置 [Basin SQL 权限](https://developers.cloudflare.com/basin-sql/query-data/#authentication)。请勿把建表、存储或查询令牌交给网关。

```bash
set -euo pipefail
cd deploy/request-structure-log
: "${CLOUDFLARE_ACCOUNT_ID:?}" "${BUCKET:?}"
export CLOUDFLARE_ACCOUNT_ID BUCKET

cf r2 buckets create --name "$BUCKET" --storage-class Standard
cf basin-catalog enable "$BUCKET"
cf pipelines streams create --name sub2api_shapes_v1 \
  --format-type json --format-unstructured=false --schema-fields @fields.json \
  --http-enabled --http-authentication --worker-binding-enabled=false
```

记下返回的 Stream ID，确认 HTTP 入口已启用并要求鉴权。注入 `CATALOG_TOKEN` 后，在同一目录创建输出端和管道。令牌通过标准输入传递。

```bash
: "${CATALOG_TOKEN:?}"
export CATALOG_TOKEN
jq -n '{
  name: "sub2api_iceberg_v1", type: "basin_catalog",
  format: {type: "parquet", compression: "zstd"},
  config: {
    account_id: env.CLOUDFLARE_ACCOUNT_ID, bucket: env.BUCKET,
    namespace: "analysis", table_name: "request_shapes_v1",
    token: env.CATALOG_TOKEN, rolling_policy: {interval_seconds: 300}
  }
}' | cf pipelines sinks create --body @/dev/stdin
unset CATALOG_TOKEN
cf pipelines create --name sub2api_pipeline_v1 --sql "$(cat pipeline.sql)"
```

可先为上述五条 `cf` 命令分别追加 `--dry-run`，用模拟值检查请求格式。实际创建后用 `cf pipelines get <pipeline-id>` 查看状态。结构变更时同步核对 [Go 投递字段](../../backend/internal/requestshape/trace.go)、字段定义和 Iceberg 表兼容性。

## 配置和验收

1. 在所有网关实例设置以下环境变量，重建对应容器或重启进程以载入变量。继续保持采集关闭。使用仓库中的 Docker Compose 配置时，在部署目录的 `.env` 中加入以下内容。将地址替换为实际入口，通过密钥管理工具提供令牌。

   ```dotenv
   REQUEST_STRUCTURE_LOG_ENDPOINT=https://<stream-id>.ingest.cloudflare.com
   REQUEST_STRUCTURE_LOG_SEND_TOKEN=
   REQUEST_STRUCTURE_LOG_ENV=production
   ```

   | 变量 | 内容 |
   |---|---|
   | `REQUEST_STRUCTURE_LOG_ENDPOINT` | `https://<stream-id>.ingest.cloudflare.com` |
   | `REQUEST_STRUCTURE_LOG_SEND_TOKEN` | 仅发送令牌的原值，不带 Bearer 前缀 |
   | `REQUEST_STRUCTURE_LOG_ENV` | 环境标识，默认 `production` |

2. 在「系统设置 → 网关服务 → 请求结构日志」点击「测试投递」，复制追踪 ID。这一步只发送一条模拟记录。输出端每 300 秒滚动一次，另有管道处理与表提交延迟。
3. 在分析机设置 `CLOUDFLARE_ACCOUNT_ID`、`BUCKET` 和独立查询令牌 `BASIN_SQL_TOKEN`。将下方模拟 ID 替换为上一步的值，使用 [Basin SQL HTTP API](https://developers.cloudflare.com/basin-sql/query-data/#query-via-api) 查询。令牌通过标准输入传入 curl。

   ```bash
   query_basin() {
     local payload
     payload=$(jq -Rs '{query: .}') || return 1
     printf 'Authorization: Bearer %s\n' "${BASIN_SQL_TOKEN:?}" |
       curl -fsS -H @- -H 'Content-Type: application/json' --data-binary "$payload" \
         "https://api.sql.cloudflarestorage.com/api/v1/accounts/${CLOUDFLARE_ACCOUNT_ID:?}/basin-sql/query/${BUCKET:?}"
   }

   query_basin <<'SQL'
   SELECT trace_id, env, gateway_version, terminal
   FROM analysis.request_shapes_v1
   WHERE origin = 'test' AND trace_id = '00000000-0000-0000-0000-000000000000'
   LIMIT 1
   SQL
   ```

4. 预期查到 `terminal = 'test'`。若提交成功但查不到，核对环境与 ID、管道状态、[解码错误指标](https://developers.cloudflare.com/basin-pipelines/observability/metrics/#user-error-metrics) 和 Catalog 凭据。结构化流可能在接受请求后丢弃不符合 schema 的记录。
5. 选择测试入口分组并启用，发一笔无敏感内容的请求。网关每 30 秒或批次达到 4 MB 时发送。等待入表后，复制 [lookup.sql](lookup.sql) 到本地临时文件，替换环境、时间范围与使用记录的完整请求 ID，执行 `query_basin < /path/to/lookup.sql`。查运维错误时用 `ops_request_id`。时间按该轮开始时的 UTC 毫秒值，范围左闭右开。手工填写 SQL 字符串时将单引号写成两个单引号。

查询先定位 `trace_id`，再按尝试序号去重。序号 0 是用户侧，正数是上游尝试，允许重试时尚未获得后台 ID。正常单次转发应得到两行。检查 `last_attempt_no` 与实际尝试行数，分别查看两侧 `terminal`、采集完整性及两个结构字符串。失败或断连时可能缺字段，计费以使用记录为准。

验收原文开关时，将两个测试分组都纳入记录范围，只为其中一个开启原文。两个分组各发送一条测试请求，在 `instructions` 中写入「简洁」，在普通用户消息中写入「测试问题」。查询各自的入口行，仅授权组应出现 `instruction_data`，用户消息正文应在两组均不可见。按实际改写后的内容检查每次上游尝试。关闭原文并等待各实例刷新后再发一轮，确认只剩结构。

## 停用和保留

在后台关闭采集，各实例同步设置后丢弃待发送记录。队列拥塞、网络异常或进程退出可能丢失诊断记录。已发往 Cloudflare 的记录仍会保留。会话 ID、缓存键、请求标识和 User-Agent 可能含业务信息，应限制明细访问权限。按保留要求通过兼容 Iceberg 的工具清理过期行并管理快照，避免直接删除表对象。查询、存储和管道处理按 [Basin 价格](https://developers.cloudflare.com/basin/platform/pricing/) 及 R2 用量计费。
