package domain

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const MaxReconciliationValue int64 = 9_007_199_254_740_991

type ReconciliationSettlement struct {
	Usage             *Usage `json:"usage"`
	TextCostMicrousd  *int64 `json:"text_cost_microusd"`
	ImageCostMicrousd *int64 `json:"image_cost_microusd"`
	ImageCount        int64  `json:"image_count"`
}

type ReconciliationInput struct {
	Action     string                    `json:"action"`
	Note       string                    `json:"note"`
	Settlement *ReconciliationSettlement `json:"settlement,omitempty"`
}

func (input ReconciliationInput) Validate() error {
	if strings.TrimSpace(input.Note) == "" || utf8.RuneCountInString(input.Note) > 1000 || strings.ContainsRune(input.Note, 0) {
		return errors.New("请填写核对依据或处理原因，最多 1000 字")
	}
	if input.Action != "refund" && input.Action != "settle" && input.Action != "note" {
		return errors.New("处理方式只能是 refund、settle 或 note")
	}
	if input.Action != "settle" {
		if input.Settlement != nil {
			return errors.New("只有确认成功时才能提交结算费用和用量")
		}
		return nil
	}
	s := input.Settlement
	if s == nil || s.TextCostMicrousd == nil || s.ImageCostMicrousd == nil {
		return errors.New("请明确填写文本和图片的最终费用，无费用项填 0")
	}
	valid := func(n int64) bool { return n >= 0 && n <= MaxReconciliationValue }
	if !valid(*s.TextCostMicrousd) || !valid(*s.ImageCostMicrousd) || !valid(s.ImageCount) ||
		*s.TextCostMicrousd > MaxReconciliationValue-*s.ImageCostMicrousd {
		return errors.New("费用或图片数量无效，必须为范围内的非负整数")
	}
	if *s.ImageCostMicrousd > 0 && s.ImageCount == 0 {
		return errors.New("存在图片费用时，请填写实际图片数量")
	}
	if u := s.Usage; u != nil {
		if !valid(u.InputTokens) || !valid(u.CachedInputTokens) || !valid(u.OutputTokens) ||
			u.CachedInputTokens > u.InputTokens || u.InputTokens > MaxReconciliationValue-u.OutputTokens {
			return errors.New("Token 用量无效，缓存输入不能超过总输入")
		}
	}
	return nil
}
