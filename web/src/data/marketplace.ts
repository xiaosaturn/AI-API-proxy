export const industries = {
  food: '餐饮美食',
  retail: '电商零售',
  store: '实体门店',
  social: '自媒体',
  business: '企业办公',
}

export type Industry = keyof typeof industries
export type Service = {
  id: string
  name: string
  industry: Industry
  price: number
  delivery: string
  description: string
  materials: string[]
  keywords: string
  examples: string[]
  studio?: '/commerce-studio' | '/content-studio'
}

// Indicative CNY prices for the public catalogue only. No checkout or API billing.
export const services: Service[] = [
  {
    id: 'food-photo', name: '餐饮菜品美化', industry: 'food', price: 4.9,
    delivery: '3 张菜品展示图', description: '为菜单和外卖店铺调整光线、构图和背景。用实拍图核对食材、分量和摆盘。',
    materials: ['清晰的菜品实拍照片', '菜品名称、希望保留的配料与餐具'], keywords: '美食 面馆 餐厅 拍照 修图 菜单 饭店 烧烤',
    examples: ['food-noodles', 'food-dim-sum', 'food-sushi'], studio: '/commerce-studio',
  },
  {
    id: 'product-photos', name: '电商商品主图', industry: 'retail', price: 19.9,
    delivery: '1 张白底图 + 4 张场景图', description: '同一款商品从白底展示到场景陈列，适合网店上架。交付前核对包装、颜色与配件。',
    materials: ['商品正面和侧面实拍图', '商品名称、主要卖点与上架平台'], keywords: '淘宝 拼多多 抖音 闲鱼 产品 主图 商品图 网店 上架 耳机',
    examples: ['product-headphones', 'product-perfume', 'product-watch'], studio: '/commerce-studio',
  },
  {
    id: 'promotion', name: '门店促销海报', industry: 'store', price: 9.9,
    delivery: '朋友圈、社群、店内展示各 1 张', description: '把优惠价、生效日期和购买条件排在显眼位置，线上发群和门店展示用同一套风格。',
    materials: ['店名、商品实拍图', '活动价格、起止日期和使用限制'], keywords: '活动 满减 水果店 打折 海报宣传单 奶茶店 蛋糕店 优惠',
    examples: ['food-dessert', 'ad-flower', 'ad-bakery'], studio: '/content-studio',
  },
  {
    id: 'moments', name: '朋友圈上新图文', industry: 'social', price: 9.9,
    delivery: '3 张配图 + 3 条发布文案', description: '从新品亮相、细节展示到下单提醒，给顾客三个角度了解新品。',
    materials: ['新品照片、名称与卖点', '上新日期、价格和购买方式'], keywords: '微信 社群 私域 奶茶 饮料 发布 发圈 饮品',
    examples: ['food-fruit-soda', 'food-matcha', 'food-bread'], studio: '/content-studio',
  },
  {
    id: 'takeaway', name: '外卖商品主图', industry: 'food', price: 9.9,
    delivery: '5 张外卖菜单图', description: '统一五款餐品的视角、背景和留白，方便顾客在点单列表里看清每份餐品。',
    materials: ['每款菜品的真实照片，最多五款', '上架平台、规格与套餐明细'], keywords: '外卖主图 外卖图 美团 饿了么 点餐 快餐 面馆 菜单 餐厅',
    examples: ['food-bento', 'food-hotpot', 'food-pastry'], studio: '/commerce-studio',
  },
  {
    id: 'lifestyle', name: '小红书种草套图', industry: 'social', price: 19.9,
    delivery: '1 张封面 + 3 张内页 + 1 篇文案', description: '将商品特点整理成竖版笔记，围绕使用场景、材质和细节展开，附可编辑的发布文案。',
    materials: ['产品照片与真实参数', '目标读者、发布主题和语气偏好'], keywords: '小红书 笔记 种草 自媒体 营销 图文 护肤',
    examples: ['product-skincare', 'product-jewelry', 'product-candle'], studio: '/content-studio',
  },
  {
    id: 'opening', name: '新店开业海报', industry: 'store', price: 9.9,
    delivery: '横版、方版、竖版各 1 张', description: '让顾客看清开业日期、门店地址和到店福利，适合橱窗展示或转发给附近的顾客。',
    materials: ['门店名称、地址与开业日期', '主打商品或店面照片、开业活动规则'], keywords: '开张 理发店 花店 门店开业 面馆 奶茶店 新店 宣传',
    examples: ['ad-flower', 'ad-bookstore', 'ad-fitness'], studio: '/content-studio',
  },
  {
    id: 'company-profile', name: '公司介绍文案', industry: 'business', price: 9.9,
    delivery: '公司简介、业务介绍、微信短版各 1 份', description: '将企业现有资料整理成适用于官网、销售资料和微信洽谈的三种介绍。',
    materials: ['公司名称、主营业务和客户类型', '希望突出且可公开的优势与真实案例'], keywords: '企业介绍 公司介绍 宣传 办公 概况 简介 写文案',
    examples: ['space-office'],
  },
  {
    id: 'menu-poster', name: '餐饮新品海报', industry: 'food', price: 9.9,
    delivery: '1 张柜台立牌图 + 2 张宣传图', description: '用一款招牌新品制作柜台立牌和社交平台宣传图，突出产品名、价格和上市时间。',
    materials: ['招牌菜品或饮品照片', '新品名称、售价和上市日期'], keywords: '面馆 招牌 咖啡 奶茶店 甜品 餐饮活动 烘焙',
    examples: ['ad-bakery', 'ad-tea', 'poster-coffee'], studio: '/content-studio',
  },
  {
    id: 'white-background', name: '商品白底图', industry: 'retail', price: 2.9,
    delivery: '1 张正方形白底主图', description: '从实拍图中提取商品主体，保留轮廓、材质与细节，统一纯白背景和边距。',
    materials: ['一张清晰无遮挡的商品原图', '平台要求的尺寸和主体占比'], keywords: '白底图 抠图 商品图 淘宝 拼多多 去背景 鞋子',
    examples: ['product-sneakers'], studio: '/commerce-studio',
  },
  {
    id: 'recruitment', name: '门店招聘海报', industry: 'store', price: 6.9,
    delivery: '1 张招聘海报 + 1 条招人文案', description: '把岗位、薪资范围、班次与联系方式整理成一张招聘图和一段便于转发的文字。',
    materials: ['门店名称、地点与招聘岗位', '工作时间、薪资范围与公开联系方式'], keywords: '招聘 招人 店员 服务员 兼职 招工 招聘启事',
    examples: ['portrait-office'], studio: '/content-studio',
  },
  {
    id: 'product-scene', name: '商品场景图', industry: 'retail', price: 4.9,
    delivery: '1 张商品场景展示图', description: '根据商品用途搭配光线、道具和背景，展示商品在居家、通勤等场景中的使用方式。',
    materials: ['商品原图、规格与颜色', '期望的使用场景和风格参考'], keywords: '产品 场景图 商品图 背景 详情页 网店 电商',
    examples: ['product-tea-set', 'product-coffee-bag', 'product-lipstick'], studio: '/commerce-studio',
  },
]

