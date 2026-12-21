# deepseek-flash 官方参数契约对照（2026-12-18 整理；2026-12-21 补文本协议探针/基线）

- 模型：`deepseek-flash`（DeepSeek-V4.1-Flash）；对照型号 `deepseek-v4-pro`（DeepSeek-V4-Pro-0813）。旧模型名 `deepseek-v4-flash`、`deepseek-v4-flash-vision-exp` 仍可调用，实际由 DeepSeek-V4.1-Flash 提供服务。
- 官方文档来源：DeepSeek API 文档冻结快照（2026-09-24 抓取，19 个页面，见参考包 `DeepSeek-V4.1-Flash_test_tools_20261012/official/官方来源索引.md`；整理自同目录 `官方字段与事件字典.md` 与 `sources/SRC-*.txt`）。**2026-12-18 未联网重新核对官网**；每次正式准入前按当时官网刷新本表。
- 基线实测：`profiles/deepseek-flash.yaml` + `baselines/deepseek-flash/*.json`（2026-12-21 刷新 208 条 probe 与默认兼容用例；`feat/quality-sanity` 工作树，基础版本 `1d5111a`；latency/cache 仍为 2026-12-18 数据）。
- 性质：字段层契约，不是通过清单。「请求被接受」不等于参数语义生效；不把通用平台 Schema 的全部枚举自动归给本型号。
- 标记：`[C]` 通用采样/协议参数；`[M]` 模型能力相关；`[P]` 协议兼容/忽略字段。
- 覆盖列：**参考包** = 参考包 `cases.json`（524 行素材，356 条启用素材）；**我们** = 当前 `llm-api-test`（默认 53 条 compat + 208 条 probe）。

## 1. 模型级能力（官方模型兼容表）

| 能力 | 官方要点（deepseek-flash / deepseek-v4-pro） | 参考包覆盖（代表用例） | 我们现状（208 probes） |
|---|---|---|---|
| 思考模式 | 两型号都支持非思考与思考模式，**默认开启**，effort 默认 `high`；切换字段见 §5 | `default_thinking`、`thinking_disabled_only_*`、`effort_*`、`thinking_required_tool`、`ignored_budget`、`tool_thinking_*` | 能力 probe 覆盖三协议 thinking/effort 档位与映射值（minimal/medium/xhigh/ultra）、默认思考、非法值、summary、budget ignored、思考+强制工具、三协议 reasoning/thinking 历史回传（带/不带 tools）、思考预算耗尽（facts `budget_exhausted`）；默认用例含 thinking/reasoning 冒烟与 `thinking-tool-*` 完整闭环；facts `reasoning_present` / `tool_call_present` |
| 上下文长度 | 两型号 1M | `intentional_truncation` 等截断类；无 1M 全量测试 | benchmark `--input-tokens`（性能非兼容）；多轮契约默认用例已补；无 1M 上下文上限兼容测试 |
| 输出长度 | 最大 384K；chat `max_tokens` 1..393216（默认非思考 8K / 思考 64K / effort=max 时 128K）；FIM 最大补全 4K | `error_max_tokens_zero/negative`、`zero_output_limit`、`negative_output_limit`、`intentional_truncation` | probe max token 0/-1 ×3（chat 另有 `max_tokens-field-0/-below`、`max-tokens-upper/over` 393216/393217 与 `max_completion_tokens-0`）、三协议 thinking-budget（`budget_exhausted`）；默认 `*:truncation` 验证截断终态；chat 默认用例仍发 `max_completion_tokens`（官方字段是 `max_tokens`，见 §10） |
| JSON Output | 两型号支持；chat 仅 `response_format.type=json_object`（prompt 必须含 json 字样并给样例，可能返回空 content）；responses `text.format` 支持 text / json_object / json_schema | `json_True/False`、`json_escape_True/False`、`invalid_response_format`、`compat_text` | 默认 `chat:response_format`（json_object）、`responses:text.format`（json_schema）、`responses:text.verbosity`；probe 覆盖 response_format / text.format 各类型 + invalid + JSON 转义断言（`json_escape_ok`） |
| Tool Calls | 两型号支持；仅 function 工具；名称唯一且约束见 §6；strict 模式（Beta）；思考模式支持工具调用（历史 `reasoning_content` 需回传）；中途插入工具调用仅 Anthropic/Responses 支持，Chat 不支持（但 Chat 支持中途插入 system） | `tool_True/False`、`tool_choice_*`、`multi_tool_*`、`tool_schema_*`、`tool_thinking_*`、`custom_apply_patch*` | 默认 `tool-call`/`tool-use` + `multi-tool`（distinct receipts）+ `thinking-tool-*`（显式思考闭环）闭环；probe 覆盖 tool_choice 模式、tool name/schema 边界、strict 输出校验（`tool_args_schema_ok`）、multi-tool、custom/builtin、thinking+tool、messages disable_parallel/cache_control |
| Responses API | 两型号支持；支持/忽略/不支持字段见 §3 | 大量 `compat_*`、`responses_logprobs`、`custom_apply_patch*` | 默认 17 条 + 81 条 probe（10 采样 + 55 能力 + 16 视觉） |
| Anthropic API | 两型号支持，base_url `https://api.deepseek.com/anthropic`；header 与字段支持情况见 §4；Claude 模型名映射：`claude-opus*`→v4-pro，`claude-haiku*`/`claude-sonnet*`→flash，不支持的模型名→flash | `anthropic_bearer`、`compat_*`、`ignored_budget`、`ignored_compatibility_fields` | 默认 15 条 + 55 条 probe（15 采样 + 31 能力 + 9 视觉），走 anthropic 风格 config |
| 对话前缀续写（Beta） | 两型号支持；需 base_url `https://api.deepseek.com/beta`；最后一条 assistant 消息 + `prefix: true`；思考模式可带 `reasoning_content`（Beta） | `prefix_beta_observe` | 无 |
| FIM 补全（Beta） | 两型号**仅非思考模式**支持；base_url `https://api.deepseek.com/beta`；completions API 带 `prompt`/`suffix`；最大补全 4K | 未见启用用例 | 无 |
| 图像理解 | **仅 deepseek-flash 支持**，v4-pro 不支持；格式/大小/角色限制见 §7 | `vision_*`、`image_*`、`two_images`、`file_data_inline_image`、`image_tool_output` 等大量用例 | **已覆盖**：39 条 vision probe（内联 PNG/JPEG/GIF/WebP、detail、MIME mismatch、file_data、developer role、两图、corrupt、角色、missing/two sources）；外部 URL/Files API/尺寸上限未覆盖 |
| 并发限制 | flash 2500 / v4-pro 500；账号粒度、与 API key 无关；超限返回 429；可用 `user_id` 做 KVCache/调度隔离 | 参考包不做容量压测 | latency/throughput 并发、`--rps/--duration` rate 模式（性能/容量，不是 compatibility probe） |
| 计费与缓存 | 定价见 SRC-002；上下文硬盘缓存默认开启，命中字段 `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens`，规则见 §8 | `cache` 用例、`performance*` 素材 | `cache` 命令（session/groups）覆盖三协议，实测见基线 |

