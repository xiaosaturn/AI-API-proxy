import { useMutation, useQuery } from '@tanstack/react-query'
import { CheckCircle2, Code2, Copy, Download, ExternalLink, Link2, LoaderCircle, ShieldCheck, SlidersHorizontal, TerminalSquare } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch } from '../api/client'
import { publicAPIBaseURL } from '../config'
import { imageTargetPresetGroups } from '../lib/imageSpecs'
import type { APIKey } from '../types'

type HTTPMethod = 'GET' | 'POST'

type EndpointParameter = {
  name: string
  required: boolean
  description: string
}

type EndpointGuide = {
  id: string
  method: HTTPMethod
  path: string
  title: string
  description: string
  contentType: string
  parameters: EndpointParameter[]
  curlExample: string
  jsonExample?: string
  requestBodyNote?: string
  response: string[]
  notes: string[]
  imageSizePresets?: boolean
}

type ClientGuide = {
  id: string
  title: string
  description: string
  icon: typeof Code2
  steps: string[]
  settings?: Array<{ label: string; value: string; description?: string }>
  codeBlocks?: Array<{ title: string; copyLabel: string; content: string }>
  notes: string[]
}

type CCSwitchAction = 'launch' | 'copy'

type ImportFeedback = {
  kind: 'success' | 'error'
  message: string
}

function buildCCSwitchDeepLink(baseURL: string, apiKey: string, model: string) {
  const params = new URLSearchParams({
    resource: 'provider',
    app: 'codex',
    name: 'XiaoSaturn',
    endpoint: baseURL,
    apiKey,
    homepage: 'https://xiaosaturn.com',
    model,
    notes: 'XiaoSaturn AI API 中转站（Responses 原生协议）',
    enabled: 'false',
  })
  return `ccswitch://v1/import?${params.toString()}`
}

function importErrorMessage(reason: unknown) {
  return reason instanceof Error ? reason.message : '无法生成 CCSwitch 导入配置，请稍后重试'
}

const supportedEndpoints = [
  { method: 'GET', path: '/v1/models', description: '获取当前账号可用的模型列表' },
  { method: 'POST', path: '/v1/chat/completions', description: 'Chat Completions 对话与流式输出' },
  { method: 'POST', path: '/v1/responses', description: 'Responses API 文本及多模态响应' },
  { method: 'POST', path: '/v1/responses/compact', description: '压缩长会话的 Responses 上下文' },
  { method: 'POST', path: '/v1/messages', description: 'Anthropic Messages 兼容消息接口' },
  { method: 'POST', path: '/v1/images/generations', description: '使用 GPT Image 模型根据提示词生成图片' },
  { method: 'POST', path: '/v1/images/edits', description: '上传原图并根据提示词编辑图片' },
  { method: 'POST', path: '/v1/images/variations', description: '基于上传图片生成视觉变体' },
] as const

function buildClientGuides(baseURL: string): ClientGuide[] {
  return [
    {
      id: 'client-codex',
      title: 'Codex 直接接入',
      description: '适用于 Codex CLI、Codex IDE 扩展和桌面端。本站使用 Responses 协议，配置文件必须放在用户级 ~/.codex 目录。',
      icon: Code2,
      steps: [
        '先调用 GET /v1/models，确认你的 Key 可以使用的模型 ID；下方以 gpt-5.6-sol 为例。',
        '把 config.toml 保存到 ~/.codex/config.toml；Windows 对应目录通常是 %USERPROFILE%\\.codex。',
        '把 auth.json 保存到同一目录，并将占位内容替换为本站 API Key。',
        '完全退出并重新启动 Codex，然后新建会话进行测试。',
      ],
      codeBlocks: [
        {
          title: '~/.codex/config.toml',
          copyLabel: '复制 Codex 配置',
          content: `model_provider = "xiaosaturn"
model = "gpt-5.6-sol"
model_reasoning_effort = "medium"
disable_response_storage = true

[model_providers.xiaosaturn]
name = "XiaoSaturn"
base_url = "${baseURL}"
wire_api = "responses"
requires_openai_auth = true
supports_websockets = false`,
        },
        {
          title: '~/.codex/auth.json',
          copyLabel: '复制认证配置',
          content: `{
  "OPENAI_API_KEY": "rly_live_替换为你的本站APIKey"
}`,
        },
      ],
      notes: [
        'model_provider 的值必须与 [model_providers.xiaosaturn] 的后缀一致，否则 Codex 会忽略自定义地址。',
        '建议从 medium 推理等级开始；简单问答可改为 low，以缩短首字等待时间。实际可用等级取决于模型。',
        'auth.json 包含完整密钥，不要上传到代码仓库、网盘或发送给他人。已有 Codex 配置时请合并字段，不要覆盖原来的 MCP、插件和项目配置。',
      ],
    },
    {
      id: 'client-ccswitch',
      title: 'CCSwitch 接入 Codex',
      description: '适合需要在多个供应商之间切换的用户。本站已原生支持 /v1/responses，无需进行 Chat Completions 协议转换。',
      icon: SlidersHorizontal,
      steps: [
        '打开 CCSwitch，切换到顶部的 Codex 页面，点击右上角“+”添加供应商。',
        '选择“自定义配置”，按下方字段填写；API Key 使用本站控制台生成的 rly_live_ 开头密钥。',
        '点击“获取模型”或“检测”，选择接口实际返回的模型，例如 gpt-5.6-sol。',
        '保存并切换到该供应商。若模型列表未刷新，请完全退出后重新启动 Codex。',
      ],
      settings: [
        { label: '供应商名称', value: 'XiaoSaturn', description: '名称可自定义' },
        { label: 'API Key', value: 'rly_live_你的本站APIKey', description: '不要填写上游供应商密钥' },
        { label: 'API 请求地址', value: baseURL },
        { label: '默认模型', value: 'gpt-5.6-sol', description: '以 GET /v1/models 返回值为准' },
        { label: 'API 格式', value: 'Responses（原生）', description: '不要选择 Chat Completions 转换' },
        { label: '需要本地路由', value: '关闭', description: '本站原生支持 Responses' },
        { label: 'Full URL 模式', value: '关闭', description: '填写的是 Base URL，不是 /responses 完整地址' },
      ],
      notes: [
        '若你主动开启了 CCSwitch 路由接管，Codex 的 Base URL 可能显示为 http://127.0.0.1:15721/v1，这是 CCSwitch 本地转发地址，属于正常现象。',
        '切换后可检查 ~/.codex/config.toml：顶层必须存在 model_provider，并且对应的 [model_providers.xxx] 中必须有正确的 base_url。',
        'CCSwitch 当前的一键导入会将 Codex 推理等级默认设为 high；如果更重视响应速度，导入后可改为 medium 或 low。',
        'CCSwitch 只负责切换和转发模型请求。配置成功不等于 Codex 会自动调用图片生成接口；图片生成仍需客户端具备相应工具或直接调用 /v1/images/generations。',
      ],
    },
  ]
}

