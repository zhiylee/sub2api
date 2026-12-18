# 二开维护与社区同步

## 二开基本原则

以尽量小的侵入和后续同步成本实现需求。优先复用官方接口和执行流程，新增逻辑尽量放在
独立文件、组件中，在官方文件只保留必要接入点；避免复制整套实现、无关重构和大范围格式调整。
不能只按改动行数判断成本，还要检查行为、数据、缓存和发布渠道是否完整兼容。
每项功能独立记录来源、后续修复和退役条件；官方完整或部分覆盖后，及时删除或收窄补丁。

自有在线升级与官方发布信息的方案见
[升级渠道实现说明](backend/dev-docs/downstream-update-channels.md)；已接入当前分支，产物以正式 Release 为准。

## 当前基线

- 官方正式版为 `v0.2.29`，提交为 `b0d97176144fddc6e860a011bb43e10397650165`。 [官方 Release](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.29)
- 集成分支为 `release/0.2.29`，二开版本为 `0.2.29-zy.5`，发布 tag 为 `v0.2.29-zy.5`。
- 二开来源为 `release/0.2.28` 的 `70484ffdc`，包含 `v0.2.28-zy.2` 之后的 Linux 发布配置。

## 提交组织

按依赖顺序迁移出站档位计费、账号档位、Codex 上下文、自有发布与升级、逐模型倍率、优惠明细、监控缓存指标和系统用量。
保留账号级 Alpha Search 和系统级 HTTP Responses 首输出策略、上游错误策略。Go 1.27.5 由官方模块、Docker、CI 和发布流程提供。

用 `Downstream-Patch` 标识和下表的来源哈希定位功能提交。

```sh
git log --reverse --format='%h %s' v0.2.29..release/0.2.29
git log --format='%h %s' --grep='^Downstream-Patch: FAST-001$' v0.2.29..release/0.2.29
```

后续同步仍按功能判断官方覆盖情况；未发布的本地修正并入对应功能，已发布历史保留后续修复记录。

## 补丁清单

| 编号 | 功能 | 处理 | 迁移单元与来源 |
| --- | --- | --- | --- |
| BILL-001 | OpenAI 按最终出站 `service_tier` 计费 | 保留。响应档位仅用于诊断，官方自定义中转开关只保留配置兼容性 | `b05be22c4` |
| BILL-002 | 分组逐模型 Token 倍率 | 保留倍率优先级、组合分组余额预留、WS 逐轮及故障转移重放定价 | `82f6c9bea`、`f440e5e71` |
| BILL-003 | OpenAI 按模型补贴缓存 | [分项补贴、缺失分项保底与上游成本](backend/dev-docs/openai-cache-subsidy.md)，含迁移 254 | 缓存诊断 `54768a7a8`，分项补贴 `a39236f8e`，后续改动见 `Downstream-Patch: BILL-003` |
| FAST-001 | 账号级强制与免费 Fast / Ultra Fast | 保留档位优先级、优惠明细和 `253_usage_log_actual_cost_before_discount.sql` | `a62901bf1`、`cc124fcb8`、`60c5706fa`、`ee385c7da` |
| CTX-001 | Codex Desktop Page、浏览器上下文和 HTTP 桥接 | 共用官方上下文解析，在 WS 转 HTTP 每轮重放时接入 | `4f1a5c9e4` |
| CI-001 | 固定版本 hotfix 镜像及产物版本验证 | 保留回归与 lint 修复，正式发布仅构建 Linux amd64 和 arm64 | `9dff8dd78`、`d04bf827d`、`70484ffdc` |
| CI-002 | [二开发版流程](.github/release-tools/README.md) | 分支并行测试与构建，正式 tag 复用同一提交的安装包，核验发布结果 | `Downstream-Patch: CI-002` |
| TEST-001 | Fast、Ultra Fast 与缓存写入回归 | 随 FAST-001 迁移，覆盖账号档位优先级、GPT-6.2 套餐资格和 30m / 12h 用量 | 同 FAST-001 |
| UPD-001 | 自有在线升级、远程回退与 zy 修订排序 | 保留正式 zy 发行规则、独立缓存与安装适配，沿用官方发版前版本校验 | `d123c2453` |
| UPD-002 | 独立展示官方发布与新版提示 | 保留官方版本查询、独立缓存和前端提示 | `d123c2453` |
| MON-001 | 渠道监控缓存命中率仅使用客户流量 | 系统账号继续计入渠道请求量，缓存指标按用户排除 | `6e9d6fd4d` |
| SHAPE-001 | [请求结构日志](deploy/request-structure-log/README.md) | 保留入站与上游结构、流式终态、可选的分组指令采集和异步投递。同步时核对准入顺序及 HTTP、WS 的发送与终态回调，官方覆盖后按协议退役接入点 | 本仓库独立实现 |
| USAGE-001 | 管理后台用量按用户、全部、系统查看 | 范围应用到明细、图表、筛选和导出，兼容官方 Excel 数值费用列 | `f490cdc40` |
| USAGE-002 | 管理员和用户用量统计默认选中「今日」 | 首次打开和重置按浏览器本地日期查询。官方覆盖相同行为后退役 | `932631f63` |
| BUILD-001 | Go 1.27.4 工具链 | 自 `v0.2.23` 起由官方覆盖 | `1786061f7` |
| TIMEOUT-001 | OpenAI HTTP Responses 首输出策略 | 保留系统设置、媒体计时和原账号的超时重试 | `a79a713c2` |
| SEARCH-001 | OpenAI API Key 账号 Alpha Search | 保留单独和批量设置，凭据或代理变更时清理探测结果 | `b573ea3f1` |
| ERROR-001 | 上游错误策略默认值 | 保留池模式重试状态码和 API Key 自定义错误码的系统默认值与账号覆盖 | `97673acea` |
| GPT63-001 | GPT-6.3 Astra | 自 `v0.2.29` 起使用官方实现，提前引入的补丁全部退役 | `94dcd4c17`、`9e567850d`、`ba7d785b3` |

