CREATE SEQUENCE IF NOT EXISTS marketplace_version;
CREATE TABLE IF NOT EXISTS marketplace_products (
    id text PRIMARY KEY,
    version bigint NOT NULL DEFAULT nextval('marketplace_version'),
    listing jsonb NOT NULL,
    template text NOT NULL,
    published boolean NOT NULL,
    priority integer NOT NULL
);

CREATE TABLE IF NOT EXISTS marketplace_examples (
    id text PRIMARY KEY DEFAULT 'upload-' || gen_random_uuid()::text,
    mime text NOT NULL,
    content bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Keep a submission independent of later catalogue edits or removal.
CREATE TABLE IF NOT EXISTS marketplace_briefs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    submission_id uuid NOT NULL UNIQUE,
    source_digest text NOT NULL,
    contact text NOT NULL,
    listing jsonb NOT NULL,
    answers jsonb NOT NULL,
    prompt text NOT NULL,
    photo_bytes integer NOT NULL,
    handled boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS marketplace_briefs_time ON marketplace_briefs(created_at DESC, id);
CREATE TABLE IF NOT EXISTS marketplace_photos (
    brief_id uuid NOT NULL REFERENCES marketplace_briefs(id) ON DELETE CASCADE,
    position integer NOT NULL,
    mime text NOT NULL,
    content bytea NOT NULL,
    PRIMARY KEY(brief_id, position)
);

INSERT INTO marketplace_products (id, listing, template, published, priority) VALUES
('food-photo', '{"name":"餐饮菜品美化","industry":"food","delivery":"3 张菜品展示图","description":"为菜单和外卖店铺调整光线、构图和背景。用实拍图核对食材、分量和摆盘。","materials":["清晰的菜品实拍照片","菜品名称、希望保留的配料与餐具"],"keywords":"美食 面馆 餐厅 拍照 修图 菜单 饭店 烧烤","examples":["food-noodles","food-dim-sum","food-sushi"],"studio":"/commerce-studio","priceFen":490,"fields":[{"key":"dish","label":"菜品名称","type":"text","required":true},{"key":"details","label":"配料、分量与需保留的餐具","type":"textarea","required":true},{"key":"photos","label":"菜品实拍图","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
调整曝光和背景，保持真实分量与摆盘，分别设计近景、全景和斜俯视图。
菜品名称：{{dish}}
配料、分量与需保留的餐具：{{details}}
菜品实拍图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 10),
('product-photos', '{"name":"电商商品主图","industry":"retail","delivery":"1 张白底图 + 4 张场景图","description":"同一款商品从白底展示到场景陈列，适合网店上架。交付前核对包装、颜色与配件。","materials":["商品正面和侧面实拍图","商品名称、主要卖点与上架平台"],"keywords":"淘宝 拼多多 抖音 闲鱼 产品 主图 商品图 网店 上架 耳机","examples":["product-headphones","product-perfume","product-watch"],"studio":"/commerce-studio","priceFen":1990,"fields":[{"key":"title","label":"商品名称","type":"text","required":true},{"key":"platform","label":"上架平台","type":"text","required":true},{"key":"features","label":"主要卖点与规格","type":"textarea","required":true},{"key":"photos","label":"正面和侧面实拍图","type":"images","required":true,"limit":5},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
首图使用纯白底，另选四个不同使用场景，准确还原包装、比例和配件。
商品名称：{{title}}
上架平台：{{platform}}
主要卖点与规格：{{features}}
正面和侧面实拍图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 20),
('promotion', '{"name":"门店促销海报","industry":"store","delivery":"朋友圈、社群、店内展示各 1 张","description":"把优惠价、生效日期和购买条件排在显眼位置，线上发群和门店展示用同一套风格。","materials":["店名、商品实拍图","活动价格、起止日期和使用限制"],"keywords":"活动 满减 水果店 打折 海报宣传单 奶茶店 蛋糕店 优惠","examples":["food-dessert","ad-flower","ad-bakery"],"studio":"/content-studio","priceFen":990,"fields":[{"key":"shop","label":"门店名称","type":"text","required":true},{"key":"offer","label":"商品与活动价格","type":"text","required":true},{"key":"period","label":"活动起止日期","type":"text","required":true},{"key":"rules","label":"购买条件","type":"textarea","required":true},{"key":"photos","label":"商品照片","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
突出优惠、适用日期和使用限制，分别适配朋友圈、社群和门店展示。
门店名称：{{shop}}
商品与活动价格：{{offer}}
活动起止日期：{{period}}
购买条件：{{rules}}
商品照片：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 30),
('moments', '{"name":"朋友圈上新图文","industry":"social","delivery":"3 张配图 + 3 条发布文案","description":"从新品亮相、细节展示到下单提醒，给顾客三个角度了解新品。","materials":["新品照片、名称与卖点","上新日期、价格和购买方式"],"keywords":"微信 社群 私域 奶茶 饮料 发布 发圈 饮品","examples":["food-fruit-soda","food-matcha","food-bread"],"studio":"/content-studio","priceFen":990,"fields":[{"key":"title","label":"新品名称","type":"text","required":true},{"key":"features","label":"新品卖点","type":"textarea","required":true},{"key":"date","label":"上新日期","type":"date","required":true},{"key":"order","label":"价格及购买方式","type":"text","required":true},{"key":"photos","label":"新品照片","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
依次围绕新品亮相、细节展示、购买提醒搭配短文案和图片，语气自然。
新品名称：{{title}}
新品卖点：{{features}}
上新日期：{{date}}
价格及购买方式：{{order}}
新品照片：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 40),
('takeaway', '{"name":"外卖商品主图","industry":"food","delivery":"5 张外卖菜单图","description":"统一五款餐品的视角、背景和留白，方便顾客在点单列表里看清每份餐品。","materials":["每款菜品的真实照片，最多五款","上架平台、规格与套餐明细"],"keywords":"外卖主图 外卖图 美团 饿了么 点餐 快餐 面馆 菜单 餐厅","examples":["food-bento","food-hotpot","food-pastry"],"studio":"/commerce-studio","priceFen":990,"fields":[{"key":"platform","label":"外卖平台","type":"text","required":true},{"key":"items","label":"按图片顺序填写餐品、规格与套餐明细","type":"textarea","required":true},{"key":"photos","label":"餐品实拍图","type":"images","required":true,"limit":5},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
按实拍图逐款设计，统一视角与背景，在缩略图中清楚展示餐品。缺少款式时先确认。
外卖平台：{{platform}}
按图片顺序填写餐品、规格与套餐明细：{{items}}
餐品实拍图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 50),
('lifestyle', '{"name":"小红书种草套图","industry":"social","delivery":"1 张封面 + 3 张内页 + 1 篇文案","description":"将商品特点整理成竖版笔记，围绕使用场景、材质和细节展开，附可编辑的发布文案。","materials":["产品照片与真实参数","目标读者、发布主题和语气偏好"],"keywords":"小红书 笔记 种草 自媒体 营销 图文 护肤","examples":["product-skincare","product-jewelry","product-candle"],"studio":"/content-studio","priceFen":1990,"fields":[{"key":"theme","label":"笔记主题","type":"text","required":true},{"key":"audience","label":"目标读者","type":"text","required":true},{"key":"features","label":"商品参数与真实卖点","type":"textarea","required":true},{"key":"photos","label":"产品照片","type":"images","required":true,"limit":4},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
设计竖版封面、三页内容和配文，区分使用场景、材质和细节，不虚构亲身体验。
笔记主题：{{theme}}
目标读者：{{audience}}
商品参数与真实卖点：{{features}}
产品照片：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 60),
('opening', '{"name":"新店开业海报","industry":"store","delivery":"横版、方版、竖版各 1 张","description":"让顾客看清开业日期、门店地址和到店福利，适合橱窗展示或转发给附近的顾客。","materials":["门店名称、地址与开业日期","主打商品或店面照片、开业活动规则"],"keywords":"开张 理发店 花店 门店开业 面馆 奶茶店 新店 宣传","examples":["ad-flower","ad-bookstore","ad-fitness"],"studio":"/content-studio","priceFen":990,"fields":[{"key":"shop","label":"店名","type":"text","required":true},{"key":"address","label":"门店地址","type":"text","required":true},{"key":"date","label":"开业日期","type":"date","required":true},{"key":"offer","label":"开业福利及规则","type":"textarea","required":true},{"key":"photos","label":"门店或商品照片","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
横、方、竖三个版式统一视觉，重点展示开业时间、地址和到店福利。
店名：{{shop}}
门店地址：{{address}}
开业日期：{{date}}
开业福利及规则：{{offer}}
门店或商品照片：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 70),
('company-profile', '{"name":"公司介绍文案","industry":"business","delivery":"公司简介、业务介绍、微信短版各 1 份","description":"将企业现有资料整理成适用于官网、销售资料和微信洽谈的三种介绍。","materials":["公司名称、主营业务和客户类型","希望突出且可公开的优势与真实案例"],"keywords":"企业介绍 公司介绍 宣传 办公 概况 简介 写文案","examples":["space-office"],"priceFen":990,"fields":[{"key":"company","label":"公司名称","type":"text","required":true},{"key":"business","label":"主营业务与客户类型","type":"textarea","required":true},{"key":"facts","label":"可公开的优势与案例","type":"textarea","required":true},{"key":"style","label":"行文风格","type":"select","options":["简明专业","亲切自然","正式稳重"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
分别写官网简介、销售用业务介绍和微信沟通短文，不虚构业绩、客户或资质。
公司名称：{{company}}
主营业务与客户类型：{{business}}
可公开的优势与案例：{{facts}}
行文风格：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 80),
('menu-poster', '{"name":"餐饮新品海报","industry":"food","delivery":"1 张柜台立牌图 + 2 张宣传图","description":"用一款招牌新品制作柜台立牌和社交平台宣传图，突出产品名、价格和上市时间。","materials":["招牌菜品或饮品照片","新品名称、售价和上市日期"],"keywords":"面馆 招牌 咖啡 奶茶店 甜品 餐饮活动 烘焙","examples":["ad-bakery","ad-tea","poster-coffee"],"studio":"/content-studio","priceFen":990,"fields":[{"key":"title","label":"新品名称","type":"text","required":true},{"key":"price","label":"售价（元）","type":"number","required":true},{"key":"date","label":"上市日期","type":"date","required":true},{"key":"photos","label":"新品实拍图","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
设计柜台立牌和两张社交宣传图，突出名称、上市日期与售价。
新品名称：{{title}}
售价（元）：{{price}}
上市日期：{{date}}
新品实拍图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 90),
('white-background', '{"name":"商品白底图","industry":"retail","delivery":"1 张正方形白底主图","description":"从实拍图中提取商品主体，保留轮廓、材质与细节，统一纯白背景和边距。","materials":["一张清晰无遮挡的商品原图","平台要求的尺寸和主体占比"],"keywords":"白底图 抠图 商品图 淘宝 拼多多 去背景 鞋子","examples":["product-sneakers"],"studio":"/commerce-studio","priceFen":290,"fields":[{"key":"title","label":"商品名称","type":"text","required":true},{"key":"spec","label":"平台尺寸与主体占比","type":"text","required":true},{"key":"photos","label":"清晰的商品原图","type":"images","required":true,"limit":1},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
准确抠出主体，居中排在纯白正方形背景上，保留边缘、纹理与自然阴影。
商品名称：{{title}}
平台尺寸与主体占比：{{spec}}
清晰的商品原图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 100),
('recruitment', '{"name":"门店招聘海报","industry":"store","delivery":"1 张招聘海报 + 1 条招人文案","description":"把岗位、薪资范围、班次与联系方式整理成一张招聘图和一段便于转发的文字。","materials":["门店名称、地点与招聘岗位","工作时间、薪资范围与公开联系方式"],"keywords":"招聘 招人 店员 服务员 兼职 招工 招聘启事","examples":["portrait-office"],"studio":"/content-studio","priceFen":690,"fields":[{"key":"shop","label":"店名与工作地点","type":"text","required":true},{"key":"role","label":"招聘岗位","type":"text","required":true},{"key":"shifts","label":"工作时间与薪资范围","type":"textarea","required":true},{"key":"phone","label":"可在海报公开的联系方式","type":"text","required":true},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
整理招聘海报与转发文案，突出岗位、班次、薪资区间和公开联系方式。
店名与工作地点：{{shop}}
招聘岗位：{{role}}
工作时间与薪资范围：{{shifts}}
可在海报公开的联系方式：{{phone}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 110),
('product-scene', '{"name":"商品场景图","industry":"retail","delivery":"1 张商品场景展示图","description":"根据商品用途搭配光线、道具和背景，展示商品在居家、通勤等场景中的使用方式。","materials":["商品原图、规格与颜色","期望的使用场景和风格参考"],"keywords":"产品 场景图 商品图 背景 详情页 网店 电商","examples":["product-tea-set","product-coffee-bag","product-lipstick"],"studio":"/commerce-studio","priceFen":490,"fields":[{"key":"title","label":"商品名称","type":"text","required":true},{"key":"spec","label":"规格与颜色","type":"text","required":true},{"key":"scene","label":"使用场景和风格参考","type":"textarea","required":true},{"key":"photos","label":"商品实拍图","type":"images","required":true,"limit":3},{"key":"style","label":"风格偏好","type":"select","options":["简约清爽","自然生活","活力鲜明","沉稳精致"],"required":false},{"key":"notes","label":"补充要求","type":"textarea","hint":"例如希望保留的细节或需要避免的内容","required":false}]}', '任务：{{product_name}}
交付：{{delivery}}
为商品搭配符合场景的道具、光线和背景，保持比例、颜色和结构真实。
商品名称：{{title}}
规格与颜色：{{spec}}
使用场景和风格参考：{{scene}}
商品实拍图：{{photos}}
风格偏好：{{style}}
补充要求：{{notes}}
仅使用商户提供的信息。未提供的信息不要编造。', true, 120)
ON CONFLICT (id) DO NOTHING;
