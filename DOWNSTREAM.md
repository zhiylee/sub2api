# 二开维护与社区同步

## 二开基本原则

以尽量小的侵入和后续同步成本实现需求。优先复用官方接口和执行流程，新增逻辑尽量放在
独立文件、组件中，在官方文件只保留必要接入点；避免复制整套实现、无关重构和大范围格式调整。
不能只按改动行数判断成本，还要检查行为、数据、缓存和发布渠道是否完整兼容。
每项功能独立记录来源、后续修复和退役条件；官方完整或部分覆盖后，及时删除或收窄补丁。

自有在线升级与官方发布信息的方案见
[升级渠道实现说明](backend/dev-docs/downstream-update-channels.md)；已接入当前分支，产物以正式 Release 为准。

## 当前基线

- 官方正式版为 `v0.2.33`，提交为 `efc24fdc0bc22376cb0c5652960c4637269155b9`。[官方 Release](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.33)
- 集成分支为 `release/0.2.33`，二开版本为 `0.2.33-zy.3`，发布 tag 为 `v0.2.33-zy.3`。
- 二开来源为 `origin/release/0.2.30` 的 `99dc3b733`（`v0.2.30-zy.2`）和其后的 `origin/feat/codex-ws-prewarm` 提交 `c7c8d1c79`。

### v0.2.33 接入要点

- 官方已支持 GPT-6.3 Persistent 的解析和展示。USAGE-003 补齐尾部未知配置、Chat 转 Responses 的活跃档位和 WS 转 HTTP 换号重试时的原始档位。
- WebSocket 后续轮次经 HTTP 桥接换号时，沿用该轮刷新后的分组价格、定价时刻和客户端模型。
- 图文混合请求启用独立生图倍率时，文字和缓存按用户或模型的有效倍率结算，图片按独立倍率结算。兼容接口累计流式图片数量，避免把已出图的请求计入纯文本缓存补贴。
- 官方新增的 8K 图片迁移与二开迁移同为 253、254。迁移器按完整文件名识别并校验内容，保留四个原文件。旧库升级只执行尚未登记的文件。
- HTTP 兼容请求在每次发送前对出站副本应用缓存规则。移除账号绑定历史后重试时，保留压缩边界限制。首输出超时的原号重试独立于官方切号上限，过滤请求沿用官方备用网关限制。
- 请求结构日志在视频推理发送前采集，OAuth 沿用原压缩配置，API Key 中继沿用未压缩的请求。WS-001 的判定在鉴权、请求字段检查和安全策略之后，在模型并发和余额预留之前。

## 提交组织

官方历史保留到正式 tag，后续按特性组织二开提交。账号档位、分组倍率和缓存补贴共享用量结算逻辑，按此顺序接入。
OAuth 视频桥接按轮定价。客户优惠按每轮最终出站档位判断，保留原始账号统计成本。预留沿用请求定价时刻，计入各轮回放和抽帧预算，并参考调度快照中候选账号的强制收费档位。

用 `Downstream-Patch` 标识和下表的来源哈希定位功能提交。

```sh
git log --reverse --format='%h %s' v0.2.33..release/0.2.33
git log --format='%h %s' --grep='^Downstream-Patch: FAST-001$' v0.2.33..release/0.2.33
```

后续同步仍按功能判断官方覆盖情况；未发布的本地修正并入对应功能，已发布历史保留后续修复记录。

## 补丁清单

