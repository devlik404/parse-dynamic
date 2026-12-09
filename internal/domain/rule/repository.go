package rule

type Repository interface {
	GetActiveRule(ruleID string) (*ParseRule, error)
}