## 2. Chat Completions 参数（POST /v1/chat/completions）

| 参数 | 标记 | 官方取值 / 行为 | 参考包覆盖 | 我们现状 |
|---|---|---|---|---|
| `model` | C | `deepseek-flash` 或 `deepseek-v4-pro` | 全部用例 | 默认全部用例 |
| `messages` | C | role: `system`/`user`/`assistant`/`tool`；`system.content` 字符串；`user`/`tool.content` 可为字符串或块数组（`text`、`image_url`{url,detail}、`file`{file_id 或 file_data, filename}）；`assistant.content` 可为 null；`assistant.prefix`(Beta)、`assistant.reasoning_content`(Beta)；`tool` 消息需 `tool_call_id`；可中途插入 system 消息 | `system_instruction_*`、`multiturn_*`、`vision_*`、`file_data_inline_image`、`prefix_beta_observe` | 默认 `basic`/`system-message`/`multiturn`/`tool-call`/`multi-tool`/`thinking-tool-call`；probe 覆盖 chat 多轮 `reasoning_content` 历史回传（带/不带 tools） |
| `thinking` | M | `{"type": "enabled"|"disabled"}`，默认 `enabled` | `default_thinking`、`thinking_disabled_only_*` | probe disabled/enabled/default（facts `reasoning_present`）、thinking-budget（`budget_exhausted`）；默认 `thinking-tool-call`；benchmark/cache 用 `--reasoning-effort` |
| `reasoning_effort` | M | `none`/`low`/`high`/`max`（默认 `high`）；兼容映射：`minimal`→`low`，`medium`/`xhigh`→`high`（SRC-006 映射表另有 `ultra`→`max`） | `effort_minimal/low/medium/high/xhigh/max/ultra/invalid` | probe none/low/high/max/minimal/medium/xhigh/ultra/invalid（facts `reasoning_present`）；benchmark/cache `--reasoning-effort E` 透传 |
| `max_tokens` | C | 1..393216；未设时非思考 8K、思考 64K（effort=max 时 128K） | `error_max_tokens_zero/negative`、`zero_output_limit` | probe `max_tokens-field-0` / `-below`（0/-1）、`max-tokens-upper` / `-over`（393216/393217）；默认 `truncation` 用 32-token cap；默认其他用例仍发 `max_completion_tokens`（非官方字段，被忽略），probe `max-completion-tokens-0` 实测 accepted |
| `response_format` | C/M | `{"type": "text"|"json_object"}`，默认 text；`json_object` 要求 prompt 含 json 样例；不支持 json_schema | `json_True/False`、`json_escape_*`、`invalid_response_format` | 默认 `chat:response_format`（json_object）；probe json_object/json_schema/invalid + JSON 转义（`json_escape_ok`） |
| `stop` | C | 单个 string 或最多 16 个 string 的数组 | `stop_16`、`stop_sequence`、`too_many_stop` | probe `stop` 16 / 17 / 单字符串 |
| `stream` / `stream_options` | C | SSE 以 `data: [DONE]` 结束；`stream_options.include_usage` 必须配 `stream: true`，否则 400；最后一块恒带 usage | `basic_True`（stream）、`stream_options_without_stream`、`invalid_stream_type` | 默认 `chat:stream-usage`（流式），`--no-stream` 可关；probe `stream-options-without-stream`（无 stream → 400）、`stream-invalid`（非法类型 → 422） |
| `temperature` | C | `<= 2`，默认 1；**思考模式下不生效**（不报错但不生效） | `temperature_0/2`、`temperature_-0.1/2.1`、`error_temperature_*` | probe 0 / 2 / -0.1 / 2.1 |
| `top_p` | C | `<= 1`，默认 1；**仅思考模式生效**：有效范围 0.95–1.0，低于 0.95 按 0.95；非思考模式恒 1.0 且被忽略 | `top_p_0.5`、`top_p_1.1`、`top_p_zero`、`error_top_p` | probe 0 / 1 / 1.1 / 0.5 |
| `tools` | M | 仅 `function`；`name` 唯一，由 `a-zA-Z0-9_-` 组成、≤128；`parameters` 为 JSON Schema；`strict`（Beta，默认 false） | `tool_*`、`tool_schema_*`、`multi_tool_*`、`tool_thinking_*` | 默认 `chat:tool-call`、`chat:multi-tool`、`chat:thinking-tool-call`；probe `strict` 强制调用并校验 `tool_args_schema_ok` |
| `tool_choice` | M | `none` / `auto` / `required` / `{"type":"function","function":{"name":...}}` | `tool_choice_none/required/named`（含 streaming/closure） | probe none/required/named（facts `tool_call_present`）；`thinking-tool-call` 使用 required + none |
| `logprobs` / `top_logprobs` | C | `logprobs: bool`；`top_logprobs` 0..20（需 `logprobs=true`） | `logprobs`、`top_logprobs_20`、`top_logprobs_zero`、`bad_top_logprobs` | probe 0 / 20 / 21，记录 `logprobs_present` |
| `user_id` | C | 正则 `[a-zA-Z0-9\-_]+`，最大 512；用于内容安全、KVCache 隔离、调度隔离 | `user_id_9/512/513`、`user_id_valid` | probe 512/513/非法字符 |
| `frequency_penalty` / `presence_penalty` | P | 已废弃，传入不产生任何效果（思考模式同样不支持） | `ignored_frequency_penalty`、`ignored_presence_penalty` | probe 0.5 accepted |
| `seed` | P | 官方字段表未记录；**2026-12-18 实测官方接受**（默认用例 `chat:seed` PASS，HTTP 200） | 未见 | 默认 `chat:seed`（只断言被接受） |
| `max_completion_tokens` | P | 官方字段表未记录；**实测被忽略**（-1 / 0 均返回 200；`max_tokens` 才校验） | 未见 | `chat:invalid-param` 用 -1 → 官方基线 FAIL；`probe-max-completion-tokens-0` accepted |