function buildEndpointGuides(baseURL: string): EndpointGuide[] {
  const guides: EndpointGuide[] = [
    {
      id: 'guide-models',
      method: 'GET',
      path: '/v1/models',
      title: '查询可用模型',
      description: '在正式调用前获取当前渠道可用的模型 ID。后续请求中的 model 必须使用返回的 id，不能使用模型显示名称。',
      contentType: '无需请求体',
      parameters: [
        { name: 'Authorization', required: true, description: '请求头，格式为 Bearer <你的中转站 API Key>。' },
      ],
      requestBodyNote: '此 GET 接口无需 JSON 请求体。',
      curlExample: `curl "${baseURL}/models" \\
  -H "Authorization: Bearer $RELAY_API_KEY"`,
      response: [
        '成功时 object 为 list，data 是模型数组。',
        '使用 data[].id 作为其他接口的 model 参数。',
      ],
      notes: ['模型列表可能随管理员的渠道配置变化，程序不要把模型 ID 永久写死。'],
    },
    {
      id: 'guide-chat',
      method: 'POST',
      path: '/v1/chat/completions',
      title: 'Chat Completions 对话',
      description: '兼容常见 OpenAI Chat Completions 调用方式，适合已有项目迁移、多轮消息和 SSE 流式输出。',
      contentType: 'application/json',
      parameters: [
        { name: 'model', required: true, description: '模型 ID，先通过 GET /v1/models 查询。' },
        { name: 'messages', required: true, description: '对话消息数组；每项至少包含 role 与 content。' },
        { name: 'stream', required: false, description: '设为 true 时使用 SSE 逐块返回，默认为 false。' },
        { name: 'max_completion_tokens', required: false, description: '限制本次生成的最大 token 数；是否支持取决于模型。' },
        { name: 'temperature', required: false, description: '控制输出随机性；不同模型的支持范围可能不同。' },
        { name: 'tools', required: false, description: '声明可调用工具；仅在当前模型和上游渠道支持时可用。' },
      ],
      jsonExample: `{
  "model": "<已开放的模型 ID>",
  "messages": [
    {"role": "developer", "content": "回答要简洁。"},
    {"role": "user", "content": "用一句话解释 API 网关。"}
  ],
  "stream": false
}`,
      curlExample: `curl "${baseURL}/chat/completions" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "<已开放的模型 ID>",
    "messages": [
      {"role": "developer", "content": "回答要简洁。"},
      {"role": "user", "content": "用一句话解释 API 网关。"}
    ],
    "stream": false
  }'`,
      response: [
        '非流式请求通常从 choices[0].message.content 读取文本。',
        '流式请求返回 text/event-stream，按 choices[].delta 增量拼接，收到 [DONE] 后结束。',
        'usage 中通常包含输入、输出及总 token 用量。',
      ],
      notes: ['新项目建议优先考虑 Responses API；旧项目可直接使用此接口减少迁移成本。'],
    },
    {
      id: 'guide-responses',
      method: 'POST',
      path: '/v1/responses',
      title: 'Responses API',
      description: 'OpenAI 新一代统一响应接口，适合文本、多模态输入、工具调用及连续会话。',
      contentType: 'application/json',
      parameters: [
        { name: 'model', required: true, description: '模型 ID，先通过 GET /v1/models 查询。' },
        { name: 'input', required: true, description: '可传字符串，也可传带 role 和 content 的输入项数组。' },
        { name: 'instructions', required: false, description: '本次请求的高优先级指令。' },
        { name: 'previous_response_id', required: false, description: '上一轮响应 ID，用于延续会话；不要同时重复发送相同历史。' },
        { name: 'max_output_tokens', required: false, description: '限制本次响应生成的最大 token 数。' },
        { name: 'stream', required: false, description: '设为 true 时通过 SSE 返回响应事件。' },
        { name: 'tools', required: false, description: '声明可用工具；具体能力取决于模型和上游渠道。' },
      ],
      jsonExample: `{
  "model": "<已开放的模型 ID>",
  "instructions": "回答要准确、简洁。",
  "input": "用一句话解释什么是 API 网关。",
  "stream": false
}`,
      curlExample: `curl "${baseURL}/responses" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "<已开放的模型 ID>",
    "instructions": "回答要准确、简洁。",
    "input": "用一句话解释什么是 API 网关。",
    "stream": false
  }'`,
      response: [
        '原始响应的 output 是输出项数组；文本通常位于 output[].content[] 中 type 为 output_text 的 text 字段。',
        '保存顶层 id，可在下一轮通过 previous_response_id 延续上下文。',
        '流式模式按 response.output_text.delta 等事件增量处理，直到 response.completed。',
      ],
      notes: ['参数支持度由实际模型决定。第三方兼容渠道可能只实现 Responses API 的一部分能力。'],
    },
    {
      id: 'guide-compact',
      method: 'POST',
      path: '/v1/responses/compact',
      title: '压缩 Responses 上下文',
      description: '把较长的 Responses 会话压缩成更短的上下文，降低后续请求的上下文占用。适合长时间连续对话。',
      contentType: 'application/json',
      parameters: [
        { name: 'model', required: true, description: '执行压缩的模型 ID，应与原会话兼容。' },
        { name: 'previous_response_id', required: false, description: '要压缩的已有响应 ID；与 input 至少提供一种。' },
        { name: 'input', required: false, description: '也可直接传需要压缩的完整输入项数组。' },
        { name: 'instructions', required: false, description: '压缩时需要保留的额外规则或上下文指令。' },
      ],
      jsonExample: `{
  "model": "<与原会话兼容的模型 ID>",
  "previous_response_id": "resp_xxx"
}`,
      curlExample: `curl "${baseURL}/responses/compact" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "<与原会话兼容的模型 ID>",
    "previous_response_id": "resp_xxx"
  }'`,
      response: [
        '成功时 object 为 response.compaction，output 是可继续传给 Responses API 的压缩结果。',
        'usage 表示本次压缩消耗的 token；压缩本身也会产生调用费用。',
      ],
      notes: [
        '另一种用法是省略 previous_response_id，改为传入完整 input 数组。',
        '不要自行修改压缩结果中的加密内容；后续请求应完整保留并传回。',
      ],
    },
    {
      id: 'guide-messages',
      method: 'POST',
      path: '/v1/messages',
      title: 'Messages 消息接口',
      description: '提供 Anthropic Messages 风格的消息调用方式，适合使用 Messages 协议的客户端和 SDK。',
      contentType: 'application/json',
      parameters: [
        { name: 'model', required: true, description: '支持 Messages 协议的模型 ID。' },
        { name: 'max_tokens', required: true, description: '本次最多生成的 token 数。' },
        { name: 'messages', required: true, description: 'user/assistant 消息数组；系统指令应放在顶层 system。' },
        { name: 'system', required: false, description: '顶层系统提示词，不作为 messages 数组中的 system role。' },
        { name: 'stream', required: false, description: '设为 true 时通过 SSE 返回 Messages 事件。' },
        { name: 'temperature', required: false, description: '控制输出随机性；是否支持取决于模型。' },
        { name: 'tools', required: false, description: '工具定义数组，仅在上游模型支持时使用。' },
      ],
      jsonExample: `{
  "model": "<已开放的 Messages 模型 ID>",
  "max_tokens": 512,
  "system": "回答要简洁。",
  "messages": [
    {"role": "user", "content": "你好，请介绍一下你自己。"}
  ],
  "stream": false
}`,
      curlExample: `curl "${baseURL}/messages" \\
  -H "x-api-key: $RELAY_API_KEY" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "<已开放的 Messages 模型 ID>",
    "max_tokens": 512,
    "system": "回答要简洁。",
    "messages": [
      {"role": "user", "content": "你好，请介绍一下你自己。"}
    ],
    "stream": false
  }'`,
      response: [
        '非流式响应的 content 是内容块数组，文本通常位于 content[] 中 type 为 text 的 text 字段。',
        'stop_reason 表示结束原因，usage 包含 input_tokens 与 output_tokens。',
        '流式请求按 message_start、content_block_delta、message_stop 等 SSE 事件处理。',
      ],
      notes: [
        '原生 Anthropic 客户端可使用 x-api-key；其他客户端也可以继续使用 Authorization: Bearer。两者都填写本站 Relay API Key。',
        '不要把 CLIProxyAPI、Codex 或 Anthropic 上游认证密钥发送到本站接口。',
      ],
    },
    {
      id: 'guide-image-generations',
      method: 'POST',
      path: '/v1/images/generations',
      title: '根据提示词生成图片',
	      description: '使用 GPT Image 模型根据文字提示生成图片。gpt-image-2.5 和 gpt-image-2 会优先直接使用符合官方规则的自定义画布；不符合时选择最接近的合法画布，并将结果处理为要求的精确像素。闲鱼订单的一次性 Key 固定使用 gpt-image-2，并锁定卖家创建时选择的图片数量、尺寸、质量和输出格式。',
      contentType: 'application/json',
	  imageSizePresets: true,
      parameters: [
        { name: 'prompt', required: true, description: '图片内容描述，建议同时写明主体、场景、风格、构图和光线。' },
        { name: 'model', required: false, description: '支持 gpt-image-2.5、gpt-image-2、gpt-image-1.5、gpt-image-1、gpt-image-1-mini、chatgpt-image-latest；默认 gpt-image-2。一次性 Key 可省略，服务端会自动补齐。' },
        { name: 'size', required: false, description: '目标像素尺寸，格式为 WIDTHxHEIGHT；支持下方 45 个常用尺寸，也支持其他自定义尺寸，但宽和高都必须是 16 的倍数并位于 256–4096 px。一次性 Key 必须与卖家交付规格一致，也可以省略并由服务端补齐。' },
        { name: 'quality', required: false, description: '支持 low、medium、high；一次性 Key 必须与交付规格一致，也可以省略。' },
        { name: 'n', required: false, description: '生成数量为 1–10；一次性 Key 必须与订单数量一致，也可以省略。' },
        { name: 'output_format', required: false, description: '上游兼容参数，支持 png、jpeg、webp；Relay 对外统一转换为 PNG，一次性 Key 仍必须与交付规格一致，也可以省略。' },
        { name: 'background', required: false, description: '背景设置；仅部分 GPT Image 模型支持透明背景。' },
      ],
      jsonExample: `{
  "model": "gpt-image-2.5",
  "prompt": "一只戴宇航头盔的橘猫，漂浮在土星环前，电影感光线",
  "size": "2048x1152",
  "quality": "medium",
  "output_format": "png",
  "n": 1
}`,
      curlExample: `curl "${baseURL}/images/generations" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "gpt-image-2.5",
    "prompt": "一只戴宇航头盔的橘猫，漂浮在土星环前，电影感光线",
    "size": "2048x1152",
    "quality": "medium",
    "output_format": "png",
    "n": 1
  }'`,
      response: [
		'结果位于 data 数组，Relay 会统一转换为 PNG，并在 data[].b64_json、data[].image_base64 返回完整 Base64；启用 COS 时还会提供 data[].url。实际宽高会严格等于 size。',
		'gpt-image-2.5 和 gpt-image-2 的目标尺寸若满足边长为 16 的倍数、长宽比不超过 3:1、总像素 655360–8294400 且最长边不超过 3840，会原样发送给上游；否则映射到最接近的合法画布，再居中裁剪并缩放。',
		'普通 Key 使用 gpt-image-2.5 时，Relay 将模型名原样发给上游。返回有效 usage 时按 Token 结算，缺少用量时按画布方向和质量对应的单张回退价结算。gpt-image-2 仍使用原来的画布估算方式。',
      ],
      notes: [
		'服务端图片请求总时限当前为 5 分钟，客户端建议设置为 5 分 15 秒左右，以便收到服务端返回的明确错误。',
		'自定义尺寸的 width 和 height 都必须能被 16 整除，否则接口返回 400 invalid_request_error。',
		'data[].url 是可长期访问的 CDN 地址，不是仅在当前浏览器有效的 blob 临时地址。',
        '单次请求的图片数量 × 单张目标像素不能超过 5000 万；超出时请减少数量或尺寸。',
	        '一次性 Key 可不传 model、size、quality、n 和 output_format，服务端会自动使用订单规格；主动传入时必须完全一致。',
	        '一次性 Key 创建时按官方图片输出 Token 公式、质量、数量和管理员倍率冻结总价，调用后不会因上游 usage 波动改变订单价格。',
        '一次性 Key 只有在成功返回图片且结算完成后才失效；明确的 4xx/5xx 失败可以继续使用。',
        '网络中断等无法确认结果的情况会返回 409 或 502 并暂停 Key，需要联系卖家人工核对，请不要反复并发提交。',
      ],
    },
    {
      id: 'guide-image-edits',
      method: 'POST',
      path: '/v1/images/edits',
      title: '编辑已有图片',
      description: '上传原图并用提示词描述修改目标。可选上传遮罩，只修改遮罩指定的区域；一次性图片 Key 也可用于本接口，成功交付后即失效。',
      contentType: 'multipart/form-data',
	  imageSizePresets: true,
      parameters: [
        { name: 'image', required: true, description: '要编辑的本地图片文件；格式与大小限制取决于模型。' },
        { name: 'prompt', required: true, description: '编辑要求，应明确哪些内容保持不变、哪些内容需要修改。' },
        { name: 'model', required: false, description: '默认 gpt-image-2。gpt-image-2.5 和 gpt-image-2 均支持下方 45 个常用尺寸及自定义尺寸。一次性 Key 可省略，由服务端使用订单模型。' },
        { name: 'mask', required: false, description: '可选遮罩图片。透明区域通常表示需要编辑的位置。' },
        { name: 'size', required: false, description: '目标输出尺寸。支持下方全部常用尺寸，也支持其他 WIDTHxHEIGHT 自定义尺寸，但 width 和 height 都必须能被 16 整除。一次性 Key 最终以订单尺寸为准。' },
        { name: 'quality', required: false, description: '支持 low、medium、high，默认 medium；一次性 Key 最终以订单质量为准。' },
        { name: 'output_format', required: false, description: '上游兼容参数，支持 png、jpeg、webp；Relay 对外统一转换为 PNG，一次性 Key 最终以订单规格为准。' },
        { name: 'n', required: false, description: '生成结果数量，范围 1–10；数量乘以目标像素不能超过 5000 万。一次性 Key 最终以订单张数为准。' },
      ],
      requestBodyNote: '此接口需要上传图片，使用 multipart/form-data，不能改成 JSON 请求体；gpt-image-2 会自动按高保真处理输入图，不要发送 input_fidelity 参数。完整表单参数已包含在下方 curl 示例中。',
      curlExample: `curl "${baseURL}/images/edits" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -F "model=gpt-image-2.5" \\
  -F "image=@./input.png" \\
  -F "prompt=保留主体不变，把背景改成日落时的海边" \\
  -F "size=2048x1152" \\
  -F "quality=high" \\
  -F "output_format=png" \\
  -F "n=1"`,
      response: [
        'gpt-image-2.5 和 gpt-image-2 的结果位于 data 数组，Relay 会统一返回 PNG Base64（data[].b64_json 和 data[].image_base64）；启用 COS 时同时提供 data[].url，图片实际宽高会严格等于 size。',
        'X-Relay-Output-Size 表示最终尺寸，X-Relay-Upstream-Size 表示实际发送给上游的合法画布尺寸。',
      ],
      notes: [
        'gpt-image-2.5 编辑按文本输入、参考图输入和图片输出分别计费。缺少输出用量或无法区分输入类型时，按规格回退价结算。',
        '使用 curl -F 时不要手动填写 Content-Type；curl 会自动生成包含 boundary 的请求头。',
		'自定义尺寸的 width 和 height 都必须能被 16 整除，否则接口返回 400 invalid_request_error。',
        '使用 mask 时，遮罩尺寸应与原图一致；具体格式限制以当前图片模型为准。',
        '快捷规格映射：1K=1024x1024、2K=2048x2048、4K=3840x2160；横版和竖版可使用带 landscape / portrait 的快捷值。',
        '自定义目标若不符合上游画布规则，会先映射到最接近的合法画布，生成后再居中裁剪与缩放为精确目标尺寸。',
		'超过 2560x1440 总像素的 GPT Image 2 输出目前属于上游实验能力；服务端仍执行统一的 5 分钟总时限。',
      ],
    },
    {
      id: 'guide-image-variations',
      method: 'POST',
      path: '/v1/images/variations',
      title: '生成图片变体',
      description: '基于上传图片生成视觉上相近的新版本，不需要额外提示词。',
      contentType: 'multipart/form-data',
      parameters: [
        { name: 'image', required: true, description: '正方形 PNG 图片，文件必须小于 4 MB。' },
        { name: 'model', required: false, description: '该接口仅支持 dall-e-2。' },
        { name: 'n', required: false, description: '要生成的变体数量，范围取决于上游实现。' },
        { name: 'size', required: false, description: '支持 256x256、512x512 或 1024x1024。' },
        { name: 'response_format', required: false, description: '上游兼容参数；Relay 最终统一返回 PNG Base64，并在启用 COS 时附带 url。' },
      ],
      requestBodyNote: '此接口需要上传图片，使用 multipart/form-data，不能改成 JSON 请求体；完整表单参数已包含在下方 curl 示例中。',
      curlExample: `curl "${baseURL}/images/variations" \\
  -H "Authorization: Bearer $RELAY_API_KEY" \\
  -F "model=dall-e-2" \\
  -F "image=@./input-square.png" \\
  -F "n=1" \\
  -F "size=1024x1024"`,
      response: [
        '结果位于 data 数组；Relay 统一返回 PNG Base64，启用 COS 时同时提供 data[].url。',
      ],
      notes: [
        '这是 DALL·E 2 专用能力，GPT Image 模型不能调用此路径。',
        '如果管理员配置的渠道没有开放 dall-e-2，请改用 /v1/images/edits。',
      ],
    },
  ]
  const livePaths = new Set<string>(supportedEndpoints.map((endpoint) => endpoint.path))
  return guides.filter((guide) => livePaths.has(guide.path))
}

