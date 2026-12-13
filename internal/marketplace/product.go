// Package marketplace defines the public catalogue and the private production brief.
package marketplace

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Hint     string   `json:"hint,omitempty"`
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}

// Listing is the only projection returned to the public storefront.
type Listing struct {
	ID          string   `json:"id"`
	Version     int64    `json:"version"`
	Name        string   `json:"name"`
	Industry    string   `json:"industry"`
	PriceFen    int      `json:"priceFen"`
	Delivery    string   `json:"delivery"`
	Description string   `json:"description"`
	Materials   []string `json:"materials"`
	Keywords    string   `json:"keywords"`
	Examples    []string `json:"examples"`
	Studio      string   `json:"studio,omitempty"`
	Fields      []Field  `json:"fields"`
}

type Product struct {
	Production Plan `json:"production"`
	Listing
	Template  string `json:"template"`
	Published bool   `json:"published"`
	Priority  int    `json:"priority"`
}

var slug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,59}$`)
var key = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
var variable = regexp.MustCompile(`\{\{[a-z][a-z0-9_]{0,31}\}\}`)
var decimal = regexp.MustCompile(`^-?[0-9]{1,12}(\.[0-9]{1,4})?$`)

func fits(s string, max int) bool {
	return !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= max
}

func present(s string, max int) bool { return strings.TrimSpace(s) != "" && fits(s, max) }

func unique(list []string, max int) bool {
	for i, v := range list {
		if !present(v, max) || strings.TrimSpace(v) != v || slices.Contains(list[:i], v) {
			return false
		}
	}
	return true
}

func (p Product) Validate() error {
	if !slug.MatchString(p.ID) {
		return errors.New("商品标识应为 1–60 位小写字母、数字或短横线，不能以短横线开头")
	}
	if !slices.Contains([]string{"food", "retail", "store", "social", "business"}, p.Industry) || !slices.Contains([]string{"", "/commerce-studio", "/content-studio"}, p.Studio) {
		return errors.New("请选择有效的行业与工具")
	}
	if !present(p.Name, 60) || !present(p.Delivery, 200) || !present(p.Description, 1000) || !fits(p.Keywords, 300) || p.Priority < 0 || p.Priority > 9999 || p.PriceFen < 1 || p.PriceFen > 99999999 {
		return errors.New("请检查商品名称、说明、交付内容、价格和排序")
	}
	if len(p.Materials) < 1 || len(p.Materials) > 12 || !unique(p.Materials, 200) {
		return errors.New("请填写 1–12 项不重复的准备材料，每项最多 200 字")
	}
	if len(p.Examples) < 1 || len(p.Examples) > 6 || !unique(p.Examples, 60) {
		return errors.New("请选 1–6 张不同的商品示例图")
	}
	for _, img := range p.Examples {
		if !slug.MatchString(img) {
			return errors.New("示例图标识无效")
		}
	}
	if len(p.Fields) < 1 || len(p.Fields) > 20 {
		return errors.New("每件商品需要 1–20 个表单字段")
	}
	keys := map[string]bool{"product_name": true, "delivery": true, "constructor": true, "prototype": true}
	images := false
	for i, f := range p.Fields {
		if !key.MatchString(f.Key) || keys[f.Key] || !present(f.Label, 60) || !fits(f.Hint, 200) {
			return fmt.Errorf("第 %d 项的名称或变量不合法，变量须以小写字母开头且不能重复或占用保留名", i+1)
		}
		keys[f.Key] = true
		if f.Type != "select" && len(f.Options) > 0 || f.Type != "images" && f.Limit != 0 {
			return errors.New("字段配置与类型不符")
		}
		switch f.Type {
		case "text", "textarea", "date", "number":
		case "select":
			if len(f.Options) < 2 || len(f.Options) > 20 || !unique(f.Options, 80) {
				return fmt.Errorf("%s 需要 2–20 个不重复的选项", f.Label)
			}
		case "images":
			if images || f.Limit < 1 || f.Limit > 5 {
				return errors.New("仅支持一组图片，限 1–5 张")
			}
			images = true
		default:
			return errors.New("不支持的字段类型")
		}
	}
	if !present(p.Template, 8000) || strings.ContainsAny(variable.ReplaceAllString(p.Template, ""), "{}") {
		return errors.New("模板须为 1–8000 字，变量格式为 {{name}}")
	}
	for _, v := range variable.FindAllString(p.Template, -1) {
		k := v[2 : len(v)-2]
		if !keys[k] || k == "constructor" || k == "prototype" {
			return fmt.Errorf("模板引用了未定义的变量 %s", v)
		}
	}
	return nil
}

// Render substitutes once. User text (including braces) is never evaluated.
func (p Product) Render(input map[string]string, photos int) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	values := map[string]string{"product_name": p.Name, "delivery": p.Delivery}
	used := 0
	for _, f := range p.Fields {
		v, ok := input[f.Key]
		if ok {
			used++
		}
		v = strings.TrimSpace(v)
		if f.Type == "images" {
			if ok || photos < 0 || photos > f.Limit {
				return "", fmt.Errorf("%s 最多上传 %d 张", f.Label, f.Limit)
			}
			if photos > 0 {
				v = fmt.Sprintf("随附 %d 张参考图", photos)
			}
			photos = 0
		}
		if v == "" {
			if f.Required {
				return "", fmt.Errorf("请填写或上传“%s”", f.Label)
			}
			values[f.Key] = "未提供"
			continue
		}
		valid := fits(v, 200)
		switch f.Type {
		case "textarea":
			valid = fits(v, 2000)
		case "number":
			valid = decimal.MatchString(v)
		case "text":
			valid = valid && !strings.ContainsAny(v, "\r\n")
		case "date":
			_, err := time.Parse("2006-01-02", v)
			valid = err == nil
		case "select":
			valid = slices.Contains(f.Options, v)
		}
		if !valid {
			return "", fmt.Errorf("请检查“%s”的格式或长度", f.Label)
		}
		values[f.Key] = v
	}
	if used != len(input) || photos != 0 {
		return "", errors.New("表单中包含未配置的字段或图片")
	}
	size := len(p.Template)
	for _, match := range variable.FindAllString(p.Template, -1) {
		size += len(values[match[2:len(match)-2]]) - len(match)
	}
	if size > 96000 {
		return "", errors.New("合成提示词过长，请精简模板或填写内容")
	}
	return variable.ReplaceAllStringFunc(p.Template, func(m string) string { return values[m[2:len(m)-2]] }), nil
}