## 3. Responses API 参数（POST /responses）

| 参数 | 标记 | 官方支持情况（SRC-005 / SRC-019） | 参考包覆盖 | 我们现状 |
|---|---|---|---|---|
| `model` | C | `deepseek-flash` / `deepseek-v4-pro` | 全部 | 默认全部 |
| `input` | C | 字符串或 item 列表；item 类型：`message`/`function_call`/`function_call_output`/`custom_tool_call`/`custom_tool_call_output`/`reasoning`（其他忽略）；`input` 与 `instructions` 至少传一个 | `basic_*`、`multiturn_*`、`tool_missing_output`、`tool_orphan_output`、`custom_*` | 默认 `basic`/`multiturn`/`multi-tool`/`thinking-tool-call`；probe `tool-history-continuation`（历史中完成工具调用后继续对话） |
| `instructions` | C | 字符串，作为第一条 system 消息 | `instructions_only`、`system_instruction_*` | 默认 `responses:instructions` |
| `reasoning.effort` | M | `none`/`low`/`high`/`max`（不传默认开启）；兼容映射同 SRC-006 | `effort_*`、`compat_reasoning` | 默认 `responses:reasoning`（effort high + summary）；probe none/low/high/max/minimal/medium/xhigh/ultra/default/invalid（facts `reasoning_present`）+ thinking-budget（`budget_exhausted`） |
| `reasoning.summary` | P | 可传入，但**不生成摘要** | `compat_reasoning` | 默认用例 + probe reasoning-summary-auto（只断言被接受） |
| `max_output_tokens` | C | 输出上限（含可见输出与思维链 token）；未给明确范围 | `zero_output_limit`、`negative_output_limit`、`intentional_truncation` | probe `max-tokens-0`（0）与 `max-tokens-below`（-1）（实测 400/422）、thinking-budget；默认 `truncation` 验证 `response.incomplete` |
| `temperature` | C | `<= 2`，默认 1；思考模式下不生效 | `temperature_0/2/-0.1/2.1` | probe 0 / 2 / -0.1 / 2.1 |
| `top_p` | C | `<= 1`，默认 1；仅思考模式生效，有效 0.95–1.0（低于 0.95 按 0.95）；非思考恒 1.0 | `top_p_0.5/1.1/zero` | probe 0 / 1 / 1.1 / 0.5 |
| `text.format` | C/M | `text`（默认）/ `json_object` / `json_schema`（json_schema 需 `name` + `schema`） | `json_*`、`invalid_response_format`、`compat_text` | 默认 `responses:text.format`（json_schema）；probe text/json_object/json_schema/invalid + JSON 转义（`json_escape_ok`） |
| `text.verbosity` | P | 可传入但不生效 | `compat_text` | 默认 + probe text-verbosity-low（只断言被接受） |
| `tools` | M | `function` 支持（名称非空、≤128、`^[a-zA-Z0-9_-]+$`、唯一）；`custom` 仅 `{"type":"custom","name":"apply_patch"}`，其他自定义名 400；内置工具（web_search/file_search/code_interpreter/computer_use/mcp 等）忽略 | `tool_*`、`tool_schema_*`、`multi_tool_*`、`custom_*`、`tool_thinking_*` | 默认 `responses:tool-call`、`responses:multi-tool`、`responses:thinking-tool-call`；probe tool_choice 模式、tool name 128/129/非法/重名、multi-tool、thinking+required tool、reasoning history（present/missing/no-tools）、custom apply_patch/unknown、builtin web_search |
| `tool_choice` | M | `none` / `auto`（默认）/ `required` / `{"type":"function","name":...}` | `tool_choice_*` | probe none/required/named（facts `tool_call_present`） |
| `top_logprobs` | C | 0..20 | `responses_logprobs` | probe 0/20/21 |
| `user` | C | 正则 `[a-zA-Z0-9\-_]+`，最大 512（KVCache/调度隔离） | `user_id_*` | probe 512/513/非法字符 |
| `parallel_tool_calls` / `max_tool_calls` | P | **忽略**（并行工具调用始终开启；max_tool_calls 忽略） | `compat_parallel_tool_calls`、`compat_max_tool_calls` | probe compat-parallel-tool-calls / compat-max-tool-calls |
| 输入 item 细节 | C/M | message 角色 user/assistant/system/developer（developer 视同 user）；`input_image` 仅允许在 user/developer 消息与 function_call_output/custom_tool_call_output 的 output 中（system/assistant 含图 400）；文件输入不支持；`reasoning` item 支持明文 content，summary/encrypted_content 不支持；`call_id` 非空唯一且需成对 | `input`/图像/tool 闭环类 | 无 |
| 明确不支持 | P | `previous_response_id`、`conversation`、`store`（响应恒 store:false）、`background`、`metadata`、`include`、`prompt`、`truncation`（超上下文 400）、`service_tier`、`safety_identifier`、`prompt_cache_key`、`prompt_cache_retention`、`context_management`、`stream_options` | 每条都有 `compat_*` 用例 | 默认 `responses:prompt_cache_key` + probe 全部 14 个 compat 字段（实测均 accepted） |
| 流式事件 | C | `response.created` / `in_progress` / `output_item.*` / `content_part.*` / `reasoning_text.*` / `output_text.*` / `function_call_arguments.*` / `custom_tool_call_input.*`，末事件 `response.completed` / `response.incomplete` / `response.failed`（无 `[DONE]`） | `basic_True`、`intentional_truncation`、`invalid_stream_type` | 默认 `responses:stream-usage`；probe `stream` 非法类型 → 422 |

