# Relay 接入 GPT Image 2.5

## 选择版本

- 仅升级原有中转站，使用文件名含 relay-only 的包。该版本基于原中转站，跳过 AI 超市的 036–038 迁移。不要用它替换已经运行 AI 超市的服务。
- 已运行 AI 超市第四阶段，使用 marketplace 版，保留商城和订单功能。两版使用同一个 039 迁移。升级到 AI 超市时仍会补齐缺少的迁移。
- 图片接口只需要更新后端。前端包更新接入文档、价格展示和首页更新日志，请与后端版本配套使用。

## 上线步骤

1. 备份 PostgreSQL 和当前程序，保留原环境变量及密钥。解压后用 sha256sum -c SHA256SUMS 校验，替换 relay-opencloudos-amd64 并重启服务。
2. 启动时自动执行内嵌迁移 039_gpt_image_2_5_prices.sql，按正方形、竖版、横版和 low、medium、high 补齐 9 个独立价格。已自定义或手动停用的同规格记录保持原样。
3. 在「OpenAI 渠道」确认至少一个启用渠道支持 gpt-image-2.5。若设置了模型白名单，请在对应渠道、公司、成员和 API Key 的适用范围内放行。Relay 不会替你修改权限。
4. 用普通 API Key 检查 GET /v1/models，再向 POST /v1/images/generations 或 POST /v1/images/edits 显式传入 gpt-image-2.5。Relay 将这个名称原样发送给 CLIProxyAPI，上游需识别该短名。模型列表仅证明价格和调用权限已配置。
5. AI 超市测试订单可在确认上游可用后，从「订单与需求」继续制作失败部分。不要重复下单或重复核款。

## 价格说明

直接调用 Images API 时，初始基准价为每百万 Token 文本输入 $5、参考图片输入 $8、图片输出 $30。参考图片输入基准价固定，整体应用相应倍率。直接图片接口不使用缓存折扣。默认按参考规格的单张回退价预留，收到有效用量后按实结算。编辑输入无法拆分、数据不一致或缺少输出用量时按回退价结算，记录为 image_token_estimate。回退价以各规格图片输出成本估算，可在模型价格页调整，自定义尺寸按方向匹配。

未指定模型和现有一次性图片 Key 的默认行为不变。此版本不切换 Responses 图片工具或现有商品的模型。

参考 https://developers.openai.com/api/docs/guides/image-generation#cost-and-latency
