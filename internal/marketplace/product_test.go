package marketplace

import (
	"encoding/json"
	"strings"
	"testing"
)

func sampleProduct() Product {
	return Product{Listing: Listing{
		ID: "demo", Name: "新品图", Industry: "store", PriceFen: 990, Delivery: "一张海报", Description: "宣传海报",
		Materials: []string{"商品照"}, Examples: []string{"ad-bakery"},
		Fields: []Field{
			{Key: "shop", Type: "text", Label: "店名", Required: true},
			{Key: "style", Type: "select", Label: "风格", Options: []string{"简约", "自然"}},
			{Key: "photo", Type: "images", Label: "实拍图", Required: true, Limit: 2},
			{Key: "day", Type: "date", Label: "日期"},
			{Key: "price", Type: "number", Label: "价格"},
		},
	}, Template: "{{product_name}} {{delivery}} {{shop}} {{style}} {{photo}}"}
}

func TestRenderBrief(t *testing.T) {
	p := sampleProduct()
	value, err := p.Render(map[string]string{"shop": " {{style}} $1 ", "day": "2028-02-29", "price": "5.99"}, 1)
	if err != nil || value != "新品图 一张海报 {{style}} $1 未提供 随附 1 张参考图" {
		t.Fatalf("render %q: %v", value, err)
	}
	b, err := json.Marshal(p.Listing)
	if err != nil || strings.Contains(string(b), "template") || strings.Contains(string(b), "{{") {
		t.Fatal("unexpected public template")
	}
}

func TestRejectBadBriefs(t *testing.T) {
	p := sampleProduct()
	for _, input := range []map[string]string{
		{}, {"shop": "   "}, {"shop": "X", "style": "其他"}, {"shop": "X", "day": "2026-02-29"},
		{"shop": "X", "price": "1e9"}, {"shop": "X", "contact": "Y"}, {"shop": "X", "photo": "file"},
		{"shop": strings.Repeat("好", 201)},
	} {
		if _, err := p.Render(input, 1); err == nil {
			t.Errorf("accepted %v", input)
		}
	}
	for _, n := range []int{-1, 0, 3} {
		if _, err := p.Render(map[string]string{"shop": "X"}, n); err == nil {
			t.Errorf("accepted %d photos", n)
		}
	}
}

func TestInvalidProduct(t *testing.T) {
	for _, edit := range []func(*Product){
		func(p *Product) { p.Template = "{{missing}}" },
		func(p *Product) { p.Template = "{{shop}" },
		func(p *Product) { p.Template = "{{shop.toUpperCase()}}" },
		func(p *Product) { p.Fields[1].Key = "shop" },
		func(p *Product) { p.Fields[1].Key = "delivery" },
		func(p *Product) { p.Fields[1].Options = []string{"a", "a"} },
		func(p *Product) { p.Fields[2].Limit = 6 },
		func(p *Product) { p.Examples = []string{"../photo"} },
		func(p *Product) { p.PriceFen = -1 },
		func(p *Product) { p.Fields[0].Type = "unknown" },
	} {
		p := sampleProduct()
		edit(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("accepted invalid product %+v", p)
		}
	}
}