## 4. Anthropic Messages 参数（POST /v1/messages，base_url .../anthropic）

| 参数 / Header | 标记 | 官方支持情况（SRC-018） | 参考包覆盖 | 我们现状 |
|---|---|---|---|---|
| `x-api-key` | C | 完全支持 | `anthropic_bearer`、`authentication_*` | 默认认证/负例用例 |
| `anthropic-version` | P | 忽略 | 用例均带 | 客户端发送 `2023-06-01` |
| `anthropic-beta` | P | `/messages` 忽略；Files API 必须带 `files-api-2025-04-14` | 部分 | 无 |
| `model` | C | 映射 DeepSeek 模型；`claude-opus*`→v4-pro，`claude-haiku*`/`claude-sonnet*`→flash，未知模型名→flash | `unknown_model` 等 | 默认全部 |
| `max_tokens` | C | 完全支持 | `zero_output_limit`、`negative_output_limit` | probe `max_tokens=0`（实测 400） |
| `system` | C | 完全支持 | `system_instruction_*` | 默认 `messages:system` |
| `stop_sequences` | C | 完全支持 | `stop_sequence` | probe 16 / 17 / 单元素 |
| `stream` | C | 完全支持 | `basic_True`、`intentional_truncation` | 默认 `messages:stream-usage`；probe `stream` 非法类型 → 422 |
| `temperature` | C | 完全支持，范围 **[0.0 ~ 2.0]**（注意不是 Anthropic 默认的 [0,1]）；思考模式下不生效 | `temperature_0/2/-0.1/2.1` | probe 0 / 1 / -0.1 / 1.1 / 2 / 2.1（1.1、2 accepted；2.1 rejected 400，符合 [0,2]） |
| `top_p` | C | 仅思考模式下生效（下限 0.95）；非思考恒 1.0 | `top_p_0.5/1.1/zero` | probe 0 / 1 / 1.1 / 0.5 |
| `thinking` | M | 支持，`budget_tokens` 被忽略 | `default_thinking`、`thinking_disabled_only_*`、`ignored_budget`、`thinking_required_tool` | 默认 `messages:thinking`、`messages:thinking-tool-use`；probe disabled/enabled/default/budget-ignored（`reasoning_present`）、thinking-budget（`budget_exhausted`）；cache/bench `--reasoning-effort none`→`{"type":"disabled"}` |
| `output_config` | M | 仅支持 `effort`（low/high/max） | `effort_*` | probe low/high/max/minimal/medium/xhigh/ultra/invalid（facts `reasoning_present`） |
| `metadata` | C | 支持 `user_id`，其他字段忽略 | `user_id_*`、`metadata` 相关 | probe user_id / 非法 user_id / other |
| `tools` | M | `name`/`input_schema`/`description` 完全支持；工具 `cache_control` 忽略 | `tool_*`、`multi_tool_*`、`tool_schema_*`、`compat_tool_cache_control` | 默认 `messages:tool-use`、`messages:multi-tool`、`messages:thinking-tool-use`；probe thinking history（present/missing/no-tools） |
| `tool_choice` | M | `none` 完全支持；`auto`/`any`/`tool` 支持（`disable_parallel_tool_use` 被忽略） | `tool_choice_*`、`compat_disable_parallel_tool_use` | probe none/any/named、thinking+any tool、disable_parallel（facts `tool_call_present`）；`thinking-tool-use` 使用 any + none |
| 忽略字段 | P | `container`、`mcp_servers`、`service_tier`、`top_k` | `compat_container`、`compat_mcp_servers`、`compat_service_tier`、`compat_top_k`、`ignored_compatibility_fields` | probe container/mcp_servers/service_tier/top_k + tool cache_control（实测 accepted） |
| 内容块类型 | C/M | 支持：string、`text`（`cache_control`/`citations` 忽略）、`image`（`source.type` base64[`image/jpeg|png|gif|webp`] / url / file[需 beta header]）、`thinking`、`tool_use`（id/input/name；`cache_control` 忽略）、`tool_result`（tool_use_id/content；`cache_control`/`is_error` 忽略）、`server_tool_use`、`web_search_tool_result`；不支持：`document`、`search_result`、`redacted_thinking`、`code_execution_tool_result`、`mcp_tool_use`、`mcp_tool_result`、`container_upload` | `vision_*`、`compat_content_cache_control`、`tool_*` 等 | 默认 `messages:cache_control` 仅验证被接受 |
| 流式事件 | C | `message_start` … `message_stop`（`stream-usage` 断言 message_stop 与 usage 一致） | `basic_True` 等 | 默认 `messages:stream-usage` |

