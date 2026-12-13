# Relay — OpenAI API 中转站 MVP

Relay 是面向受邀用户的公有多用户 OpenAI API 中转服务。平台持有一枚 OpenAI 官方或第三方兼容渠道的 API Key，用户使用独立的 Relay 虚拟密钥调用兼容接口；管理员通过人工账本分配美元额度。

## 当前范围

- 邀请码注册、邮箱密码登录、管理员/用户角色
- 注册后自动生成虚拟 API Key（加密保存、可按需查看）、单密钥 RPM 限流、吊销
- 多个 OpenAI 官方或第三方兼容渠道的 Base URL、密钥加密保存、模型范围、优先级和健康检查
- `GET /v1/models`
- `POST /v1/chat/completions`（含 SSE 流式响应）
- `POST /v1/responses`（含 SSE 流式响应）
- `POST /v1/responses/compact`
- `POST /v1/messages`
- `POST /v1/images/generations`
- `POST /v1/images/edits`
- `POST /v1/images/variations`
- 版本化模型基准价格与计费倍率、额度预占；文本按 Token usage 结算，GPT Image 2 优先按实际图片 Token、缺少 usage 时按官方画布公式估算
- Responses 图片工具会在转发前移除上游不兼容的顶层 `max_tool_calls`；生成结果启用 COS 后在图片项的 `url` 字段返回 HTTPS CDN URL，同时保留官方兼容的 Base64 `result`，图片接口的 `size` 元数据与实际输出尺寸保持一致
- 闲鱼一次性图片 Key：创建时选择数量、分辨率、质量、输出格式并冻结总价，成功交付后失效
- 独立电商做图工作台：上传商品原图，按白底主图、场景种草、卖点海报等中文模板调用图片编辑接口，结果自动上传腾讯云 COS
- 公共在线生图页 `/generate`：客户输入购买的 Key 和描述后直接预览、下载图片，无需注册或登录
- 人工充值/扣减、不可变账本、敏感管理操作审计
- 用户控制台、管理员控制台、用量明细和接入文档
- 公司工作台：公司独立钱包、员工累计限额、公司邀请、模型权限、密码重置、禁用、公司用量/账本/操作记录；现有个人用户不迁移

## 公司账号使用流程（2026-09-07）

1. 平台超级管理员进入“公司管理”，创建公司、新的公司管理员账号及初始公司额度。邮箱必须尚未注册，不能接管现有个人账号。
2. 公司管理员首次登录必须修改初始密码，然后进入“公司工作台”。
3. 在“公司邀请”创建邀请码，员工通过注册链接自行设置密码加入。新员工初始累计消费上限为 0，管理员设置上限后才能调用。
4. 员工用自己的自动生成 Key 调用原有 API 地址。费用扣公司共享余额，同时计入该员工消费；可用额度为公司可用余额与员工剩余限额的较小值。
5. 公司管理员管理本公司员工的限额、备注、模型范围、禁用、密码重置、Key 吊销；只能查看本公司用量、调用元数据和账本。不能读取员工 Key 明文、提示词/响应正文，不能处理待核对或自行给公司充值。
6. 平台负责公司充值、专属倍率、全公司禁用、更换管理员和核对。公司详情可查看成员及统计；在员工行点击“设为管理员”更换负责人，原管理员回到员工角色。

员工限额是**累计消费上限**，不是独立钱包或每月自动重置的配额；增加限额不会给公司创造余额。初始公司管理员的上限等于公司初始额度；后续充值只增加公司余额，管理员可自行调整自己的消费上限。所有员工限额的总和可以超过公司余额，真正扣费时仍同时检查公司余额与员工上限。

公司禁用或员工禁用后仍可登录查看个人历史，但所有旧 Key 的新 API 调用均被拒绝；在途请求仍正常结算或退款。缺少用量、结算结果不确定时继续冻结预留额，由平台核对。更换管理员、禁用、密码重置都在服务端校验，不依赖前端隐藏按钮。

