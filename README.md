# Bendan Bot

一个 Telegram 的 [@bendan_bot](https://t.me/bendan_bot)

## 功能

目前包含以下指令或功能：

- 对消息回复 `/*`。如 `/吃`，Bot 发送一个 `a 吃了 b ！`
- 对消息回复 `/* *`。如 `/吃 豆腐`，Bot 发送一个 `a 吃 b 豆腐！`
- 直接发送或回复 `/me *`。如 `/me 喝醉了`，Bot 发送一个 `a 喝醉了！`
- 对消息回复 `//pin`，Bot 将消息置顶（若有权限），最多保留 10 条由 Bot 置顶的消息
- 直接发送或回复 `//whoami`，Bot 发送指令调用者 ID、当前群组 ID
- 直接发送或回复 `/没关系`、`/没事的`，生存鼓励师猫猫发送一条“没关系……”句子
- 识别具有跟踪参数的 URL，并自动净化它们
- 直接发送或回复 `？`，Bot 回复一个 `？`
- 直接发送或回复 `看看…`，Bot 半随机地回复一个内容
- 直接发送或回复 `是…吗`、`有…吗`、`是…还是…`、`有…还是…`，Bot 半随机地回复一个内容
- 直接发送或回复 `是不是…`、`有没有…`、`会不会…`、`能不能…`、`…行不行`、`这么有…`，Bot 半随机地回复一个内容
- 直接发送或回复 `//lang code` 执行代码（可多行），目前支持 Go、JavaScript，如 `//js Math.sin(45)`
- 直接发送或回复 `/ai <问题>`，Bot 调用 AI 回答；引用一条消息后发送 `/ai <指令>`（如 `总结`、`翻译成英文`），Bot 将被引用消息与指令一起交给 AI 处理
- 直接发送或回复 `/aiws <问题>`：Bot 先把问题提炼成最佳搜索关键词，再通过 Tavily 联网检索 5 条结果，然后交给 AI 总结并附引用编号（`[1][2]`）；回复末尾列出来源链接（需要配置 `ai_search_api_key`）。引用消息后的 `/aiws` 同 `/ai`，会把被引用消息一起带去用于关键词提炼
- `/ai`、`/aiws` 的回复使用 Telegram Rich Messages 渲染 Markdown（标题、列表、表格、代码块等）；私聊会边生成边预览草稿，群组与频道只在生成结束后发送最终内容。富文本不可用或解析失败时自动退回纯文本，也可配置 `ai_rich_messages` 整体关闭
- 直接发送 `/aicfg`，Bot 回复当前使用的 AI provider 与可用列表；发送 `/aicfg <provider>` 切换自己使用的 provider（保存在 MongoDB，需要配置 `db_uri`）
- 转发 Telegram channel 消息到 Twitter、Mastodon

## 部署到 Vercel

你可以 Fork 本仓库，然后一键部署到 Vercel。需要在 Vercel ENV 中配置如下变量：

- `BOT_TOKEN`：Telegram Bot 的 Token
- `REFRESH_KEY`：用于第一次触发 Webhook 配置的密钥
- `WEBHOOK_SECRET`：（推荐）Webhook 的 secret token。配置后注册 webhook 时会带上它，`/hook` 会校验 `X-Telegram-Bot-Api-Secret-Token`，不匹配的请求返回 401；不配置则不做鉴权
- `WEBHOOK_URL`：（推荐）部署对外访问的基地址，如 `https://your-domain.vercel.app`。不配置时依次回退 `VERCEL_PROJECT_PRODUCTION_URL`、`VERCEL_URL`（后者每次部署都会变，容易把线上 webhook 弄断）
- `QSTASH_TOKEN`：（推荐）Upstash QStash 的 token。配置后 `/hook` 只做鉴权与入队并立刻返回 200，update 由 QStash 投递到 `/work` 异步处理；不配置则退回同步处理
- `QSTASH_CURRENT_SIGNING_KEY` / `QSTASH_NEXT_SIGNING_KEY`：（配置 `QSTASH_TOKEN` 时必填）QStash 的签名密钥，`/work` 用它们校验 `Upstash-Signature`。两者都必须配置，缺任意一个 `/work` 都会返回 503
- `WORK_MAX_SECONDS`：（可选）`/work` 处理单个 update 的时间预算，默认 240 秒。需小于函数的 maxDuration，留出收尾时间
- `QSTASH_TIMEOUT`：（可选）QStash 等待 `/work` 响应的超时，默认 `300s`。需不小于函数的 maxDuration，否则 QStash 会在 `/work` 还在运行时提前放弃并重试
- `DB_URI`：（可选）MongoDB 的连接 URI。用于置顶、转发功能，以及 `/aicfg` 保存各用户的 AI provider 偏好，不需要这些功能则不配置
- `DB_NAME`：（可选）MongoDB 的数据库名称。同上，可不配置
- `FORWARD_CONFIG`：（可选）转发功能配置，JSON 字符串，具体字段见 [部署到 Server](#部署到-Server)。无需该功能则不配置
- `AI_PROVIDERS`：（可选）可用的 AI provider 列表，逗号分隔，**第一个为默认**。如 `google,openai,xiaomi`。不配置则回退 `AI_PROVIDER`，再不配置则默认 `google`
- `AI_<NAME>_API_KEY`：对应 provider 的 API Key，`<NAME>` 为 provider 名转大写，如 `AI_GOOGLE_API_KEY`、`AI_OPENAI_API_KEY`、`AI_XIAOMI_API_KEY`
- `AI_<NAME>_BASE_URL`：（可选）OpenAI 兼容端点地址，如 `https://api.openai.com/v1`。仅非 `google` 的 provider 需要，不配置则使用 OpenAI 官方地址
- `AI_<NAME>_MODEL`：该 provider 使用的模型。`google` 不配置时默认 `gemini-3.5-flash`；其他 provider 必须显式配置
- `AI_<NAME>_VISION_MODEL`：（可选）主模型不支持图片输入时，用于预先分析图片的模型。`google` 不配置时默认 `gemma-4-31b-it`；其他 provider 不配置则直接把图片交给主模型
- `AI_API_KEY` / `AI_MODEL` / `AI_VISION_MODEL`：（兼容旧配置）仅对 `google` 生效。Google AI Studio 的 API Key 可在 https://aistudio.google.com/app/apikey 申请
- `AI_SEARCH_API_KEY`：（可选）Tavily Search 的 API Key，用于 `/ai` 命令联网检索。配置后 Bot 会先调用 Tavily 搜索 5 条结果再交给 AI 总结，并在回复末尾附上来源链接。不配置则不启用搜索。申请地址 https://tavily.com
- `AI_RICH_MESSAGES`：（可选）是否用 Telegram Rich Messages 渲染 `/ai`、`/aiws` 的回复，默认开启。设为 `false` / `0` / `off` / `no` 时退回纯文本输出（AI 也不会再使用 Markdown 排版）

除 `google`（Gemini）外，其余 provider 一律按 OpenAI 兼容协议（`/chat/completions`）接入，因此 DeepSeek、Moonshot、OpenRouter、one-api、小米等只要提供 base URL 与 API Key 即可，无需改代码。

设置完成后，访问 `https://your-domain.vercel.app/?key=<refresh_key>` 对 Webhook 初始化即可。

### Webhook 与异步处理

Telegram 只等待约 60 秒，超时或非 2xx 都会重投同一个 update；而 Vercel 的 Go runtime 在响应返回后会冻结实例，后台 goroutine 无法存活，也没有 `waitUntil` 或流式响应可用。因此耗时处理（尤其是 `/ai`、`/aiws`）不能放在 webhook 请求里同步完成。

配置 `QSTASH_TOKEN` 后，请求链路变为：

1. `/hook`：校验 `WEBHOOK_SECRET` → 把原始 update 投递给 QStash（`Upstash-Deduplication-Id: tg-<update_id>`）→ 立刻返回 200；投递失败返回 500，让 Telegram 重投。
2. QStash 负责去重、重试与超时控制，把 update 投到 `/work`。
3. `/work`：校验 `Upstash-Signature` → 用 MongoDB 的 `update_id` 唯一索引抢占处理权（已处理过则直接返回 200）→ 执行命令 → 返回 200。

注意事项：

- **函数时长**：在 Dashboard → Settings → Functions（启用 Fluid Compute 时在 Advanced Settings）调高 **Default Max Duration**，并保持 `WORK_MAX_SECONDS` < maxDuration ≤ `QSTASH_TIMEOUT`。`vercel.json` 使用 `builds` 时无法再通过 `functions` 单独配置 `maxDuration`（两者互斥）。可用 `vercel inspect <部署 URL> --json` 查看每个函数实际的 `timeout`。
- **去重记录**：`updates` 集合保存 `(update_id, 创建时间)`，唯一索引 + 48 小时 TTL，在访问 `/?key=<refresh_key>` 时随其他索引一起创建。未配置 `DB_URI` 时去重失效（放行并打日志）。
- **超时收尾**：`/work` 超出 `WORK_MAX_SECONDS` 时，AI 回复会刷出已生成的内容并标注“已超时截断”，而不是把消息停在“思考中…”。函数被平台强制回收时，该 update 仍会丢失（第一版未做 processing 态回收）。
- **用量**：QStash 免费档每天 1000 条消息（重试也计数），超出后 `/hook` 会返回 500 并依赖 Telegram 重投。

## 部署到 Server

您需要做的是，在根目录创建 `.config` 文件，并做如下配置：

```json
{
  "bot_token": "...",
  "refresh_key": "secret",
  "db_uri": "mongodb+srv://...",
  "db_name": "bendan",
  "ai_providers": "google,openai,xiaomi",
  "ai_google_api_key": "Google AI Studio 的 API Key（也可继续用旧的 ai_api_key）",
  "ai_google_model": "gemini-3.5-flash（可选，默认即此值；也可继续用旧的 ai_model）",
  "ai_google_vision_model": "gemma-4-31b-it（可选；也可继续用旧的 ai_vision_model）",
  "ai_openai_api_key": "OpenAI 的 API Key",
  "ai_openai_model": "gpt-4o-mini",
  "ai_xiaomi_api_key": "小米的 API Key",
  "ai_xiaomi_base_url": "小米的 OpenAI 兼容端点，如 https://…/v1",
  "ai_xiaomi_model": "mimo-…（非 google 的 provider 必须配置模型）",
  "ai_search_api_key": "Tavily Search 的 API Key（可选；不配置则 /aiws 不联网）",
  "ai_rich_messages": "false（可选；关闭后 /ai、/aiws 的回复退回纯文本）",
  "forward_config": {
    "group": {
      "id": "channel 关联群组 ID，可通过 //whoami 指令查询",
      "owner": "群组所有者 ID，用于后续转发交互鉴权"
    },
    "twitter": {
      "consumer_key": "Twitter 应用ID，在 developer.twitter.com 创建应用",
      "consumer_secret": "Twitter 应用密钥，同上",
      "user_token": "对应 Twitter 用户的 Access Token，单用户可在 developer.twitter.com 生成，或多用户基于应用的 OAuth1 授权",
      "user_secret": "user_token 对应的 secret"
    },
    "mastodon": {
      "endpoint": "如 https://mastodon.social",
      "token": "Preferences - Development 中创建应用得到"
    },
    "allowed_tags": ["随原文一起转发的 tag"]
  }
}
```

以上参数同 [部署到 Vercel](#部署到-vercel)，配置完成后直接运行主程序即可。

## 隐私

受 Telegram Bot API 限制，无法获取所有已置顶消息，以用于“仅保留 10 条置顶”功能。

因此需要将由 Bot 置顶的消息存储下来，但也仅存储了 `(置顶消息ID, 群组ID, 置顶时间)` 用于取消老的消息置顶，该 Bot **_不会存储任何与消息内容有关的信息_**。

使用 `/aicfg <provider>` 时，会额外存储 `(用户ID, provider 名, 更新时间)`，仅用于记住你选择的 AI provider。

## License

Bendan Bot is licensed under the [MIT License](https://github.com/sxyazi/bendan/blob/master/LICENSE).