## 5. 思考模式规则（跨协议）

| 主题 | 官方规则 |
|---|---|
| 开关 / 强度字段 | chat：`thinking.type`（enabled/disabled，默认 enabled）+ `reasoning_effort`（none/low/high/max，默认 high）；responses：`reasoning.effort`（none/low/high/max）；messages：`thinking.type`（budget_tokens 忽略）+ `output_config.effort`（low/high/max） |
| effort 兼容映射（SRC-006） | `minimal`→low，`low`→low，`medium`→high，`high`→high，`xhigh`→high，`max`→max，`ultra`→max |
| 采样参数 | 思考模式下 `temperature`、`presence_penalty`、`frequency_penalty` 不支持（设置不报错但不生效）；`top_p` 仅思考模式生效，有效范围 0.95–1.0，低于 0.95 按 0.95；非思考模式恒 1.0、传入被忽略 |
| `reasoning_content` / thinking 块 | chat 响应在 `reasoning_content` 返回思维链（与 `content` 同级）；responses 以 `reasoning` item 返回（summary 不生成）；messages 以 `thinking` 块返回 |
| 多轮与工具 | 携带 `tools` 时：历史 `reasoning_content` 需回传并拼接进上下文；不携带 `tools` 时：`reasoning_content` 无需回传，传入也被忽略；思考 + 工具调用受支持 |
| 参考包覆盖 | `effort_minimal/low/medium/high/xhigh/max/ultra/invalid`（三协议）、`default_thinking`、`thinking_disabled_only_*`、`thinking_required_tool`、`ignored_budget`、`tool_thinking_*`、`multiturn_*` |
| 我们现状 | 能力 probe 覆盖三协议 thinking/effort 档位与映射值（minimal/medium/xhigh/ultra）、默认思考、非法值、summary、budget ignored、思考+强制工具、三协议 reasoning/thinking 历史回传（带/不带 tools、missing 负例）、thinking-budget（facts `reasoning_present` / `tool_call_present` / `budget_exhausted`）；默认 `thinking-tool-*` 闭环 + benchmark/cache `--reasoning-effort`；TTFT 口径已排除思维链 |

## 6. 工具调用规则（跨协议）

| 主题 | 官方规则 |
|---|---|
| 工具定义 | chat / responses 仅 `function` 工具（responses 另有 `custom` 仅 `apply_patch`）；名称唯一、非空/≤128、字符集 `^[a-zA-Z0-9_-]+$`（chat 文档：a-z A-Z 0-9 _ -）；`parameters` 为 JSON Schema；chat `strict` Beta（默认 false） |
| tool_choice | chat：none / auto / required / 指定 function；responses：none / auto / required / 指定 function；messages：none / auto / any / tool（disable_parallel_tool_use 忽略） |
| 并行工具调用 | responses `parallel_tool_calls` 忽略（始终开启）、`max_tool_calls` 忽略；messages `disable_parallel_tool_use` 忽略 |
| 思考 + 工具 | 支持；历史 reasoning_content/thinking 需正确回传；`thinking_required_tool` 类场景在参考包中单独验证 |
| 中途插入工具调用 | Anthropic（/messages）与 Responses 支持在对话中间插入工具调用与 system 消息；Chat 不支持中途插入工具调用（支持中途插入 system） |
| 参考包覆盖 | `tool_{True,False}(_closure)`、`multi_tool_*`（含 distinct receipts）、`tool_choice_{none,required,named}`（含 stream/closure）、`tool_schema_{duplicate,empty,invalid_name,max128,overlong_name,strict}`、`tool_thinking_*`、`custom_apply_patch*`、`compat_disable_parallel_tool_use`、`compat_parallel_tool_calls`、`compat_max_tool_calls`、`tool_missing_output`、`tool_orphan_output` |
| 我们现状 | 每协议 `tool-call`/`tool-use` 基础闭环 + 默认 `multi-tool`（distinct receipts）+ 默认 `thinking-tool-*`（显式思考历史完整闭环）+ 能力 probe（tool_choice 模式、thinking+强制工具、三协议历史回传、name/schema 边界、strict 输出校验 `tool_args_schema_ok`、multi-tool、tool-history-continuation、custom/builtin、messages disable_parallel/cache_control）；默认新增 `missing-tool-output` / `orphan-tool-output` 负例（三协议，预期 4xx） |

## 7. 多模态（图像理解，仅 deepseek-flash）

