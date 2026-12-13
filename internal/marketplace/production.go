package marketplace

import (
	"errors"
	"regexp"
	"strings"

	"relay/internal/imagespec"
)

type Shot struct {
	Label string `json:"label"`
	Size  string `json:"size"`
}

type Plan struct {
	TextModel  string `json:"textModel"`
	ImageModel string `json:"imageModel"`
	Quality    string `json:"quality"`
	Images     []Shot `json:"images"`
}

func (p Plan) Count() int {
	n := len(p.Images)
	if p.TextModel != "" {
		n++
	}
	return n
}

var modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,99}$`)

func (p Plan) Validate() error {
	if p.Count() == 0 || len(p.Images) > 5 {
		return errors.New("请配置至少一项交付，图片最多 5 张")
	}
	if p.TextModel != "" && !modelName.MatchString(p.TextModel) {
		return errors.New("文案模型名称无效")
	}
	if len(p.Images) > 0 && (!modelName.MatchString(p.ImageModel) || !imagespec.ValidQuality(p.Quality)) {
		return errors.New("请检查图片模型和质量")
	}
	for _, shot := range p.Images {
		if !present(shot.Label, 120) || !imagespec.ValidSize(shot.Size) {
			return errors.New("请为每张图片填写制作说明和规格")
		}
	}
	return nil
}

func (p Plan) Step(pos int) (string, Shot) {
	if p.TextModel != "" {
		if pos == 0 {
			return p.TextModel, Shot{Label: "交付文案"}
		}
		pos--
	}
	return p.ImageModel, p.Images[pos]
}

func (p Plan) Prompt(prompt string, pos int) string {
	_, shot := p.Step(pos)
	if shot.Size == "" {
		return prompt + "\n\n本次仅交付可直接使用的完整中文文案，按交付要求分别列出每一份。不要输出图片、链接、制作说明或内部提示词。"
	}
	labels := make([]string, 0, len(p.Images))
	for _, s := range p.Images {
		labels = append(labels, s.Label)
	}
	return prompt + "\n\n整套图片依次为：" + strings.Join(labels, "、") + "。本次只制作一张「" + shot.Label + "」，不要拼图或输出制作说明。以实拍图为准，保持主体真实，不虚构信息。"
}