function CodeBlock({ children, copyLabel = '复制示例' }: { children: string; copyLabel?: string }) {
  return (
    <div className="code-block">
      <button type="button" title={copyLabel} aria-label={copyLabel} onClick={() => navigator.clipboard.writeText(children)}><Copy size={15} /></button>
      <pre><code>{children}</code></pre>
    </div>
  )
}

function ImageSizePresetCatalog() {
  return (
    <details className="image-size-catalog">
      <summary>查看全部 45 个 1K / 2K / 4K 常用尺寸</summary>
      <div className="image-size-groups">
        {imageTargetPresetGroups.map((group) => (
          <section key={group.name}>
            <h4>{group.label}</h4>
            <div className="api-parameter-table-wrap">
              <table className="image-size-table">
                <thead><tr><th>尺寸</th><th>适合场景</th></tr></thead>
                <tbody>{group.sizes.map((size) => <tr key={size.value}><td><code>{size.value}</code></td><td>{size.scene}</td></tr>)}</tbody>
              </table>
            </div>
          </section>
        ))}
      </div>
      <p>除以上常用尺寸外，还可以传入其他合法的 <code>WIDTHxHEIGHT</code>；width 和 height 都必须是 16 的倍数。</p>
    </details>
  )
}

function EndpointGuideCard({ guide }: { guide: EndpointGuide }) {
  return (
    <details className="api-guide" id={guide.id} open>
      <summary>
        <span className={`http-method method-${guide.method.toLowerCase()}`}>{guide.method}</span>
        <code>{guide.path}</code>
        <strong>{guide.title}</strong>
      </summary>
      <div className="api-guide-body">
        <p>{guide.description}</p>
        <div className="request-format"><span>请求格式</span><code>{guide.contentType}</code></div>
        <h3>常用参数</h3>
        <div className="api-parameter-table-wrap">
          <table className="api-parameter-table">
            <thead><tr><th>参数</th><th>是否必填</th><th>说明</th></tr></thead>
            <tbody>
              {guide.parameters.map((parameter) => (
                <tr key={parameter.name}>
                  <td><code>{parameter.name}</code></td>
                  <td><span className={parameter.required ? 'parameter-required' : 'parameter-optional'}>{parameter.required ? '必填' : '可选'}</span></td>
                  <td>{parameter.description}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {guide.imageSizePresets ? <ImageSizePresetCatalog /> : null}
        <h3>curl 请求示例</h3>
        <CodeBlock copyLabel="复制 curl">{guide.curlExample}</CodeBlock>
        <h3>JSON 请求参数</h3>
        {guide.jsonExample
          ? <CodeBlock copyLabel="复制 JSON">{guide.jsonExample}</CodeBlock>
          : <p className="request-body-note">{guide.requestBodyNote}</p>}
        <div className="api-guide-columns">
          <div><h3>如何读取响应</h3><ul>{guide.response.map((item) => <li key={item}>{item}</li>)}</ul></div>
          <div><h3>使用注意</h3><ul>{guide.notes.map((item) => <li key={item}>{item}</li>)}</ul></div>
        </div>
      </div>
    </details>
  )
}

function CCSwitchImportPanel({ baseURL }: { baseURL: string }) {
  const [selectedKeyID, setSelectedKeyID] = useState('')
  const [selectedModel, setSelectedModel] = useState('')
  const [feedback, setFeedback] = useState<ImportFeedback | null>(null)
  const keysQuery = useQuery({
    queryKey: ['keys'],
    queryFn: () => apiFetch<{ items: APIKey[] }>('/api/keys'),
  })
  const modelsQuery = useQuery({
    queryKey: ['available-models'],
    queryFn: () => apiFetch<{ items: string[] }>('/api/models'),
  })

  const activeKeys = (keysQuery.data?.items ?? []).filter((key) => key.status === 'active' && key.secret_available)
  const effectiveKeyID = activeKeys.some((key) => key.id === selectedKeyID) ? selectedKeyID : (activeKeys[0]?.id ?? '')
  const models = modelsQuery.data?.items ?? []
  const defaultModel = models.includes('gpt-5.6-sol') ? 'gpt-5.6-sol' : (models[0] ?? 'gpt-5.6-sol')
  const effectiveModel = models.includes(selectedModel) ? selectedModel : defaultModel

  const prepareImport = useMutation({
    mutationFn: async (action: CCSwitchAction) => {
      if (!effectiveKeyID) {
        throw new Error('当前没有可用于导入的 API Key，请先创建或恢复一个密钥')
      }
      if (!effectiveModel) {
        throw new Error('当前没有可用模型，请联系管理员检查模型价格与渠道配置')
      }
      const result = await apiFetch<{ secret: string }>(`/api/keys/${effectiveKeyID}/reveal`, { method: 'POST' })
      const deepLink = buildCCSwitchDeepLink(baseURL, result.secret, effectiveModel)
      if (action === 'copy') {
        if (!navigator.clipboard) {
          throw new Error('当前浏览器不支持自动复制，请使用“打开 CCSwitch”按钮')
        }
        await navigator.clipboard.writeText(deepLink)
      } else {
        window.location.href = deepLink
      }
      return action
    },
    onMutate: () => setFeedback(null),
    onSuccess: (action) => {
      setFeedback({
        kind: 'success',
        message: action === 'copy'
          ? '导入链接已复制。链接包含完整 API Key，请立即粘贴到本机使用，不要转发给他人。'
          : '已请求打开 CCSwitch，请在弹出的导入窗口中检查配置并确认。',
      })
    },
    onError: (reason) => setFeedback({ kind: 'error', message: importErrorMessage(reason) }),
  })

  const loading = keysQuery.isPending || modelsQuery.isPending
  const unavailable = loading || !effectiveKeyID || prepareImport.isPending

  return (
    <section className="ccswitch-import-panel" aria-labelledby="ccswitch-import-title">
      <div className="ccswitch-import-heading">
        <span><Download size={20} /></span>
        <div>
          <h4 id="ccswitch-import-title">一键导入到 CCSwitch</h4>
          <p>选择本站密钥和默认模型，浏览器会直接唤起本机 CCSwitch；导入后不会自动切换供应商。</p>
        </div>
      </div>
      <div className="ccswitch-import-grid">
        <label>
          <span>API Key</span>
          <select value={effectiveKeyID} onChange={(event) => setSelectedKeyID(event.target.value)} disabled={loading || prepareImport.isPending}>
            {activeKeys.length === 0 ? <option value="">暂无可用密钥</option> : null}
            {activeKeys.map((key) => (
              <option value={key.id} key={key.id}>{key.name} · {key.prefix}••••{key.suffix}</option>
            ))}
          </select>
        </label>
        <label>
          <span>默认模型</span>
          <select value={effectiveModel} onChange={(event) => setSelectedModel(event.target.value)} disabled={loading || prepareImport.isPending}>
            {models.length === 0 ? <option value="gpt-5.6-sol">gpt-5.6-sol</option> : null}
            {models.map((model) => <option value={model} key={model}>{model}</option>)}
          </select>
        </label>
      </div>
      {keysQuery.isError ? <p className="ccswitch-import-feedback error">无法读取 API Key，请刷新页面或重新登录。</p> : null}
      {!keysQuery.isPending && !keysQuery.isError && activeKeys.length === 0 ? (
        <p className="ccswitch-import-empty">没有可导入的密钥。请先前往 <Link to="/console/keys">API 密钥</Link> 页面创建或检查密钥。</p>
      ) : null}
      {modelsQuery.isError ? <p className="ccswitch-import-feedback error">模型列表读取失败，将暂用 gpt-5.6-sol；导入后请根据实际开放模型调整。</p> : null}
      <div className="ccswitch-import-actions">
        <button className="button primary" type="button" disabled={unavailable} onClick={() => prepareImport.mutate('launch')}>
          {prepareImport.isPending ? <LoaderCircle className="spin" size={17} /> : <Download size={17} />}
          {prepareImport.isPending ? '正在准备配置' : '打开 CCSwitch 并导入'}
        </button>
        <button className="button secondary" type="button" disabled={unavailable} onClick={() => prepareImport.mutate('copy')}>
          <Link2 size={17} />复制导入链接
        </button>
      </div>
      {feedback ? (
        <p className={`ccswitch-import-feedback ${feedback.kind}`} role="status">
          {feedback.kind === 'success' ? <CheckCircle2 size={16} /> : null}{feedback.message}
        </p>
      ) : null}
      <div className="ccswitch-security-note"><ShieldCheck size={17} /><span>完整密钥仅在点击按钮时临时读取并由浏览器组装导入链接，不会提交给第三方。复制的链接含完整密钥，用完后请及时清空剪贴板。</span></div>
    </section>
  )
}

function ClientGuideCard({ guide, baseURL }: { guide: ClientGuide; baseURL: string }) {
  const Icon = guide.icon

  return (
    <section className="client-guide-card" id={guide.id}>
      <header>
        <span className="client-guide-icon"><Icon size={21} /></span>
        <div><h3>{guide.title}</h3><p>{guide.description}</p></div>
      </header>
      <div className="client-guide-body">
        <h4>配置步骤</h4>
        <ol className="client-guide-steps">
          {guide.steps.map((step) => <li key={step}>{step}</li>)}
        </ol>
        {guide.id === 'client-ccswitch' ? <CCSwitchImportPanel baseURL={baseURL} /> : null}
        {guide.settings ? (
          <>
            <h4>字段填写</h4>
            <div className="client-settings-table-wrap">
              <table className="client-settings-table">
                <thead><tr><th>CCSwitch 字段</th><th>填写内容</th><th>说明</th></tr></thead>
                <tbody>
                  {guide.settings.map((setting) => (
                    <tr key={setting.label}>
                      <td>{setting.label}</td>
                      <td><code>{setting.value}</code></td>
                      <td>{setting.description || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        ) : null}
        {guide.codeBlocks?.map((block) => (
          <div className="client-code-example" key={block.title}>
            <h4>{block.title}</h4>
            <CodeBlock copyLabel={block.copyLabel}>{block.content}</CodeBlock>
          </div>
        ))}
        <div className="client-guide-notes">
          <strong>检查要点</strong>
          <ul>{guide.notes.map((note) => <li key={note}>{note}</li>)}</ul>
        </div>
      </div>
    </section>
  )
}

export function DocsPage() {
  const baseURL = publicAPIBaseURL
  const endpointGuides = buildEndpointGuides(baseURL)
  const clientGuides = buildClientGuides(baseURL)

  return (
    <div className="page docs-page">
      <header className="page-heading"><span className="eyebrow">快速开始</span><h1>接入文档</h1><p>支持当前已开放的 OpenAI 与 Anthropic 兼容接口，只需替换 Base URL 和 Relay API Key。</p></header>
      <div className="docs-layout">
        <article className="docs-content">
          <section id="base-url">
            <h2>1. 接入前准备</h2>
            <p>注册完成后，系统会自动生成默认密钥。请在“API 密钥”页面查看和复制，并且只在服务端保存和使用。</p>
            <div className="endpoint-card"><span>Base URL</span><code>{baseURL}</code></div>
            <div className="auth-rules">
              <div><strong>统一鉴权</strong><code>Authorization: Bearer $RELAY_API_KEY</code><span>Messages 原生客户端也可使用 <code>x-api-key: $RELAY_API_KEY</code></span></div>
              <div><strong>模型选择</strong><span>先查询 <code>GET /v1/models</code>，再使用返回的模型 ID</span></div>
							<div><strong>额度扣减</strong><span>文本按实际 Token 用量计费；GPT Image 2 优先按实际图片 Token，缺少 usage 时按官方画布公式估算，最后乘管理员配置的模型倍率</span></div>
            </div>
          </section>
          <section id="endpoints">
            <h2>2. 支持的接口</h2>
            <p>当前反代支持以下固定路径，未列出的接口暂不保证可用。点击下方路径可跳转到详细说明。</p>
            <div className="supported-endpoints">
              {supportedEndpoints.map((endpoint, index) => (
                <a key={endpoint.path} href={`#${endpointGuides[index].id}`}>
                  <span className={`http-method method-${endpoint.method.toLowerCase()}`}>{endpoint.method}</span>
                  <code>{endpoint.path}</code>
                  <span>{endpoint.description}</span>
                </a>
              ))}
            </div>
          </section>
          <section id="client-config">
            <h2>3. 客户端配置</h2>
            <p>需要接入 Codex 时，可以直接配置 Codex，也可以通过 CCSwitch 管理多个供应商。两种方式选择一种即可，不要同时让两套配置互相覆盖。</p>
            <div className="client-guides">
              {clientGuides.map((guide) => <ClientGuideCard key={guide.id} guide={guide} baseURL={baseURL} />)}
            </div>
          </section>
          <section id="endpoint-guides">
            <h2>4. 接口详细说明</h2>
            <p>以下示例都使用环境变量 <code>RELAY_API_KEY</code> 保存本站 API Key。尖括号中的模型 ID 需要替换为模型列表中实际可用的值。</p>
            <div className="api-guides">
              {endpointGuides.map((guide) => <EndpointGuideCard key={guide.path} guide={guide} />)}
            </div>
          </section>
          <section id="errors">
            <h2>5. 常见错误</h2>
            <div className="definition-list">
              <div><code>400</code><span>请求体、参数或上传文件不符合接口要求</span></div>
              <div><code>401</code><span>本站 API Key 无效、已吊销或未正确携带 Bearer 前缀</span></div>
              <div><code>402</code><span>账户额度不足，无法继续调用</span></div>
              <div><code>409</code><span>一次性图片 Key 正在使用或上次结果待人工核对</span></div>
              <div><code>429</code><span>超过密钥 RPM 限制，请降低请求频率后重试</span></div>
              <div><code>502</code><span>上游渠道返回异常或兼容接口响应无效</span></div>
							<div><code>503</code><span>没有匹配该模型的可用上游渠道，或模型价格尚未配置</span></div>
            </div>
          </section>
        </article>
        <aside className="docs-aside">
          <div className="docs-nav">
            <TerminalSquare size={20} />
            <strong>文档目录</strong>
            <a href="#base-url">接入前准备</a>
            <a href="#endpoints">支持的接口</a>
            <a href="#client-config">客户端配置</a>
            {clientGuides.map((guide) => <a key={guide.id} href={`#${guide.id}`}>{guide.title}</a>)}
            <a href="#endpoint-guides">{endpointGuides.length} 个接口详细示例</a>
            {endpointGuides.map((guide) => <a key={guide.path} href={`#${guide.id}`}>{guide.path}</a>)}
            <a href="#errors">常见错误</a>
          </div>
          <a className="official-doc-link" href="https://developers.openai.com/codex/config-reference" target="_blank" rel="noreferrer">Codex 官方配置参考 <ExternalLink size={14} /></a>
          <a className="official-doc-link" href="https://ccswitch.co/docs/providers-add.html" target="_blank" rel="noreferrer">CCSwitch 配置参考 <ExternalLink size={14} /></a>
        </aside>
      </div>
    </div>
  )
}
