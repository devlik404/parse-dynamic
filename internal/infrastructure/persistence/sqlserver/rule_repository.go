package sqlserver

import (
	"database/sql"

	"parser-engine/internal/domain/rule"
)

type RuleRepository struct {
	DB *sql.DB
}

func NewRuleRepository(db *sql.DB) *RuleRepository {
	return &RuleRepository{DB: db}
}

func (r *RuleRepository) GetActiveRule(ruleID string) (*rule.ParseRule, error) {
	var result rule.ParseRule
	err := r.DB.QueryRow(`
		SELECT rule_id, has_header, delimiter,
		       COALESCE(body_prefix, ''), data_start_index, is_active
		FROM dbo.parse_rule
		WHERE rule_id = @p1 AND is_active = 1
	`, ruleID).Scan(
		&result.ID,
		&result.HasHeader,
		&result.Delimiter,
		&result.BodyPrefix,
		&result.DataStartIndex,
		&result.Active,
	)
	if err != nil {
		return nil, err
	}
	return &result, nil
}