| 主题 | 官方规则 |
|---|---|
| 支持范围 | `deepseek-flash` 支持图像理解；`deepseek-v4-pro` 不支持 |
| 格式 | JPEG、PNG、GIF、WebP；按文件实际内容判断，不依赖文件名或声明的 MIME 类型 |
| 传入方式 | chat：`messages[].content` 块数组 `image_url.url`（http(s) URL 或 data URL）或 `file` 块（`file_id` 或 `file_data`）；responses：`input_image`（`image_url` 或 `file_id`，二者互斥，缺/多都 400）；messages：`image` 块 `source.type` = base64（media_type jpeg/png/gif/webp）/ url / file（需 Files API beta header） |
| `detail` | low：缩放到 512×512；high / original / auto：保留原图（auto 当前等价 original） |
| 限制 | 外部 URL ≤8192 字符且 60s 内下载；请求体 ≤48 MiB；单图 ≤32 MiB（base64/URL）或 64 MiB（file_id）；单请求 ≤600 张图；单请求图片总大小 ≤64 MiB（不含 file_id），含 file_id 最高 200 MiB；单边 ≤8192 px（单请求 ≥15 张图时 ≤4096 px） |
| 角色限制 | messages：图片在 user/tool 消息中支持，文档类内容块不支持；responses：`input_image` 仅 user/developer 消息及 function_call_output/custom_tool_call_output 的 output 中支持，system/assistant 含图 400，不支持文件输入 |
| 参考包覆盖 | `vision_PNG/JPEG/GIF/WEBP/corrupt/no_image`、`two_images`、`image_detail_{auto,low,high,invalid_detail}`、`image_mime_mismatch`、`image_role_system/assistant`、`image_public_url`、`image_tool_output`、`image_custom_tool_output`、`file_data_inline_image`、`image_missing_source`、`image_two_sources` 等 |
| 我们现状 | **已覆盖**：39 条 vision probe（内联 base64 PNG/JPEG/GIF/WebP、detail low/high/auto/invalid、MIME mismatch、chat file_data、responses developer role、两图、corrupt、system/assistant 角色、responses missing/two sources）；未覆盖：外部 URL 下载、Files API `file_id`、尺寸/数量上限、document 内容块 |

## 8. 缓存、上下文、端点与错误

| 主题 | 官方规则 / 实测 |
|---|---|
| 上下文硬盘缓存 | 默认对所有用户开启（无需改代码/无需 cache_control；Anthropic 的 `cache_control` 字段本身被忽略）；每次请求的用户输入结束位置与模型输出结束位置各产生一个缓存前缀单元；检测到公共前缀时单独落盘；长输入/长输出按固定 token 间隔落盘；完整匹配缓存前缀单元才命中 |
| 缓存计量字段 | chat/responses：`prompt_cache_hit_tokens`、`prompt_cache_miss_tokens`（chat 另有 `prompt_tokens_details.cached_tokens`）；Anthropic：`cache_read_input_tokens`（`cache_creation_input_tokens` 实测恒 0）；隔离维度 `user_id` / `user` / `metadata.user_id` |
| 基线实测（2026-12-18） | 三协议 warm 命中 100%，token coverage 94.7%（尾部指令未缓存），cold pollution 0；chat/responses `input_tokens` 为 inclusive，messages 为 exclusive（warm 138 + cache_read 2432 = 总计 2570）；warm−cold TTFT 中位数 +99 / +12 / +35 ms |
| 端点 | OpenAI 风格 `https://api.deepseek.com`；Anthropic 风格 `https://api.deepseek.com/anthropic`；Beta 功能 `https://api.deepseek.com/beta`；`GET /models`（SRC-017） |
| Files API | 上传 `file` + `purpose=user_data`；可选 `expires_after`（anchor=created_at，seconds 3600..2592000）；列表分页 `after`/`limit`(1..1000)/`order`/`purpose`；OpenAI/Anthropic 兼容两种形态 |
| 错误码（SRC-014） | 400 格式错误；401 认证失败；402 余额不足；422 参数错误；429 请求速率达到上限；500 服务器故障；503 服务器繁忙 |
| 限速（SRC-015） | 账号级并发限制：flash 2500 / v4-pro 500；超限 429；`user_id` 正则为 `[a-zA-Z0-9\-_]+`、≤512；提升配额后按 user_id 分别限并发（同数值） |
| Token 用量（SRC-016） | 以响应 `usage` 为准；约 1 英文字符≈0.3 token、1 中文字符≈0.6 token（随模型分词不同） |

## 9. 覆盖对照与缺口汇总

更新：2026-12-21 文本协议补齐与缺失/孤儿工具输出负例后（53 默认 + 208 probe：44 采样边界 + 125 能力 + 39 视觉）。