部署时前后端需要一起更新。新后端启动自动执行 `026_organizations.sql` 增量迁移，既有个人用户的 ID、Key、余额和价格不迁移。生产升级前应备份数据库并安排维护窗口（新增外键/索引会短时锁表）。旧版后端不认识公司账本，创建公司并产生请求后不可直接回滚旧二进制；回滚需要停流量、处理在途请求，并恢复与旧版本一致的数据备份。

新公司表启用了行级权限；公司查询使用显式所属公司条件。生产数据库运行账号应为非超级用户且没有 `BYPASSRLS`，迁移与运行账号宜分离。超级数据库用户会绕过行级权限，不能将其作为第二层隔离保障。当前版本未加入 SSO、部门层级、月度自动配额、公司自动支付和公司总 RPM/并发配额（仍使用平台并发保护和单 Key 限流）。

MVP 不包含在线支付、多上游路由、自动换汇、套餐、分销或公开注册。

## 架构

```mermaid
flowchart LR
  U["用户应用"] -->|"rly_live_..."| G["Go 模块化单体"]
  C["React 控制台"] --> G
  G -->|"用户、价格、账本、审计"| P[("PostgreSQL")]
  G -->|"分布式 RPM 限流"| R[("Redis")]
  G -->|"平台加密保存的渠道 Key"| O["OpenAI 官方或第三方兼容 API"]
```

生产构建由同一个 Go 进程提供 API 和 React 静态资源，Nginx 再按域名隔离网站与推理入口。浏览器管理接口保持同源，不需要开放跨域；用户应用只访问独立的 API 域名。金额统一使用 `microusd` 整数存储（1 USD = 1,000,000 microusd），计费倍率使用百万分之一整数存储，避免浮点误差。

## 本地一键启动

需要 Docker Desktop：

```bash
docker compose up --build
```

打开 `http://localhost:12568`，本地预览管理员为：

- 邮箱：`admin@example.com`
- 密码：`RelayLocal!2026`
- 预置邀请码：`relay-preview`

这些值和 Compose 中的固定密钥只适用于本机开发，不能用于公网部署。数据保存在 Docker volume；再次启动不会重建管理员或重复消费邀请码。

公开访问流程为：首页 `/` → 在线生图 `/generate`，或邀请注册 `/register` / 登录 `/login` → 控制台 `/console`。普通用户不会看到管理员菜单。

首次登录后按顺序操作：