HTTP Responses 与 WS 转 HTTP 每轮重放共用 `backend/internal/pkg/codexcontext` 中的官方预筛选和归一化。
官方支持的 Page、`agent.browser_tabs` 和其他 `agent.*` 上下文沿用各自的文本校验和格式。
带真实 `call_id` 的工具输出继续走官方工具输出校验。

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
3. 对仍需保留的补丁按依赖顺序使用 `git cherry-pick -x`；部分重叠的补丁重新收窄。
4. 更新本表的来源、功能标识和集成说明。发布时再提交对应的 `VERSION`。
5. 限制本地并发，运行受影响的回归。发布前由 CI 完成全量测试和构建。

功能退役时必须连同其后续修复、消费者、已有配置和数据兼容性一起检查。

## 本地验证

在仓库根目录执行，Go 使用 `backend/go.mod` 对应的工具链。

```sh
GOMAXPROCS=1 GOMEMLIMIT=768MiB go -C backend test -p=1 -parallel=1 -tags=unit -count=1 \
  -run '^Test(Normalize(PageContext|Codex)|Codex(PageContext|CallOutputGate)|PrepareOpenAIWSHTTPBridgeBody|OpenAIAccountFast|EvaluateOpenAIFastPolicy|ApplyOpenAIFastPolicyTo|GPT62|ResolveBillingServiceTier|ResolveOpenAIServiceTierBilling|ApplyServiceTierBillingResolution|OpenAICacheWrite|OpenAIGatewayServiceRecordUsage_|GroupModelRate)' \
  ./internal/pkg/codexcontext ./internal/service ./internal/handler
pnpm --dir frontend exec vitest run --maxWorkers=1 --minWorkers=1 --no-file-parallelism \
  src/components/account/__tests__/EditAccountModal.spec.ts \
  src/components/admin/channel/__tests__/PricingEntryCard.modelDefaultPrice.spec.ts \
  src/components/modelPlaza/__tests__/PlazaModelPricingTable.spec.ts \
  src/views/user/__tests__/KeysView.spec.ts \
  src/i18n/__tests__/localeKeyCompleteness.spec.ts
NODE_OPTIONS=--max-old-space-size=2048 pnpm --dir frontend run typecheck
git diff --check
```

以下命令检查在线升级与发布适配。

```sh
GOMAXPROCS=1 GOMEMLIMIT=1GiB go -C backend test -p=1 -parallel=1 -tags=unit -count=1 \
  -run '^Test(CompareVersions|ReleaseTags|UpdateService|UpdateCacheReleaseChannels|SystemHandler)' \
  ./internal/pkg/distribution ./internal/service ./internal/repository ./internal/handler/admin
NODE_OPTIONS=--max-old-space-size=768 pnpm --dir frontend exec vitest run \
  --maxWorkers=1 --minWorkers=1 --no-file-parallelism \
  src/components/common/__tests__/VersionBadge.spec.ts \
  src/composables/__tests__/useUpstreamRelease.spec.ts \
  src/stores/__tests__/app.version.spec.ts \
  src/stores/__tests__/app.spec.ts \
  src/api/__tests__/admin.system.rollback.spec.ts \
  src/i18n/__tests__/localeKeyCompleteness.spec.ts
python3 -m unittest discover -s .github/release-tools -p 'test_*release*.py'
bash deploy/tests/install-downstream-test.sh
bash deploy/tests/install-github-token-test.sh
```

在线升级前端回归已接入 `make test-frontend-critical`，发布和安装脚本回归已接入 CI。

本次升级信息见 [v0.2.29-zy.5 发布说明](deploy/releases/v0.2.29-zy.5.md)。