export const showcases = [
  { product: 'promotion', title: '甜品店 · 周末优惠', heading: '周末甜蜜时光', caption: '草莓蛋糕  /  第二份半价', tone: 'berry' },
  { product: 'moments', title: '饮品店 · 新品发布', heading: '鲜果气泡季', caption: '三款清爽果饮  /  今日上新', tone: 'lime' },
  { product: 'recruitment', title: '门店 · 招聘启事', heading: '寻找新伙伴', caption: '招聘全职店员  /  欢迎到店咨询', tone: 'navy' },
  { product: 'product-photos', title: '数码店 · 商品展示', heading: '轻享好声音', caption: '无线头戴耳机  /  银灰色', tone: 'navy' },
]

export const getService = (id?: string) => services.find(item => item.id === id)
export const getIndustry = (id?: string) => id && Object.hasOwn(industries, id) ? industries[id as Industry] : undefined
export const exampleURL = (image: string) => '/image-examples/' + image + '.webp'

export function matchesService(service: Service, query: string) {
  const terms = query.toLowerCase().trim().split(/\s+/)
  const fields = [service.name, industries[service.industry], service.delivery, ...service.keywords.split(' ')]
  return terms.every(term => fields.some(field => field.includes(term) || (field.length >= 2 && term.includes(field))))
}