| 能力域 | 参考包（356 启用素材） | 我们（53 默认 + 208 probe） | 剩余缺口 / 后续 |
|---|---|---|---|
| 采样/通用参数 | temperature 0/2/-0.1/2.1、top_p 0/0.5/1.1、stop 16/17/too_many、logprobs/top_logprobs 0/20/21、user_id 9/512/513、penalties ignored | **已覆盖**：三协议 temperature 边界、top_p 0/1/1.1/0.5、stop 16/17/单值、logprobs 0/20/21、max tokens 0/-1 与 chat 上限 393216/393217、user_id/user 512/513/非法字符、penalties、stream/stream_options 校验；temperature/top_p 分布语义由 opt-in `semantics` 观察项记录（非 profile/门槛） | 长上下文/上限档位 |
| 思考/推理 | effort 全档位 + invalid + default/disabled + budget ignored + thinking_required_tool + tool_thinking | **已覆盖**：三协议 effort 档位与映射值（minimal/medium/xhigh/ultra）+ invalid、默认思考、chat `thinking` 开关、messages `thinking`/`budget_tokens` ignored、responses `summary`、思考+强制工具、三协议 reasoning/thinking 历史回传（tools present/missing、no-tools）、thinking-budget（`budget_exhausted`）、默认 `thinking-tool-*` 闭环；facts `reasoning_present` / `tool_call_present` / `budget_exhausted`；effort 低/高档语义差异由 opt-in `semantics` 观察项记录（非 profile/门槛） | —（语义观察为 opt-in，不入准入门槛） |
| 工具调用 | tool_choice 三模式、multi_tool、schema 5 种边界、strict、custom apply_patch、并行字段忽略、缺失/孤儿 output | **已覆盖**：三协议 tool_choice 模式、thinking+强制工具、三协议历史回传、tool name 128/129/非法/重名、空 schema、strict 输出校验（`tool_args_schema_ok`）、multi-tool、responses custom apply_patch / 未知 custom、builtin web_search、messages disable_parallel / tool cache_control、默认 multi-tool distinct receipts、默认 thinking-tool 闭环、默认 `missing-tool-output` / `orphan-tool-output` 负例（三协议）；facts `tool_call_present` | —（文本协议工具边界已覆盖） |
| 结构化输出/解码 | json True/False、json_escape、invalid_response_format、responses text、verbosity | **已覆盖**：chat `response_format` json_object/json_schema/invalid；responses `text.format` text/json_object/json_schema/invalid + verbosity + top_logprobs 0/20/21；max token 边界；JSON 转义断言（`json_escape_ok`）；默认三协议截断终态（`truncation`）与 thinking-budget | —（文本协议结构化/截断项已覆盖） |
| 视觉 | 50+ 条（格式/尺寸/角色/工具输出/错误源） | **已覆盖**：39 条 vision probe（内联 PNG/JPEG/GIF/WebP、detail low/high/auto/invalid、MIME mismatch、chat file_data、responses developer role、两图、corrupt、system/assistant 角色、responses missing/two sources；facts `image_answer_ok`） | 外部 URL 下载、Files API `file_id`、尺寸/数量上限、document/音视频输入、视觉质量评分（归 #1 多模态/声明项） |
| 协议兼容字段 | responses `compat_*` 14 项、anthropic `compat_*` 7 项 + ignored 字段 | **已覆盖**：responses 14 个 compat 字段 probe；messages container/mcp_servers/service_tier/top_k/metadata user_id/other probe；默认冒烟 cache_control/prompt_cache_key 等 | anthropic 不支持 content block 类型、流式 custom tool call、mid-conversation system/tool 插入 |
| 多轮/上下文 | multiturn、system 中途插入、工具中途插入、intentional_truncation、call_id 配对 | 默认三协议 `multiturn` 两轮契约 + `truncation` 截断终态 + system/instructions + cache session 多轮（用途缓存）；三协议 reasoning/thinking 历史回传 + `tool-history-continuation`（已完成的工具交换位于历史中间，随后继续对话）probe | mid-conversation system/tool 插入（协议扩展行为）、1M 上下文档位 |
| 端点/其他 | prefix_beta、Files API、models 列表等 | 无 | 视产品需要：prefix/FIM（需 /beta base_url）、Files API、unknown model 映射 |
| 性能/容量 | 参考包明确不做 | latency / throughput / rate / soak；基线已录 latency 场景套件 + cache groups（throughput/soak 未跑） | 按准入需要补 throughput/soak |

## 10. 基线实测 vs 官方文档（2026-12-21 刷新，已知差异与注意点）

2026-12-21 用 208 条 probe 对 DeepSeek 官方生成 `profiles/deepseek-flash.yaml`（154 accepted / 54 rejected）并回测 208/208 PASS；53 条默认兼容用例中仅已知的 `chat:invalid-param` FAIL。以下为与官方文档/通用预期的差异与实测确认（1–17 为 2026-12-18 记录，18–19 为 2026-12-21 增补）：

