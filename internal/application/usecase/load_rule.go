package usecase

import (
	"fmt"

	"parser-engine/internal/domain/rule"
)

/*
====================================================
LOAD RULE USE CASE
====================================================

Tanggung jawab:
- Mengambil rule aktif berdasarkan ruleID
- Memvalidasi rule (domain service)
- Mengembalikan RuleVersion siap dipakai engine

Tidak:
- Tidak tahu DB
- Tidak tahu cache
- Tidak tahu parser engine detail
*/

type LoadRuleUseCase struct {
	RuleRepo rule.Repository
}

// NewLoadRuleUseCase
func NewLoadRuleUseCase(
	repo rule.Repository,
) *LoadRuleUseCase {
	return &LoadRuleUseCase{
		RuleRepo: repo,
	}
}

// Execute
// -------
// Load + validate rule berdasarkan ruleID
func (uc *LoadRuleUseCase) Execute(ruleID string) (*rule.ParseRule, error) {
	if ruleID == "" {
		return nil, fmt.Errorf("ruleID is empty")
	}

	// 1️⃣ Load rule dari repository (DB ParamDynamic)
	parseRule, err := uc.RuleRepo.GetActiveRule(ruleID)
	if err != nil {
		return nil, fmt.Errorf("failed to load rule [%s]: %w", ruleID, err)
	}

	if parseRule.ID == "" || parseRule.Delimiter == "" || parseRule.DataStartIndex < 0 || !parseRule.Active {
		return nil, fmt.Errorf("invalid rule [%s]", ruleID)
	}

	return parseRule, nil
}
