# OpenAI 上游

本文描述 OpenAI OAuth/API Key 账号，以及 Responses、Chat、Messages、Embeddings、Images、Seedance、Realtime 和 Codex 兼容能力的当前契约。它不枚举会随上游变化的完整模型列表，也不把所有 OpenAI 形状的入口都解释为任意平台可用。

## 章节导航

- [账号与凭据](#账号与凭据)：修改 OAuth、API Key、隐私或客户端限制时读取。
- [协议与传输](#协议与传输)：修改 Responses、WebSocket、Realtime 或兼容转换时读取。
- [Seedream 与 Seedance](#seedream-与-seedance)：修改火山方舟图片或视频任务兼容时读取。
- [Images 历史捕获](#images-历史捕获)：修改同步图片响应或留存旁路时读取。
- [远程压缩协议](#远程压缩协议)：区分原生 `remote_compaction_v2` 与旧版 `/responses/compact` 时读取。
- [模型与能力](#模型与能力)：修改模型别名、endpoint capability 或推理参数时读取。
- [额度与调度](#额度与调度)：修改窗口配额、评分、粘性或自动暂停时读取。
- [失败与诊断](#失败与诊断)：修改错误分类、刷新、CAS 状态或 failover 时读取。

## 账号与凭据

OpenAI 正式支持 `oauth` 与 `apikey`。OAuth 账号保存 access/refresh token、账号/组织上下文和 Codex 能力元数据，后台与请求路径都可触发刷新；API Key 账号保存 key、base URL 和可探测的 endpoint capability。其它通用导入类型不构成 OpenAI 转发支持，详见[上游账号能力矩阵](upstream_account_matrix.md)。

OAuth 补全账号元数据时，ID token 中的个人 `chatgpt_plan_type` 是个人套餐的权威来源。`accounts/check` 可能按 access token 的 `poid` 命中另一个 workspace；仅当该记录的账号 ID 与个人 `chatgpt_account_id` 一致时，才能把它的 `entitlement.expires_at` 与个人套餐组合。账号不一致时，到期时间必须改从个人 `/backend-api/subscriptions` 的 `active_until` 获取；若套餐本身来自 `accounts/check`，套餐和到期时间仍保持来自同一条记录。

OAuth 账号可受 Codex CLI-only、允许客户端、agent identity、privacy status 和 OAuth passthrough 策略限制。OAuth 出站的 `originator` 必须与最终 User-Agent 首段配对；客户端未提供可识别官方身份或身份修复失败时统一回退 `codex-tui`，PAT、模型/额度探测、Alpha Search、HTTP 与 WebSocket 走同一默认身份。客户端或 TLS 路由显式提供且可配对的官方身份继续保留，历史 `codex_cli_rs` 仍只作为兼容识别值。API Key 账号不应借用 OAuth-only 的内部端点或身份元数据。Header override、代理、base URL 和 TLS 配置属于出站安全边界，不能覆盖受保护认证头或绕过目标校验。

OpenAI OAuth 账号的 `extra.codex_fingerprint_mode` 控制普通 Codex Responses 转换路径上的设备指纹收敛，未配置、空值或值无效时默认 `off`，只有管理员显式选择 `device`、`session` 或 `full` 才启用：`device` 只统一 installation ID，`session` 进一步统一 session ID 并按客户端原始 session 稳定派生 thread ID，`full` 再把所有客户端收敛到同一 thread。session/full 的 turn ID 每个请求重新生成，但同一次请求的 HTTP 头、`client_metadata` 和内嵌 turn metadata 必须共用同一组 ID；HTTP 内部重试也不得重新派生。管理员配置的真实 OpenAI device ID 优先于账号 ID 派生值。Spark 影子账号继承父账号模式、device ID 和稳定种子，不允许以影子 ID 分裂同一 OAuth 凭据的上游设备身份。旧版 `/responses/compact` 不应用这组改写；OAuth passthrough 使用对原始 JSON 的局部改写，与普通转换路径保持相同语义。

<a id="openai_protocol_dispatch"></a>
## 协议与传输

WebSocket 降级到 HTTP 的桥接同样按每轮请求解析凭据账号并生成一组指纹 ID，同时应用到请求体与出站 Header；Spark 影子沿用父账号配置，不能借用前一账号或前一轮的随机 turn ID，默认 `off` 仍保持原身份。

`POST /v1/responses/input_tokens` 是独立的预检端点。官方 OpenAI 账号透传并返回真实 `input_tokens`；自定义中转、Grok 与国产供应商使用本地估算。路径别名会在入口规范化，预检不进入正常 Responses 用量结算。

OpenAI 平台拥有以下正式协议族：

| 协议 | 处理边界 |
| --- | --- |
| Responses HTTP/SSE | 原生 OAuth/API Key 转发；支持允许的 `/responses/*` 子路径 |
| Responses WebSocket | 根据账号 transport capability 选择 WS 或兼容传输；连接建立后遵守流式不可换账号边界 |
| Chat Completions | 可原生转发或转换到 Responses；每次 attempt 重建协议状态；响应兼容 `reasoning` 推理别名 |
| Anthropic Messages | 转换到 OpenAI 请求并把事件、工具、thinking/usage 恢复为 Anthropic 形状 |
| Embeddings | 仅 OpenAI 分组，账号必须声明或探测到相应 endpoint capability |
| Images | OpenAI 图片生成/编辑；OpenAI API Key 兼容上游识别 GPT Image、Grok、Gemini Image 和 `doubao-seedream-*` 模型族；当前网关保留同步生命周期，批量图片由 Gemini/Vertex 专题定义 |
| Seedance 原生任务 | OpenAI API Key 账号可显式启用 Ark Seedance 能力；创建、查询和删除保持火山方舟 `/api/v3/contents/generations/tasks` 协议 |
| Realtime/Live/sideband、Alpha Search | 仅 OpenAI 分组，并受分组开关、账号类型和 transport capability 限制 |

OpenAI 分组支持 Messages、Responses 和 Chat，新建时默认启用 Responses 与 Chat；三项都可关闭。已有分组迁移时仅在旧 `allow_messages_dispatch` 开启时加入 Messages。该旧字段只作为 Messages 的弃用兼容镜像，专用 `messages_dispatch_model_config` 仍只负责 Claude 到 GPT 模型映射；系列和精确映射都只在目标值非空时生效，全部留空时不执行分组层模型映射。Responses WebSocket 是 OpenAI/Grok 的原生传输能力，不因其它平台启用兼容 Responses 而开放。

HTTP Responses 在提示词替换、内容审核和工具校验前，将 Codex Desktop 发来的独立 `namespace: "agent"`、省略 `call_id` 或其值为空白字符串的文本 `function_call_output` 转为同位置的用户消息。已知快照继续校验格式，新上下文名称按安全字符集生成标签，其它名称使用 `<external_agent_context>`。对于 `codex_app.automation_update` 和 `codex_app`、`codex_tui` 下的 `create_thread`、`send_message_to_thread`，仅在没有调用 ID 且自动化任务、心跳或委派信封校验通过时，按用户消息传递原文。带有效 `call_id` 的工具结果维持原有配对规则；OpenAI HTTP 入口上的 `previous_response_id` 续接要求 WebSocket v2。

OpenAI 兼容非流式响应的 usage 按 `usage`、`response.usage`、`data.usage`、`data.response.usage` 的顺序解析；前两条原生路径优先于 Cline 等兼容上游使用的 `data` envelope。同层的 hosted image usage 必须随对应路径读取，不能把不同 envelope 的 token 与图片用量混合。

非流式请求收到标记为 `text/event-stream` 的完整 JSON 时，若正文带可解析的 usage，按 JSON 返回并纠正响应类型。Responses 流终态只有 reasoning 项且客户端尚未收到输出时，网关按空输出处理并允许故障转移，即使上游已报告用量。异步 SSE 读取异常按本地错误收尾；已收到完整终态时继续返回已采集的结果。

Responses 完整响应和 SSE 的 message item 共用序列化：`content` 保持数组，`output_text` 显式保留空文本及 `annotations` / `logprobs` 数组，拒绝分片使用 `refusal` 字段。Responses 非流式响应转换到 Chat Completions 或 Anthropic 时，优先读取 reasoning 的可见 `summary_text`；摘要为空才回退到 `content[].reasoning_text`，同时保留 Anthropic thinking 签名，不重复拼接两种载体。

终态 output 存在但正文为空或纯空白时，缓冲转换器会用已收到的文本 delta 补齐，正常终态正文仍优先；拒绝 delta 和完整工具参数也在重建时保留。普通函数调用的 `encrypted_function_args` 按原始 JSON 作为不透明元数据通过消息项、流事件和历史回放，不能丢弃或当作可见工具参数解释。工具参数与思考签名累积使用可增长缓冲，避免小分片反复复制整个前缀；fork 的交错工具调用仍按完整内容块顺序收尾。Anthropic 显式 `thinking.type=disabled` 在转换到 OpenAI 时优先于强度字段，模型专属推理限制继续校验。

Chat Completions 上游桥接 Responses 或 Messages 时，工具分片按显式 `index` 聚合，缺失时按调用 ID 区分并行工具，只有参数的分片接续最近的调用。Responses 终态复用每个 `output_item.done` 的 ID 和位置。`finish_reason=length` 以 `response.incomplete` 结束并注明 `max_output_tokens`。收到流内错误或损坏的 JSON 分片时终止转换，流结束时若同时缺少 `[DONE]` 和 `finish_reason`，按断流处理。

Responses 工具参数接受 JSON 字符串和对象。降级到 Chat 时，调用和结果之间的 assistant 说明并入工具调用消息。反向桥接的非流式响应需要从分片补齐时，优先按调用 ID 关联，保留自定义工具的 `input` 和函数工具的 `arguments`。Chat 的结构化输出转换到 Responses 时，省略的 `json_schema.strict` 显式设为 `false`。

Chat Completions SSE 也按上述路径提取用量，各 token 桶保留最新的非零累计快照：重复事件不相加，末尾空、全零或只含输出的局部快照不能清除此前的输入和缓存用量。直通 Chat 的响应体继续透传；桥接到 Responses/Messages 时，终态用量和结算使用同一份合并结果。

DeepSeek 的原生 Messages 与 Chat 直通/桥接响应至少要有一个实际计费的聚合 token 桶。该校验按实际平台和最终计费/上游模型识别，也覆盖第三方 OpenAI 兼容账号承载的 DeepSeek；不依赖未映射的客户端别名。全程缺失用量时返回 `deepseek_missing_usage` 并记录账号及上游请求 ID，不输出正常完成标记、不以估算 token 扣费。尚未写出响应时可按原有策略切号；已经写出的流由 handler 禁止重放请求，按上游异常结束。

`/backend-api/codex` 和无 `/v1` 别名服务特定客户端兼容，但仍经过 TokenRouter Key 鉴权、分组准入、调度和结算。Responses WebSocket 不支持 Qoder；其它平台是否可进入 OpenAI 兼容处理器由路由和平台专题共同决定，不能仅凭 URL 推断。

### Seedream 与 Seedance

火山方舟作为 OpenAI API Key 兼容上游接入。账号 `base_url` 可填写 `https://ark.cn-beijing.volces.com/api/v3`，也可使用兼容代理的 `/api/v3` 或 `/v3` 地址；认证继续使用账号 API Key。Seedream 图片请求进入现有 `/v1/images/generations` 或 `/images/generations`，模型族按 `doubao-seedream-*` 识别，请求中的 `image`、`reference_images`、组图和其它 Ark 扩展字段原样透传，参考图同时进入内容审核。账号模型映射可把公开 Seedream 模型名映射到 `ep-*` 推理接入点；其它图片模型不能借此绕过图片模型校验。Ark 返回的图片数组和 token usage 继续走 Images 统一响应、历史捕获和计费路径。

Seedance 使用 Ark 原生异步任务入口：`POST /api/v3/contents/generations/tasks` 创建，`GET` 或 `DELETE /api/v3/contents/generations/tasks/:task_id` 查询或删除；同时接受 `/v3`、`/v1` 和无版本前缀别名。创建请求的 `content[]`、图片、视频、音频、角色和扩展字段保持原生形状，只按渠道和账号模型映射改写 `model`。账号必须是 OpenAI `apikey`、配置非空自定义 Base URL，并在 `credentials.openai_capabilities` 中显式包含 `seedance`；该能力默认关闭，避免任务落到普通 OpenAI 账号。OpenAI 或 Composite 分组还必须开启图片生成媒体权限。

Seedance 创建成功后，网关按用户、API Key、分组和原提交账号保存任务绑定，查询与删除禁止换号或逃逸到其它账号。创建阶段不扣 token；首次查询到 `succeeded` 且上游返回正数 `usage.completion_tokens` 时，使用创建时的模型快照和任务级稳定请求 ID 结算，重复轮询通过共享声明与持久化去重共同防重。任务绑定和待计费快照使用媒体任务 TTL；当前没有后台轮询，只依赖客户端查询发现完成状态。异步创建返回不明确时不自动重试，避免上游已经受理后重复创建付费任务。

### Images 历史捕获

用户主动开启生图历史且部署者已配置独立私有 S3 时，专用 Images handler 会在成功响应中旁路捕获最终图片。API Key 上游的普通 JSON、SSE 和 SSE 退化 JSON，以及 OAuth 上游从 Responses 事件转换出的生成/编辑结果都进入同一请求级捕获器；partial image 被忽略，转换过程重复出现的最终图片按引用去重。通用 Responses handler 中的其它图片输出不因结构相似而自动纳入。

捕获只读取已经用于原响应和计费的最终结果，随后非阻塞提交后台转存；提交或 S3 失败不能改变客户端响应、上游重试或计费。完整保存与访问规则见[生图历史](../domains/image_history.md)。

管理员账号连接测试按账号协议构造最小请求：OAuth/Codex 测试保留 ChatGPT 所需的内置 `instructions`，API Key 测试不注入 Codex 基础提示词；国产供应商的 Chat Completions 测试同样只发送用户消息，避免把网关内部提示词转发给第三方上游。

### 远程压缩协议

TokenRouter 同时兼容原生 Remote Compaction V2 和旧版 Compact 端点。两者共享 compaction 输出语义，但请求路径、传输方式、账号能力设置和模型改写边界不同：

| 边界 | 原生 `remote_compaction_v2` | 旧版 `/responses/compact` |
| --- | --- | --- |
| HTTP 识别 | 裸 `/responses` 请求同时携带 `stream=true`、`x-codex-beta-features: remote_compaction_v2`，且 `input` 含 `compaction_trigger` | 客户端显式请求 `/responses/compact`，或带 `compaction_trigger` 但不满足原生 V2 条件的裸 `/responses` 请求被网关提升 |
| 上游传输 | 保持普通 Responses 流式链路，由上游直接返回包含 `compaction` item 的 SSE | 走独立 Compact 子路径；body-signal 流式客户端由网关把 unary JSON 结果合成为 Responses SSE，并在长时间等待时发送注释心跳 |
| 模型处理 | 沿用普通 Responses 的模型处理，不应用 `compact_model_mapping`，也不会因此追加 `-openai-compact` | 仅此路径在常规模型处理基础上应用账号 `credentials.compact_model_mapping` |
| 账号设置 | 不读取 `openai_compact_mode` 和旧端点探测结果来切换协议或筛选账号 | `extra.openai_compact_mode`、`openai_compact_supported`、能力探测和 Compact 专属模型映射都只控制此路径 |

OAuth 的普通 Responses、原生 V2、旧版 Compact 和 WebSocket 握手共享会话级 `x-codex-beta-features` 语义：客户端提供非空能力集时原样保留；客户端未声明时，OAuth 出站默认补 `remote_compaction_v2`。请求体已出现 `compaction_trigger` 的原生 V2 请求属于确定信号，即使中间链路裁掉能力头，也会在出站前重新确保该功能标识存在；普通 API Key 请求不主动注入 Codex 专属能力头。

账号页的“压缩测试”不再调用已经下线的旧版 `/responses/compact`，而是向普通 `/responses` 发送 `stream=true`、`compaction_trigger` 和 V2 能力头。HTTP 2xx 只有在 SSE 或 JSON 输出中实际观察到 compaction item 时才算支持，避免中间链路吞掉触发项后误报成功；旧端点的 `compact_model_mapping` 不参与该探测。

上游 `x-codex-turn-state` 会从 HTTP 流式、非流式、SSE 转 JSON 和 passthrough 响应显式回传。服务按 API Key 与客户端原始 session 记录最近一次向下游提交该状态的铸造账号；后续 failover 换号时，已知由其它账号铸造的客户端回显会被剥离，同账号或没有溯源证据的值保持透传。首输出守卫只有在暂存响应头真正提交后才记录溯源，废弃 attempt 不得污染后续判断。

账号设置页中的“旧版 Compact 端点”是能力覆盖而不是协议开关：`force_on` 只把账号视为可承接旧端点并提高其 Compact 支持等级，`force_off` 只将账号排除在旧端点调度之外；两者都不会把普通 Responses 或原生 V2 改写成 `/responses/compact`，也不会启用或禁用原生 V2。旧端点的 OpenAI OAuth GPT-5.6 请求还会把 `reasoning.effort=max` 降为 `xhigh`，原生 V2 则保留常规 Responses 推理强度语义。

官方 Codex WebSocket v2 会先发送 `generate=false` 的预热 `response.create`，再以预热响应 ID 作为业务请求的 `previous_response_id`。严格续接比较会忽略逐请求变化的 `client_metadata`、仅用于传输的 `stream_options`，并把 `generate=false` 与后续省略该字段视为等价；`generate=true` 以及 model、instructions、tools、reasoning、store 等上下文字段仍必须保持一致，避免把无关请求错误串接。

OpenAI OAuth 的 HTTP、passthrough、旧版 Compact 与 WebSocket 出站会在模型映射和本地 fast 策略处理完成后，由网关生成 `x-codex-routing-hint`。提示至少包含最终上游模型；只有有效的 `priority`、`ultrafast` 或 `flex` 才附带 tier，`fast` 先规范化为 `priority`，`default`、未知值和空值均保持 model-only。`ultrafast` 采用 Fast 的 2 倍计费倍率，并可由 OpenAI Fast/Flex 策略单独匹配。旧版 Compact 规范化必须保留 `service_tier`，否则提示会丢失已经生效的路由层级。该头由网关独占控制：所有账号类型都会先删除调用方及账号覆盖提供的任意大小写变体，只有 OpenAI OAuth 路径会重新生成；API Key 路径不得透传伪造提示。OAuth HTTP 也不再自动注入或透传旧版 `responses=experimental` beta 标记，但同一头中的其它独立 beta 项仍保留。

WebSocket 连接池把 routing hint 视为拨号和普通复用的软亲和：优先复用相同提示建立的连接，池满时仍可在硬兼容连接上排队，显式 continuation 也不会仅因提示变化而断链。握手 beta feature 与本 fork 的 TLS fingerprint profile 仍是硬兼容键，任一变化都禁止复用，并会使尚未完成的旧目标预热拨号失效。路由诊断只记录网关推导的最终模型、规范化 tier、传输类型、账号 ID、是否生成提示和 WS 亲和决策，不记录提示头值、token 或凭据。

Responses WebSocket 的 TTFT 只从实际 token delta 计算；若上游没有 delta，则携带完整文本或工具参数的 `response.output_text.done`、`response.function_call_arguments.done` 可作为语义输出兜底。`response.completed`、`response.done` 以及 content part/output item 等结构终态不产生 TTFT，纯终态响应保持未观测状态，避免把总耗时误记为首 token 延迟。

WebSocket relay 的连接级与每轮 TTFT 独立记录；不带 `response_id` 的 token delta 归属当前活跃轮次，第二轮及后续轮次不能因连接已记录首 token 而漏记。

Responses HTTP/SSE 同样区分结构进度与可见输出：`response.created`、空 reasoning item 等进度可以提交当前 attempt、解除首输出超时并关闭 pre-output failover 窗口，但不记录 TTFT；非空文本/工具 delta、完整文本或工具参数、图片结果以及终态内实际 output 才开始 TTFT。只携带 usage 的终态必须保持 TTFT 未观测。

Responses 合成、OAuth 转换和 OAuth passthrough 的内置 Codex 基础指令仅在请求头识别为官方 Codex 客户端（或启用 `force_codex_cli`）时按请求模型补入；其它客户端不注入该提示词。OAuth passthrough 的 Codex 请求仍可省略 `instructions`，显式提供的非空字符串保持不变，空白或非字符串值在本地拒绝。该规则同时适用于 Responses SSE 与旧版 Compact 请求。

Responses Lite 通道由 HTTP `X-OpenAI-Internal-Codex-Responses-Lite: true` 或 WebSocket `client_metadata` 中的对应标记识别，不根据模型名称推断。未携带 `input.additional_tools` 的请求统一补齐顶层 `parallel_tool_calls=false`；客户端在 `additional_tools` 请求中显式提供的该字段和值必须保留。OAuth 账号还会统一设置 `reasoning.context=all_turns`，并把私有 namespace 工具声明迁入 `input.additional_tools`；OpenAI API Key 账号在出站前将顶层及 `input[]` 中的 `additional_tools` 声明按序合并到顶层 `tools`，移除原载体，保留原有 `tools` 与客户端显式提供的并行调用值。未携带 Lite 标记的普通 Responses、Grok 和专用 Images 请求不应用这些 Lite 字段约束。

OpenAI OAuth 账号承接 Anthropic `count_tokens` 时会调用 Responses `input_tokens` 端点；缺少 scope、端点不存在，或上游代理在 API 前返回 HTML 格式的 `403` 时，网关改用本地 token 估算并返回成功结果。这类端点级失败不会冷却、临时踢出或标错账号；其它结构化鉴权与上游错误仍进入正常健康策略。

OpenAI OAuth 的普通 Responses 请求默认原样保留 Codex namespace 工具声明，并保留 `function_call`、`tool_call`、`custom_tool_call`、`mcp_tool_call` 历史项上的 `namespace`；普通消息等非调用项上的残留字段仍会清理。旧版 Compact 请求始终摊平 namespace 并移除输入项字段，API Key 出口也按标准 Responses schema 清理。API Key Responses 回放还会校验输入项 ID 前缀：message 使用 `msg`、工具调用使用 `fc`、reasoning 使用 `rs`；不符合类型约束的 ID 直接删除而不改写，避免伪造标识指向另一上游对象。仅当 OAuth 账号的兼容中转不接受 namespace 时，才应启用账号 `extra.openai_responses_flatten_namespaces=true` 恢复平名行为。每次 failover attempt 都会清空上一账号登记的平名映射，避免响应还原状态串到下一账号。

Responses 工具定义在进入 OAuth passthrough、Codex transform、Grok 或 API Key Chat 分流前统一修正显式为 `null` 的 `parameters.type`，将其归一为 `object`；处理范围包括顶层 `tools[]` 和多轮历史 `input[].tools[]` 中的嵌套工具。缺失 `type` 的合法宽松 Schema 保持原样，不能为了兼容而补写并收窄客户端语义。

Responses 请求降级到 Chat Completions 时，工具结果中的 `input_image`、`image_url` 和完整图片 data URL 不能留在只接受文本的 `tool` message。转换器会按 `call_id` 从工具结果中提取图片，把原位置替换为稳定标记，并在对应的一组工具回复后追加用户多模态消息；并行调用按工具声明顺序归属图片，孤儿或未回答调用不携带媒体。没有可识别图片的工具结果必须保留原始字节，避免无关 JSON 重编码改变提示缓存前缀。

OpenAI API Key 账号以 `force_chat_completions` 承接 `/v1/messages` 时，Chat 流中的并行 `tool_calls` 必须按 `tool_calls[].index` 聚合 ID、名称和全部参数分片，在流收尾时再按 index 顺序生成各自连续闭合的 `content_block_start`、`input_json_delta`、`content_block_stop`；参数分片暂存后一次拼接，聚合期间通过 Anthropic `ping` 维持下游活动，文本与 thinking 仍即时流式输出。空工具参数归一为 `{}`，call ID 保持原样，以便下一轮 `tool_result.tool_use_id` 配对。Anthropic `tool_choice.disable_parallel_tool_use=true` 映射为 Chat 顶层 `parallel_tool_calls=false`，字段缺失或为 `false` 时保持默认 `true`；`auto`、`any`、`none` 和具名工具的选择语义不变。

## 模型与能力

客户端模型先经过 Key、渠道和账号层映射。OpenAI 内置别名、reasoning effort 归一化、旧版 Compact 端点支持、图像/embedding 能力和传输能力会影响候选账号；模型列表只公开当前分组可请求的结果。

API Key endpoint capability 可通过探测或配置表达 `responses`、`chat_completions`、`embeddings` 等能力；`seedance` 只接受管理员显式配置，不由普通文本端点探测推断。OAuth/Codex 账号还可能包含 Realtime、WebSocket、旧版 Compact 端点状态和客户端身份限制。未知模型可以在管理员明确配置的兼容上游中透传，但没有定价或能力证据时不能虚构价格与功能。

Images API 的流式与非流式上游请求都脱离客户端请求取消信号继续执行，并由上游响应超时控制最终回收。OpenAI API Key 账号连接测试复用相同的图片模型识别规则，命中后直接测试 `/v1/images/generations`；`doubao-seedream-*` 映射为 Ark `ep-*` 接入点时仍按映射前的模型族选择 Images 测试。生图属于长耗时且上游可能已经产生实际成本的媒体任务；客户端中途断开不能取消上游并丢失已完成图片的计费结果。下游写失败不改变图片产出和结算事实。

OAuth Images 通过 Responses 主控模型调用独立的 `image_generation` 工具模型：当前内置 GPT Image 2.5 Flare/Sunburst，主控模型默认 `gpt-5.6-luna`，可通过 `SUB2API_IMAGES_MAIN_MODEL` 运维覆盖。模型列表、账号测试、请求转换和计费均保留工具模型与主控模型的区分；远程价表尚未包含 GPT Image 2.5 时使用内置价格兜底，不能回退到旧图片模型价格。主控模型被套餐门控拒绝属于配置错误，不应冷却图片模型或账号。

### 新模型兼容

默认目录包含 GPT-6 Sol/Luna、GPT-6.1 Sol/Terra；路由和价格归一化保留这些模型及已支持的推理后缀，不能落到旧 GPT-5 默认模型。GPT-6.1 Sol 禁止 `none`/`minimal`，转换层以最终账号映射模型执行校验，不能静默提高推理强度。Claude Opus/Sonnet/Haiku 5.5 通过兼容入口转发时按最终模型生成各自的思考参数，并保留签名历史。

图片编辑 multipart 单分片最多 50 MiB；读取超过上限立即拒绝，不能把被截断的数据当作有效图片转发。下载上限与上传上限分开管理。

## 额度与调度

OpenAI 是通用高级调度器的能力适配者之一，而不是该调度器的全局所有者。只有最终目标 Group 的 `scheduler_type=advanced` 时，OpenAI 路径才在共同 active/schedulable、分组、模型、限流和并发硬过滤后使用通用 Top-K 评分；`basic` 保留原有默认选择路径。高级分组可用稀疏 `advanced_scheduler_overrides` 覆盖全局 Top-K、评分权重和粘性开关，未设置字段继续继承网关设置。高级分组还会考虑所需 transport/capability、账号优先级、负载、排队、错误率、近期延迟、配额余量和粘性上下文。previous response、WebSocket 会话和显式 session 可约束账号复用；只有策略允许时才能迁移。

OpenAI 专属能力只在账号和请求具备对应条件时加入候选或分数：Responses transport、WebSocket、旧版 Compact、previous response、订阅优先和 Codex 额度余量都不会排除缺失这类可选信号的普通账号。OAuth 5 小时、7 天等上游窗口和自动暂停仍由 OpenAI 设置及账号运行状态控制，不随高级调度器通用化而迁移到其它平台。

单凭据 API Key 在首输出前收到 `server_is_overloaded` 或 `slow_down` 流内降载错误时，按响应头或错误事件中的 `Retry-After`、`Retry-After-Ms` 确定同号退避下限。上游建议等待超过 8 秒时直接进入切号流程。池模式沿用账号自身的重试策略。

OpenAI API Key 的 HTTP 自动透传按出站正文实际发送的模型记录模型级冷却；选号检查实际模型，也接受尚未过期的旧映射名冷却记录。

OAuth 账号的 5 小时、7 天等上游窗口和重置时间保存在账号运行状态中，可触发临时限流或自动暂停；API Key endpoint capability 仍可独立探测。OpenAI 不再采集上游站点声明倍率，也不按该值进行低倍率优先或高级评分。账户本地 `rate_multiplier` 和渠道上游计费模型来源继续用于 TokenRouter 结算，但都不是用户余额、订阅、Key 限额或用户平台额度。

管理 API 的 `GET /admin/openai/accounts/:id/quota` 保持只读；账号列表使用 `POST /admin/openai/accounts/:id/quota/refresh` 查询上游并把重置次数写入 `account.extra.codex_reset_credit_snapshot`。正数次数只有同时取得到期明细时才覆盖快照，前端水合时过滤已过期明细并把次数收敛到仍有效的卡片数量。该 extra 键只用于展示缓存，不触发调度 outbox；Spark 影子账号的查询可解析母账号额度，但快照仍写在被查询的行上，且列表继续只提供查询入口，不提供真实重置按钮。

## 失败与诊断

账号状态更新使用凭据快照/CAS，避免较早请求在 token 已刷新后再次封禁账号。401/403、429、endpoint 不支持、内容策略、网络错误和上游 5xx 分别分类；只有可切换且客户端响应未开始的失败才进入下一账号。OpenAI 上游代理或 CDN 返回的 HTML 403 只证明当前链路或端点被阻断：请求仍可按既有规则 failover，但不得递增连续 403 计数、临时停调或永久禁用账号；结构化 JSON 与纯文本 403 继续按账号级策略处理。API Key passthrough 池模式会把 `pool_mode_retry_status_codes` 命中的 HTTP 错误先转换为未提交响应的 failover，在同账号预算耗尽后才换号；未配置时默认覆盖 401、403、429，显式空列表可关闭这类按状态码重试。原生 Responses 上游返回的确定性 `400` 在现有账号策略、池模式重试和错误透传规则均未要求改写或故障转移时，按真实 400 回写，并保留脱敏后的 `message` 与诊断所需 `type`、`code`、`param`；瞬时处理错误和容量类 400 仍保持可重试或通用网关错误语义。图片模型被 Codex 文本端点以 plan-gated `400` 拒绝时属于端点错配：当前尝试仍切号，但不写模型冷却，避免影响同账号后续通过 `/v1/images/*` 正常生图；专用 Images 端点上的同类拒绝仍按真实账号能力缺失冷却，图片模型的 `404 model_not_found` 也不豁免。Responses HTTP 与 WebSocket v2 首次发送时保留加密 reasoning/compaction；若上游明确返回 `invalid_encrypted_content`，同账号恢复最多重试一次，清理账号绑定的加密状态但保留未加密 compaction。

账号与模型组合的瞬时失败按连续结果累计：首次失败只记录，第二次短冷却，第三次及以后长冷却。请求间隔较长不能把持续故障误当成恢复，只要未超过状态回收 TTL，稀疏流量中的失败仍继续累计；任一成功结果立即清零该组合。TTL 只负责回收长期不再使用的条目，不能兼作短窗口的连续失败重置条件。

流式错误要保持 SSE/WebSocket 协议完整；Responses 可产生 `response.failed`，非流接口返回相应 OpenAI envelope。入站 WebSocket 的下行写不得继承独立的 ingress 租约取消信号：旧 ingress 路径绑定客户端请求生命周期并叠加 write timeout，v2 relay 只受 write timeout 限制，退出路径再通过显式 Close/CloseNow 回收连接；这样租约丢失不会在终态事件写入期间抢先硬关 TCP，客户端可先收到终态事件，再收到 1013 关闭帧。上行写继续继承控制面取消，以便快速回收上游连接。HTTP 200 SSE 中的 `rate_limit_exceeded` 按语义状态 429 进入故障转移与池模式重试，但不使用该 200 响应的正常配额快照头写入默认账号冷却。上游容量降载通常先发 `error`、再以 `response.failed` 收尾；`server_is_overloaded` / `slow_down` 的前置错误帧在尚无业务输出时继续留在 attempt 缓冲中，触发有界同账号重试和 pre-output failover，并按请求级瞬时故障处理，不冷却当前账号。已有真实输出或重试耗尽后不能重放请求，SSE 与 WS HTTP bridge 会仅在客户端副本中把这两个致命码改为可重试的 `server_error`，原始事件仍用于账号策略与观测。客户端尚未收到业务输出时，池模式账号的其它瞬态流内处理错误也可在请求级预算内重试同一账号；旧版 Compact 桥接心跳注释不算业务输出，即使已提交 200 响应头，只要没有语义 SSE 载荷，最终失败仍必须追加 `response.failed`。OpenAI Responses 标准流与 passthrough 流若只收到前导事件和完全不含 output、usage、error 的 `response.completed` / `response.done`，会在尚未写出客户端业务内容时按静默拒绝切换账号，而不是记录 0/0 成功；终态含 usage、error、任一输出项，或此前已出现语义输出时均不触发该规则。一旦真实输出开始，网关不得重放请求或切换账号。最终错误还可命中[网关错误响应策略](gateway_error_policy.md)，但规则不会把失败结算成成功。排障应同时检查账号类型、required transport/capability、客户端限制、privacy status、模型映射、quota reset、代理/TLS 和 attempt 记录。

相关文档：[网关请求生命周期](../architecture/gateway_request_lifecycle.md)、[账号调度与缓存一致性](../architecture/account_scheduling_and_cache.md)、[模型目录与市场](model_catalog_and_marketplace.md)。
