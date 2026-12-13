-- The production plan is private; freeze it independently of later product changes.
ALTER TABLE marketplace_products ADD COLUMN production jsonb NOT NULL DEFAULT
  '{"textModel":"gpt-5.6-sol","imageModel":"gpt-image-2","quality":"medium","images":[]}'::jsonb;

WITH plans(id,copy,shots) AS (VALUES
  ('food-photo',false,'近景特写|俯视全景|斜侧视角'),
  ('product-photos',false,'纯白底正面展示|日常使用场景|细节特写|陈列展示|包装及配件'),
  ('promotion',false,'朋友圈海报|社群海报|店内展示海报'),
  ('moments',true,'新品亮相|细节展示|购买提醒'),
  ('takeaway',false,'第 1 款餐品|第 2 款餐品|第 3 款餐品|第 4 款餐品|第 5 款餐品'),
  ('lifestyle',true,'笔记封面|使用场景|材质与参数|细节展示'),
  ('opening',false,'横版海报|方版海报|竖版海报'),
  ('menu-poster',false,'柜台立牌|新品上市宣传图|产品亮点宣传图'),
  ('white-background',false,'正方形白底图'),
  ('recruitment',true,'招聘海报'),
  ('product-scene',false,'商品场景展示图')
)
UPDATE marketplace_products p SET production=jsonb_build_object(
  'textModel',CASE WHEN plans.copy THEN 'gpt-5.6-sol' ELSE '' END,
  'imageModel','gpt-image-2','quality','medium',
  'images',(SELECT jsonb_agg(jsonb_build_object('label',shot,'size',
    CASE WHEN shot='横版海报' THEN '1536x1024'
         WHEN shot='竖版海报' OR plans.id IN ('lifestyle','recruitment','menu-poster') OR shot='店内展示海报' THEN '1024x1536'
         ELSE '1024x1024' END) ORDER BY n)
    FROM unnest(string_to_array(plans.shots,'|')) WITH ORDINALITY AS s(shot,n))
) FROM plans WHERE p.id=plans.id;

-- Existing briefs were submitted for manual quotation. Never enqueue them retroactively.
CREATE TABLE marketplace_orders (
    id uuid PRIMARY KEY REFERENCES marketplace_briefs(id) ON DELETE CASCADE,
    owner_id uuid REFERENCES users(id) ON DELETE SET NULL,
    pickup_digest text NOT NULL,
    plan jsonb NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','making','failed','delivered')),
    completed int NOT NULL DEFAULT 0,
    total int NOT NULL CHECK(total BETWEEN 1 AND 6),
    attempts int NOT NULL DEFAULT 0,
    last_error text NOT NULL DEFAULT '',
    channel_id text NOT NULL DEFAULT '',
    lease_until timestamptz,
    available_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz
);
CREATE INDEX marketplace_order_queue ON marketplace_orders(status,available_at);
CREATE INDEX marketplace_order_owner ON marketplace_orders(owner_id,created_at DESC);
CREATE TABLE marketplace_deliverables (
    order_id uuid NOT NULL REFERENCES marketplace_orders(id) ON DELETE CASCADE,
    position int NOT NULL,
    label text NOT NULL,
    mime text NOT NULL,
    content bytea NOT NULL,
    PRIMARY KEY(order_id,position)
);
CREATE TABLE marketplace_production_days (
    day date PRIMARY KEY,
    calls integer NOT NULL
);
