# OpenAI 缓存补贴

## 配置

使用迁移 `254_usage_log_openai_cache_details.sql` 为 `usage_logs` 增加可空 JSONB 列。旧记录保持 NULL。已有账号默认关闭补贴。

1. 在账号管理中确认 OpenAI API Key 账号的「账号计费倍率」与实际采购一致。上游免收 Fast 加速费时，开启[上游免费 Fast](openai-account-fast.md)。账号或分组的「免费 Fast」独立控制客户优惠。
2. 在「指令缓存优化模型」中选中出站模型，开启该模型的「缓存补贴」。界面默认上限 91%，最低毛利率 15%。保存后重新连接已有 WebSocket 会话。
3. 从真实业务请求的管理员用量记录展开 Token 明细，核对上游缓存读取、分项缓存合计、用户计费缓存读取、用户少付和毛利率。连接测试下方的「缓存诊断」直接实测上游，保留原始数字。
4. 单独关闭「缓存补贴」可保留指令优化。移除优化模型会同时清除对应补贴配置。历史记录和已结算请求保持原值。

`accounts.extra` 中只为开启补贴的模型保存规则。模型匹配沿用指令优化的出站名称归一化。

```json
{
  "openai_prompt_cache_models": ["gpt-6.3-astra"],
  "openai_cache_subsidy": {
    "gpt-6.3-astra": { "limit_percent": 91, "min_margin_percent": 15 }
  }
}
```

## 结算

对每个成功的 Responses 文本请求或 WebSocket 轮次，用 `usage.input_tokens` 作分母。按响应原顺序遍历 `attribution.items` 和 `attribution.request_fields`，计入顶层指令一次。每个分项的缓存数必须在零与该项输入数之间，全部分项输入必须等于总输入。缺失汇总、分项无法核对、毛利无法确定、混合图片或包含缓存写入的请求保留原计费。

上游汇总缓存为零或命中率达到上限时不补贴。其他请求按本轮实际账号和出站模型的规则判断，不沿用上一轮的缓存量。

- `items` 只累计从头连续命中的缓存。第一个未完全命中的分项按实际命中数计入，之后的输入项不再参与补贴。输入为零的空项不打断连续命中。
- `request_fields` 独立累计。顶层指令未命中不影响输入项，输入项中断也不影响顶层字段。管理员诊断保留全部原始分项的缓存合计。
- 按响应顺序选取高于原汇总、不超过总输入乘以上限、且满足最低毛利率的最大完整分项累计值。没有符合条件的累计值时保留原汇总。

客户实付复用原有定价和优惠。采购成本使用原始用量的账号统计价乘以账号计费倍率。毛利率按（客户实付 − 采购成本）÷ 客户实付计算。

例如总输入 8,648、上游读取 6,941、分项合计 8,576，前三项累计为 4,130、7,605、7,899。91% 对应的上限是 7,869。若毛利允许，客户按 7,605 个缓存读取和 1,043 个普通输入结算。

在下发响应前完成选档。Responses API 返回计费缓存。发放补贴时按原顺序保留选中的分项缓存，其他置零。已开启补贴但本轮未发放时，按原顺序将分项对齐到上游汇总，允许截断最后一项。无法对齐时省略异常的 `attribution`。总输入、输出、总 token 数保持不变。Chat Completions 和 Messages 兼容转换使用各自协议的计费字段。

异步扣费复用本轮定价。余额、订阅、API Key 额度和用户统计使用客户计费量。账号额度保留上游原始用量的费用基数。管理员可从 `openai_cache_details` 查看上游原始数字和差额，该列不保存分项 ID 或文本。通用缓存率统计包含补贴，核对上游命中率时使用明细中的 `upstream_cache_read_tokens`。

## 回归验证

在仓库根目录运行以下测试，覆盖分项校验、HTTP 与 WS 转发、组合分组、扣费、日志持久化和用户字段范围。

```sh
cd backend
go test -tags=unit ./internal/service ./internal/service/openai_ws_v2 ./internal/handler ./internal/handler/dto ./internal/repository -run 'OpenAICache|PromptCache|UpstreamFreeFast|UsageAPIKeyModelStats|UsageLogOpenAI'
```

同步官方代码时检查各终止事件是否先于写出完成定价、用户与账号是否分别使用对应的用量，以及批量 SQL 参数顺序。官方提供等价计费和归因时，核对既有配置与历史 JSONB 的兼容性后再退役相应补丁。