| 编号 | 功能 | 处理 | 上次集成提交 |
| --- | --- | --- | --- |
| BILL-001 | OpenAI 按最终出站 `service_tier` 计费 | 保留。响应档位仅用于诊断，官方自定义中转开关只保留配置兼容性 | `e11255841` |
| BILL-002 | 分组逐模型 Token 倍率 | 保留倍率优先级、组合分组余额预留、WS 逐轮及故障转移重放定价 | `198591fff` |
| CACHE-001 | OAuth 前缀与 API Key 指令缓存 | OAuth 使用官方前缀处理，保留压缩、续链保护与原始回显。API Key 保留按账号和模型配置、HTTP / WS 改写和诊断 | `84459f709` |
| USAGE-003 | GPT-6.3 Astra Persistent 用量展示 | 沿用官方活跃配置项和 Chat 序列化结果，分别记录请求档和策略后档位。计费继续使用实际档位 | `bb24e0fde` |
| PLAZA-001 | 模型广场 100M Token 费用计算 | 保留可配置的输入、输出和缓存比例试算 | `8faccd989` |
| BILL-003 | OpenAI 按模型补贴缓存 | [分项补贴、缺失分项保底与上游成本](backend/dev-docs/openai-cache-subsidy.md)，含迁移 254 | `26c9ce1b4` |
| FAST-001 | 账号级强制与免费 Fast / Ultra Fast | 保留档位优先级、优惠明细和 `253_usage_log_actual_cost_before_discount.sql` | `34ef353a9` |
| CTX-001 | Codex Desktop Page、浏览器上下文和 HTTP 桥接 | 共用官方上下文解析，在 WS 转 HTTP 每轮重放时接入 | `0d911f1e0` |
| WS-001 | 全站拒绝 Codex WebSocket 首帧预热 | 默认透传。同步时核对网关转发设置、WS 准入和回退，官方支持等价策略后迁移配置并退役 | `c7c8d1c79` |
| SETTINGS-001 | 系统设置隔离 Turnstile 密钥编辑 | 保存其他设置时省略未编辑的凭据。官方支持显式编辑、局部校验及审计后退役 | 基于 `v0.2.33-zy.1` |
| CI-001 | 固定版本 hotfix 镜像及产物版本验证 | 保留回归与 lint 修复，正式发布仅构建 Linux amd64 和 arm64 | `2228c0b43` |
| CI-002 | [二开发版流程](.github/release-tools/README.md) | 分支并行测试与构建，正式 tag 复用同一提交的安装包，核验发布结果 | `2228c0b43` |
| TEST-001 | Fast、Ultra Fast 与缓存写入回归 | 随 FAST-001 迁移，覆盖账号档位优先级、GPT-6.2 套餐资格和 30m / 12h 用量 | `34ef353a9` |
| UPD-001 | 自有在线升级、远程回退与 zy 修订排序 | 保留正式 zy 发行规则、独立缓存与安装适配，沿用官方发版前版本校验 | `ec68fd056` |
| UPD-002 | 独立展示官方发布与新版提示 | 保留官方版本查询、独立缓存和前端提示 | `ec68fd056` |
| MON-001 | 渠道监控缓存命中率仅使用客户流量 | 系统账号继续计入渠道请求量，缓存指标按用户排除 | `a21d53166` |
| SHAPE-001 | [请求结构日志](deploy/request-structure-log/README.md) | 保留入站与上游结构、流式终态、可选的分组指令采集和异步投递。同步时核对准入顺序及 HTTP、WS 的发送与终态回调，官方覆盖后按协议退役接入点 | `e0b5394d0` |
| USAGE-001 | 管理后台用量按用户、全部、系统查看 | 范围应用到明细、图表、筛选和导出，兼容官方 Excel 数值费用列 | `c14010778` |
| USAGE-002 | 管理员和用户用量统计默认选中「今日」 | 首次打开和重置按浏览器本地日期查询。官方覆盖相同行为后退役 | `dfa560d89` |
| USAGE-004 | [管理员使用记录延迟详情](backend/dev-docs/admin-usage-latency.md) | 保持首字、总耗时和 TPS 原口径。同步时核对迁移 255、批量读写、HTTP 读体、WS 分片读取与逐轮重放计时、受限密钥。官方支持相同口径后按协议退役，保留历史数据兼容 | 本仓库独立实现 |
| BUILD-001 | Go 1.27.4 工具链 | 自 `v0.2.23` 起由官方覆盖 | `1786061f7` |
| TIMEOUT-001 | OpenAI HTTP Responses 首输出策略 | 保留系统设置、媒体计时和原账号的超时重试 | `4bd1192a6` |
| SEARCH-001 | OpenAI API Key 账号 Alpha Search | 保留单独和批量设置，凭据或代理变更时清理探测结果 | `5b567214b` |
| ERROR-001 | 上游错误策略默认值 | 保留池模式重试状态码和 API Key 自定义错误码的系统默认值与账号覆盖 | `605863650` |
| GPT63-001 | GPT-6.3 Astra | 自 `v0.2.29` 起使用官方实现，提前引入的补丁全部退役 | `94dcd4c17`、`9e567850d`、`ba7d785b3` |

GPT-6.2 / 6.3 的 Codex OAuth 前缀由 `applyCacheableCodexDefault` 和官方 transform 处理。
前导 `configuration_update` 和 `additional_tools` 保持原位。首条消息为 system 时就地改为 developer，已有 developer 时直接复用。
需要合成默认指令时仅处理一次。原生 `compaction_trigger` 和 `/responses/compact` 仅在顶层补默认指令，续链不补前缀。
向客户端回显时，按原始请求还原上游返回的 input 和 instructions。API Key 规则独立维护在 `openai_prompt_cache.go`。

HTTP Responses 与 WS 转 HTTP 每轮重放共用 `backend/internal/pkg/codexcontext` 中的官方预筛选和归一化。
官方支持的 Page、`agent.browser_tabs` 和其他 `agent.*` 上下文沿用各自的文本校验和格式。
带真实 `call_id` 的工具输出继续走官方工具输出校验。

WS-001 在「系统设置 → 网关转发」提供「全站拒绝 Codex 预热」开关。
全局设置 `reject_codex_prewarm` 默认关闭，未配置时透传。保存后当前进程刷新转发设置，
其他实例按现有 60 秒缓存周期更新。已建立的连接继续按原有流程处理。
开启后，网关检查每条新连接的首帧。仅当帧类型为 `response.create`、`generate` 为布尔值 `false`、
Codex 元数据中 `request_kind=prewarm` 且没有前序响应 ID 时，网关才拒绝预热。
请求类型优先取帧内元数据，缺失时取握手头。
网关返回 `unsupported_parameter` 错误帧并正常关闭连接，不占用模型请求并发或预留余额。
该策略独立于网关主动预热配置 `gateway.openai_ws.prewarm_generate_enabled`。

