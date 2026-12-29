# 账号级 OpenAI Fast

在「账号管理 → 编辑 OpenAI 账号 → OpenAI Fast 模式」设置出站档位与客户优惠。OpenAI API Key 账号另有采购侧开关。

- **强制使用 Fast（priority）**：选中该账号后，把请求档位写为 `priority`，然后继续执行全局 Fast/Flex 策略。
- **免费 Fast**：对该账号最终以 `priority` 发出的请求，按相同请求的 Standard 价格向客户扣费。本开关不主动申请 Fast，也不免除上游费用。
- **强制使用 Ultra Fast（ultrafast）** 在上游模型和账号符合资格时，把请求档位写为 `ultrafast`，然后执行全局 Fast/Flex 策略。
- **免费 Ultra Fast** 对该账号最终以 `ultrafast` 发出的请求按 Standard 价格向客户扣费。开关对使用此账号的所有分组生效，新加入分组的账号需要单独配置。

- **上游免费 Fast** 仅在 OpenAI API Key 账号上生效。上游免收 Fast 加速费时开启。最终出站为 `priority` 时，账号额度和账号统计按原始用量的 Standard 价计算，账号统计仍优先采用自定义规则。此开关不影响出站档位、客户价格或 Ultra Fast。即使未启用[缓存补贴](openai-cache-subsidy.md)，采购设置也生效。

开关保存在 `accounts.extra` 中。

```json
{
  "openai_force_fast": true,
  "openai_free_fast": true,
  "openai_upstream_free_fast": true,
  "openai_force_ultrafast": true,
  "openai_free_ultrafast": true
}
```

未配置时均为关闭。账号或分组任一处开启强制 Ultra Fast 时，符合资格的请求优先使用 `ultrafast`。其余请求在账号或分组开启强制 Fast 时使用 `priority`，否则沿用客户端档位。最终档位继续经过全局策略。账号可同时开启强制使用和免费 Ultra Fast。

配置仅对 OpenAI 账号生效，覆盖 OAuth、Setup Token 和 API Key 文本转发，包括 Responses、Chat Completions、Messages 转换与 WebSocket 的 `response.create`。图片、视频等独立端点不额外注入此参数。已有 WebSocket 会话需要重连。

影子账号使用自身的 Fast 设置，不自动继承母账号。故障切换时按每次选中的账号计算，原始入站请求体保持可复用。

面向客户的两个免费开关仅处理各自的档位。用量记录保留实际出站档位和对应的基准费用，`actual_cost` 记录按 Standard 重算的客户扣费。

## 同步上游时的检查点

账号配置读取、校验及组合判断集中在 `backend/internal/service/openai_account_fast.go`，界面集中在 `frontend/src/components/account/OpenAIAccountFastSettings.vue`。其余接入点为：

1. `admin_account.go`：创建、编辑和 extra 更新入口的布尔值校验。
2. `openai_gateway_request_body.go`、`openai_gateway_forward.go` 使用组合后的强制档位判断。账号和分组共用从官方分组选档提取的 Ultra Fast 资格检查。
3. `openai_gateway_messages_chat_fallback.go`：转换为 Chat Completions 后应用策略，并从最终出站报文提取档位。
4. `openai_gateway_usage.go`：用实际选中的账号判断免费 Fast，继续复用原有 Standard 重算。
5. `EditAccountModal.vue`：回填开关，并在提交末尾合并配置，避免其它 extra 构建逻辑覆盖。

转发时使用选中账号的完整配置。`video_read` 在选号前按调度快照计算余额预留。快照保留四个强制与免费开关、订阅类型及 GPT-6.2 Sol 和 Astra 的 Ultra Fast 目录授权。系统按每个候选账号的最终出站档位应用客户优惠，再按价卡逐轮取最高预留金额。结算仍按实际使用的账号和各轮用量计算。

## 验证

CI 包含前后端编译。后端定向回归：

```sh
cd backend
GOMAXPROCS=1 GOMEMLIMIT=512MiB go test -p=1 -tags=unit -run '^TestOpenAIAccountFast' ./internal/service
```

前端开关回填、独立保存、关闭和切换账号的测试位于已有的 `EditAccountModal.spec.ts`，由现有 critical vitest 覆盖。