1. **chat `max_completion_tokens` 被忽略**：官方字段是 `max_tokens`（1..393216）。实测：`max_completion_tokens` -1/0 → 200；`max_tokens` 0 → 400，-1 → 422。默认 `chat:invalid-param` 在官方基线为 FAIL（预期事实，不是工具故障）；`chat:probe-max-completion-tokens-0` accepted，`chat:probe-max-tokens-field-0` rejected 400 / `-field-below` rejected 422。
2. **messages `temperature: 1.1` accepted**：符合 DeepSeek 官方 Anthropic 兼容表（[0,2]），不是通用 Anthropic 的 [0,1]；`-0.1` rejected。
3. **`top_p: 0` 三协议均 400**；`top_p: 1` accepted；`top_p: 1.1` 三协议均 400。
4. **max token 0/-1 的处理**：chat `max_completion_tokens: 0` accepted（字段忽略）；chat `max_tokens` 0→400 / -1→422；responses `max_output_tokens` 0→400 / -1→422；messages `max_tokens` 0→400 / -1→422。
5. **文档写了「忽略/不支持」但请求被接受（200）**：`responses` 全部 14 个 compat 字段（`previous_response_id`/`conversation`/`metadata`/`include`/`prompt`/`truncation`/`service_tier`/`safety_identifier`/`prompt_cache_key`/`prompt_cache_retention`/`context_management`/`stream_options`/`parallel_tool_calls`/`max_tool_calls`）、`messages` 的 `container`/`mcp_servers`/`service_tier`/`top_k`/`disable_parallel_tool_use`/tool `cache_control`、`messages:cache_control`、`responses:text.verbosity`、`responses:reasoning.summary`。probe 只记录「接受/拒绝」，无法区分「被忽略」与「真正生效」；需要语义断言时另测。
6. **`chat:seed` 官方文档未列出但实测 200 accepted**（文档缺口）。
7. **chat `response_format: json_schema` 实测 accepted 200**（文档只列 text/json_object）；`response_format: invalid` rejected 422。
8. **`user_id`/`user` 非法字符被接受**：chat `user_id: "bad user@id"`、responses `user: "bad user@id"`、messages `metadata.user_id` 非法字符均 accepted 200；长度 513 三协议均 rejected 400；长度 512 accepted；messages metadata 其它字段 accepted。
9. **工具边界与文档一致**：tool name 128 accepted，129/非法字符/重复名 rejected 400（chat/responses）；空 schema accepted；chat strict（强制 record 工具调用）accepted 且 `tool_args_schema_ok: true`；responses custom `apply_patch` accepted、未知 custom rejected 400、builtin `web_search` accepted；chat thinking+tools accepted 且 `tool_call_present: true`。
10. **思考模式 facts**：chat `reasoning_effort` none → `reasoning_present: false`，low/high/max/minimal → true，invalid → rejected 422；`thinking` disabled → false / enabled → true；responses `reasoning.effort` none → false，low/high/max/default → true，invalid → 422；messages thinking disabled → false / enabled → true，`budget_tokens: 1` accepted 且 reasoning present（被忽略），`output_config.effort` low/high/max accepted 且 reasoning present，invalid → 422。facts 只证明 reasoning 内容存在，不证明强度语义。
11. **思考模式默认开启**：temperature 探针在默认思考模式下接受/拒绝边界可能只是校验，不代表采样语义生效；能力 probe 使用显式 reasoning 控制字段。
12. **视觉正例全部通过**：PNG/JPEG/GIF/WebP、detail low/high/auto、MIME mismatch（PNG 字节声明 image/jpeg，验证按内容识别）、chat `file_data`、responses `developer` role、两张图（答案 6）在三协议均 accepted 且 `image_answer_ok: true`；`detail: invalid_detail` rejected 422（chat/responses）；corrupt 图 rejected 400；responses `input_image` 缺 source rejected 400、双 source rejected 422。
13. **视觉角色差异**：`system` role 图片在 chat/responses/messages 三协议均 **accepted 200**（responses 文档称 system/assistant 图片 400，但 system 实测 accepted；probe 记录 accepted，无 fact）；`assistant` role 图片三协议均 rejected 400。
14. **思考档位映射值与默认思考**：三协议 `minimal`/`medium`/`xhigh`/`ultra` 均 accepted 且 `reasoning_present: true`（chat `reasoning_effort`、responses `reasoning.effort`、messages `output_config.effort`）；`ultra` 由 SRC-006 映射到 max，但接口枚举文档未列出（文档口径不齐，按基线实测记录为 accepted）；chat/messages 不传 thinking/reasoning 字段时默认思考开启（`reasoning_present: true`）。
15. **思考 + 强制工具**：chat `thinking.enabled` + `tool_choice=required`、responses `reasoning.effort=high` + `tool_choice=required`、messages `thinking.enabled` + `tool_choice=any` 均 **accepted 200 且 `tool_call_present: true`**（参考包口径曾把思考模式强制工具列为不支持；以 2026-12-18 官方基线实测为准）。
16. **chat reasoning_content 历史回传**：带 tools + thinking enabled + 历史 assistant `tool_calls` 且最后一条为 tool result 时，回传 `reasoning_content` accepted 200，缺失则 rejected 400（`The reasoning_content in the thinking mode must be passed back to the API.`）；不携带 tools 时历史 `reasoning_content` 被忽略（accepted 200）。spike 另观察到同一缺失历史若尾部再跟 user 消息则返回 200（该形态不触发校验；probe 采用 tool-result 续写形态）。
17. **采样/协议边界确认**：messages `temperature` 2 accepted、2.1 rejected 400（范围 [0,2]；1.1 accepted 保持）；`top_p: 0.5` 三协议 accepted（未做分布断言）；chat `stop` 单字符串与 messages `stop_sequences` 单元素 accepted；`stream: "invalid"` 三协议 rejected 422；chat `stream_options` 无 `stream: true` rejected 400；chat `max_tokens` 393216 accepted / 393217 rejected 400（范围 [1, 393216]）。
18. **文本协议补齐（2026-12-21）**：新增默认用例 `chat/responses/messages:multiturn`（两轮记忆 `ALPHA-7`）、`truncation`（32-token 上限：`finish_reason=length` / `response.incomplete` / `stop_reason=max_tokens`）、`multi-tool`（Shanghai/Beijing 两调用、distinct call ID 与收据 `RCPT_7A`/`RCPT_4B`）、`thinking-tool-call` / `thinking-tool-use`（显式 thinking + 完整工具历史闭环返回 `RCPT_91`）在官方基线全部 PASS；默认用例唯一非 PASS 仍为 `chat:invalid-param`。
19. **新增探针（2026-12-21）**：responses/messages 思考历史与 chat 一致——带 tools 时 reasoning item / thinking block 存在则 accepted，缺失则 rejected 400，no-tools 历史 accepted；三协议 `tool-history-continuation`（历史中间带已完成工具调用/结果，随后继续一轮）均 accepted 200；三协议 thinking-budget（32-token cap）均 accepted 且 `reasoning_present: true`、`budget_exhausted: true`；chat/responses JSON 转义断言均 accepted 且 `json_escape_ok: true`（prompt 中的 `quote` 目标最终定为 `"hi"` 以避免首次歧义）；chat strict 强制工具调用 accepted 且 `tool_args_schema_ok: true`。

20. **缺失/孤儿工具输出负例（2026-12-21）**：新增默认负例 `missing-tool-output` 与 `orphan-tool-output`（三协议各 2 条，共 6 条，预期拒绝）。DeepSeek 官方对 6 条均返回 400 `invalid_request_error`（chat 缺 tool result / 孤立 tool message；responses 缺 function_call_output / 孤立 function_call_output；messages 缺 tool_result / 孤立 tool_result）；默认兼容基线与 profile 自检已刷新（53 默认 + 208 probe），chat 仍仅 `chat:invalid-param` FAIL。