启用后重新打开空闲会话，确认日志出现 `openai.websocket_codex_prewarm_rejected` 且该预热没有用量。
用同一会话连续发送两条消息，检查首轮是否携带完整上下文、第二轮能否引用上游响应 ID。
客户端回退重连可能增加首轮等待时间。若客户端无法回退，关闭开关后重连即可恢复透传。

MON-001 和 USAGE-001 共用 `backend/internal/pkg/systemusage` 的系统用户清单。
`SUB2API_SYSTEM_USER_IDS` 支持逗号分隔的用户 ID，默认使用 `1`，显式传空值时清单为空。
迁移时一并核对渠道缓存采样、后台查询条件、图表缓存键及多页导出的用量范围。

Fast 配置存储在 `accounts.extra`。免费 Fast 和免费 Ultra Fast 复用 30m / 12h 用量桶，
以同一份 token 和定价重算 Standard 客户扣费，保留实际档位和对应的总费用。
账号设置、分组设置和全局策略的优先关系见
[账号级 Fast 说明](backend/dev-docs/openai-account-fast.md)。

TIMEOUT-001 将 HTTP Responses 的两档首输出等待时长和原号重试开关存入现有系统设置表。
等待时长未设置时从启动配置继承，WS v2 透传从启动配置读取。原号重试默认关闭，开启时每个请求在首次首输出超时后最多增加一次原号尝试。
同步官方时核对 Responses 的首输出计时、原账号准入、媒体流空闲间隔和管理后台设置。官方覆盖相同行为后，逐项退役二开接入。

BILL-002 把 `group_rate_multiplier` 存在现有分组 `model_pricing` 价卡。按客户端模型名匹配，
用户专属倍率优先，随后是模型倍率和分组倍率，Token 计费再叠加订阅高峰倍率。
只有倍率的价卡沿用现有单价来源。主要规则在 `backend/internal/service/group_model_rate.go`，
使用现有用量日志倍率列与分组接口。迁移或退役时一并核对认证缓存、利润门、在途余额预留、
WebSocket 逐轮刷新、密钥选组选项和模型广场。

UPD-001 / UPD-002 参考历史 `7af4074ea`、`79824dd94`、`2db65f778` 的行为重新收窄，
未整批恢复旧实现。官方的下载、校验、替换、操作锁和重启流程继续保留。
自有发行规则位于 `backend/internal/pkg/distribution`；官方查询、接口、缓存方法和前端提示
分别放在独立文件中。两项功能及其发布适配归为一个功能提交，后续可按这些文件边界部分退役。
官方支持可配置更新源、zy 修订或官方发布提醒时，逐项检查并退役相应适配，不能只替换仓库地址。
完整自有发布使用 `vX.Y.Z-zy.N`。从 `v0.2.28-zy.2` 之后的版本起，正式发布构建 Linux amd64 和 arm64 的安装包和镜像，并发布 `checksums.txt`。simple 模式缺少安装包，禁止用于正式自有 zy 发布。
日常发版用 `python3 .github/release-tools/ship.py --notes /tmp/changes.md` 预览，确认后追加 `--publish`。
脚本在集成分支提交版本号和发布说明，等待 CI 与安全扫描通过后推送注解 tag。Release 再校验 tag、VERSION、提交及安装包。
Release 页的一键安装命令从对应版本 tag 获取自有安装脚本，避免使用仍镜像官方代码的 `main`。

## 下次升级

1. 确认官方正式 tag 和 commit，从该 tag 创建新的 `release/<版本>`。
2. 对照本表及后续修复，逐项检查官方是否完整或部分实现相同行为。
3. 按依赖顺序用 `git cherry-pick -n` 迁移，处理冲突并收窄官方已覆盖的补丁。
4. 更新本表的来源、功能标识和集成说明。发布时再提交对应的 `VERSION`。
5. 本地 Go lint 通过后按特性提交，推送集成分支并跟进 CI 和 Security Scan。

功能退役时必须连同其后续修复、消费者、已有配置和数据兼容性一起检查。

## 同步验证

在 `backend/` 使用与 `.github/workflows/backend-ci.yml` 一致的 Go 1.27.5 与 golangci-lint v2.14.0。目标平台沿用 `.github/release-tools/ship.py` 的设置。

```sh
GOTOOLCHAIN=go1.27.5 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 golangci-lint run --timeout=30m ./...
```

根据 lint 报错修复并重跑，检查通过后提交。推送分支后由 CI 执行单测、集成测试、前后端构建和脚本检查。
只有 VERSION 为与分支匹配的 `X.Y.Z-zy.N` 时，分支 CI 才上传前端文件和构建候选安装包。

本次升级信息见 [v0.2.33-zy.3 发布说明](deploy/releases/v0.2.33-zy.3.md)。
