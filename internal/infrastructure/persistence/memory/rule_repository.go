package memory

import (
	"errors"

	"parser-engine/internal/domain/rule"
)

type RuleRepository struct {
	rules map[string]*rule.ParseRule
}

func NewRuleRepository() *RuleRepository {
	return &RuleRepository{rules: map[string]*rule.ParseRule{
		"QRIS_TAP": {
			ID:             "QRIS_TAP",
			HasHeader:      false,
			Delimiter:      "|",
			BodyPrefix:     "DH",
			DataStartIndex: 1,
			Active:         true,
		},
	}}
}

func (r *RuleRepository) GetActiveRule(ruleID string) (*rule.ParseRule, error) {
	result, ok := r.rules[ruleID]
	if !ok || !result.Active {
		return nil, errors.New("rule not found: " + ruleID)
	}
	copy := *result
	return &copy, nil
}