1. 在“OpenAI 渠道”添加一个或多个官方、第三方兼容供应商，配置 Base URL、渠道 API Key、模型范围和优先级。
2. 根据 [OpenAI 官方价格页](https://developers.openai.com/api/docs/pricing) 在“模型价格”新增允许使用的精确模型名、基准价格和计费倍率；文本模型填写 Token 价格，GPT Image 2 填写文本输入、缓存文本输入、图片输出 Token 价格和兼容回退单张价，`0.5` 表示按基准价格的 5 折计费。
3. 创建邀请码并交给受邀用户注册。
4. 在“用户与邀请”给用户人工增加美元额度。
5. 用户注册后直接查看自动生成的 Relay API Key，并按控制台“接入文档”调用。

## 本地开发

后端需要 Go 1.25.13 或更高补丁版本、PostgreSQL 和 Redis。复制 `.env.example` 的变量到你的进程环境后运行：

```bash
go run ./cmd/server
```

前端需要 Node.js 24 和 pnpm：

```bash
cd web
pnpm install
pnpm dev
```

Vite 会把 `/config.js`、`/api`、`/v1` 和 `/healthz` 代理到 `localhost:12568`。

## yshxk.com 生产域名

| 用途 | 地址 |
| --- | --- |
| Relay 网站、在线生图、注册和控制台 | `https://ai.yshxk.com` |
| OpenAI 兼容 API Base URL | `https://api.xiaosaturn.com/v1` |
| 后续独立状态页 | `https://status.yshxk.com` |

生产环境设置：

```dotenv
APP_ENV=production
HTTP_ADDR=127.0.0.1:12568
MAX_REQUEST_BODY_MIB=512
IMAGE_REQUEST_TIMEOUT=5m
# 仅用于请求前额度预留，不会改写发往上游的 max_output_tokens。
RESERVATION_OUTPUT_TOKEN_CAP=16384
COOKIE_SECURE=true
ALLOW_LOOPBACK_UPSTREAM=false
# 跨机器内网/专用上游按需填写明确的 CIDR，例如 10.7.4.3/32,11.7.4.3/32；留空则禁止内网地址
ALLOW_PRIVATE_UPSTREAM_CIDRS=
PUBLIC_API_BASE_URL=https://api.xiaosaturn.com/v1
TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128
TENCENTCLOUD_SECRET_ID=your-secret-id
TENCENTCLOUD_SECRET_KEY=your-secret-key
COS_REGION=ap-nanjing
COS_BUCKET=xiaosaturn-1254446013
COS_PUBLIC_BASE_URL=https://image.xiaosaturn.com
COS_OBJECT_KEY_TEMPLATE=Yunyi-Huang/{Y}{M}{D}/{H}{m}{s}/{rand}
```

`PUBLIC_API_BASE_URL` 由后端通过 `/config.js` 在运行时提供给前端，因此更换 API 域名不需要重新构建前端。生产模式会强制它使用 HTTPS 且以 `/v1` 结尾。

`MAX_REQUEST_BODY_MIB` 控制文本、Responses、Messages 等 JSON 接口的请求体上限，默认 512 MiB，可设置为 1–1024。包含长会话、图片或 Base64 输入的 Codex、HyperFrames 请求可能超过 128 MiB；提高该值时应同步检查 Nginx 的 `client_max_body_size`，并为每个并发大请求预留至少相当于请求体大小的可用内存。

`IMAGE_REQUEST_TIMEOUT=5m` 控制图片生成、编辑和变体接口的整个处理时限，包括上游生成、后端尺寸处理和 COS 上传。允许范围为 `30s`–`30m`。浏览器和 Nginx 应比该值多保留约 10–15 秒，以便接收后端返回的结构化超时错误。

`RESERVATION_OUTPUT_TOKEN_CAP=16384` 只控制请求开始前用于冻结额度的最大输出 Token 数，不会改写客户端实际发送给上游的 `max_output_tokens`。请求完成后仍按上游返回的真实用量结算；如果实际用量超过预留，系统会补扣差额，余额不足时转入待核对。取值范围为 `1024`–`128000`，默认 `16384`，可按模型单价和用户余额调整。

生产环境必须配置腾讯云 COS。后端会在图片完成尺寸和格式处理后上传对象，并把 `/v1/images/generations`、`/v1/images/edits` 和 `/v1/images/variations` 的图片改为 `data[].url` 返回。`COS_OBJECT_KEY_TEMPLATE` 必须包含 `{rand}`；未写扩展名时后端会按真实图片格式自动补齐。COS/CDN 还需允许网站域名跨域执行 `GET`、`HEAD`，否则图片可以预览，但浏览器下载和图文工作室画布导出会受限。

Nginx 示例位于 `deploy/nginx/relay.conf.example`：

- `ai.yshxk.com` 提供首页、在线生图、账户、控制台、文档和 `/api/*`，明确拒绝 `/v1/*`。
- `api.xiaosaturn.com` 只提供 `/v1/*` 和健康检查，其他路径返回 `404`。
- `/v1/*` 关闭代理缓冲和缓存，以支持 SSE 流式响应。
- `/api/public/images/generations` 是在线生图页的同源入口，关闭代理缓冲并使用 650 秒读取超时。
- 应用只监听回环地址；Nginx 通过受信的 `X-Real-IP` 传递用户地址，避免登录限流把所有用户当成同一个 IP。

Cloudflare DNS 添加两条记录，现有根域名保持不变：

| 类型 | 名称 | 目标 | 代理状态 |
| --- | --- | --- | --- |
| `A` | `ai` | Relay 服务器公网 IP | 已代理 |
| `A` | `ai-api` | Relay 服务器公网 IP | 已代理 |

Cloudflare 使用 `Full (strict)` TLS，并为 `ai.yshxk.com` 与 `api.xiaosaturn.com` 配置“绕过缓存”规则。源站防火墙应只允许 Cloudflare 地址访问 80/443，或启用 Authenticated Origin Pulls，防止外部伪造 `CF-Connecting-IP`。证书启用后再加载 Nginx 示例中的 HSTS 配置。

如果不使用 Cloudflare 代理，可以直接部署到 OpenCloudOS，而且不需要 Docker：
React 前端构建成静态文件后由 Nginx 提供，Go 后端作为 systemd 服务只监听
`127.0.0.1:12568`。Nginx 将网站的 `/api/*` 和独立 API 域名的 `/v1/*`
转发到后端，并使用 Let's Encrypt 证书。所需的环境变量、systemd、初次 HTTP
和正式 TLS 配置位于 [`deploy/opencloudos`](deploy/opencloudos/README.md)。

## 验证

```bash
go test ./...
cd web
pnpm run typecheck
pnpm run lint
pnpm run build
```

## 生产配置检查单

- 将 `APP_ENV` 设为 `production`，使用 TLS，并将 `COOKIE_SECURE` 设为 `true`。
- 设置 `PUBLIC_API_BASE_URL=https://api.xiaosaturn.com/v1`；生产环境缺失或不是 HTTPS 时服务会拒绝启动。
- 分别生成至少 32 字符的 `APP_KEY_HASH_SECRET`、`SESSION_HASH_SECRET`；不可复用。
- 使用密码学安全随机数生成 32 字节的 `APP_ENCRYPTION_KEY`，以 64 位十六进制传入；妥善备份，否则已保存的 OpenAI Key 无法解密。
- 使用托管 PostgreSQL/Redis、私网连接、加密备份和最小权限账户。
- 移除所有 `BOOTSTRAP_*` 变量；管理员建立后不要继续把引导密码留在运行环境。
- 反向代理限制请求体、启用 HTTPS/HSTS，并保留应用生成的 `X-Relay-Request-Id` 以便排障。
- 定期处理 `reconcile` 请求。它表示客户端中断、上游响应无效或结算结果不确定；GPT Image 2 缺少 `usage` 时会按官方画布公式估算，不会仅因缺少计费用量进入待核对。
- 管理员在「用量明细」筛选「待核对」，点击「核对」查看关联日志和核对记录。普通 API 请求支持「保留待核对」写备注、「确认失败并退款」退回全部预留额度，或「确认成功并结算」填写已核实的最终文本/图片费用（USD，已含用户倍率）和可核实的 Token 用量。未知用量不会反推；余额不足时拒绝补扣并保持原状态。余额、流水和审计在同一事务中提交，已处理请求不能再次结算。一次性图片 Key 仍在「图片售卖 Key」使用专用核对操作。
- 批量核对：在「用量明细」勾选本页待核对请求，点击「批量核对」。支持统一原因的备注、退款及逐笔填写最终费用的结算，每批最多 100 条。查询或翻页会清空勾选；只提交确认时选中的请求 ID，不会自动纳入后来新增的请求。成功与未成功项逐条展示，可仅重新预览未成功项；遇到网络中断或结果未确认，应先打开详情核查审计记录，再决定是否提交。
- 按用户核对：在「用户与邀请」点击该用户的「核对请求」，或在用量明细选择用户并查询后点击「按所选用户核对」。该入口针对该用户全部普通待核对请求（不受用量页面时间、模型等筛选限制），先预览最早的 100 条，再勾选确认；一次性图片 Key 自动排除。完成退款/结算后可继续查看该用户剩余待核对。仅保存备注不会移出待核对，若超过 100 条可在用量列表通过分页继续选择。
- 批量操作仍逐请求提交独立事务，不会长时间锁住整批钱包；重叠批次不会重复退款或结算。每笔审计包含统一 `batch_id`、操作人、原因和金额变化。管理员接口 `POST /api/admin/usage/review-batch` 用于预览，`POST /api/admin/usage/resolve-batch` 用于处理，两者均要求管理员登录及 CSRF 校验。批量结算保持已有 Token 用量，不反推未知 Token；补录用量可使用单条核对。
- 渠道 Key 和 Base URL 只允许通过管理端写入；公网 Base URL 必须使用 HTTPS，系统仍会拦截云元数据、保留地址和重定向目标。
- 内网上游默认禁止。若上游位于另一台内网或专用网络机器，请在后端配置 `ALLOW_PRIVATE_UPSTREAM_CIDRS` 为明确的 CIDR（可逗号分隔，例如 `10.7.4.3/32,11.7.4.3/32,12.7.4.3/32`），然后使用对应的 `http://地址:端口/v1`；11.x、12.x 等非 RFC1918 地址无法自动判断是否私有，请尽量使用 `/32`。系统仍拦截回环、云元数据、组播、文档保留和过宽网段。上游与 Relay 在同一主机时，使用 `ALLOW_LOOPBACK_UPSTREAM=true` 和 `http://127.0.0.1:端口/v1`。
- 同一模型可以配置多个 OpenAI 渠道。网关先匹配模型范围，再使用平滑加权轮询分配正常流量；例如两个渠道权重均为 `100` 时约各占一半，`70:30` 时约按七三分流，权重 `0` 只作备用。选中渠道发生连接失败、鉴权失败、接口不存在、限流或 5xx 等渠道级错误时，会立即按故障转移优先级尝试其他匹配渠道，并让故障渠道冷却 30 秒。已经收到上游响应或开始流式输出后不会再次切换，以避免重复生成和重复计费。最终实际使用的渠道会记录在请求明细中。

## 关键安全边界

- 密码使用 Argon2id；会话和虚拟 API Key 仅存 HMAC 摘要。
- 上游渠道 Key 与用户虚拟 API Key 均使用 AES-256-GCM 加密保存；虚拟密钥仅在所属用户主动查看时解密返回。
- 浏览器会话使用 HttpOnly、SameSite=Strict Cookie；修改操作额外要求双提交 CSRF Token。
- 网关只转发受控请求头，不转发用户 Authorization；用户幂等键会加入租户隔离前缀。
- 计费先原子预占余额；文本请求的预占输出上限由 `RESERVATION_OUTPUT_TOKEN_CAP` 控制，但发往上游的 `max_output_tokens` 不会被改写，最终仍按 usage 的输入、缓存输入和输出 Token 价格结算；GPT Image 2 优先按上游实际文本输入与图片输出 Token 结算，缺少 usage 时按官方画布公式估算，再乘模型倍率并在数据库事务内完成；一次性图片 Key 在创建时按输出 Token 估算冻结规格与总价；失败且结果明确时退款，不确定状态进入人工核对。
- 当前 RPM 限流是固定窗口实现；适合 MVP，后续可升级为滑动窗口和并发数限制。

## OpenAI 兼容性说明

新项目建议优先使用 [Responses API](https://developers.openai.com/api/docs/guides/migrate-to-responses)；Chat Completions 继续用于兼容存量客户端。Relay 当前反代支持上述 8 个固定端点，不宣称完整覆盖所有 OpenAI API。上游模型能力和请求字段以 [OpenAI 模型文档](https://developers.openai.com/api/docs/models) 为准。
