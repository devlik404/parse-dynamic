package port

import (
	"context"
	"errors"
	"time"

	"parser-engine/internal/domain/rule"
)

var ErrNoPendingActivity = errors.New("no pending LogActivity")

type PendingActivity struct {
	No       int64
	DataDate time.Time
	Modul    string
	SubModul string
	Entity   string
}

type LocalJobConfig struct {
	FeatureID        int64
	LocalPath        string
	Filename         string
	TableDestination string
	FieldFilename    string
	FieldFiledate    string
	FilenameDateAdd  int
	IsFixedCol       bool
	HeaderRowSkip    int
	FooterRowSkip    int
	TextQualifier    string
	Rule             rule.ParseRule
}

type WorkerMapping struct {
	RuleID        string          `json:"rule_id"`
	Target        TargetTable     `json:"target"`
	SystemColumns SystemColumns   `json:"system_columns"`
	Columns       []ColumnMapping `json:"column_mapping"`
}

type WorkerRepository interface {
	FindPendingActivity(ctx context.Context, modul, subModul, entity string) (*PendingActivity, error)
	LoadJobConfig(ctx context.Context, modul, subModul, entity string) (*LocalJobConfig, error)
	MarkActivityDone(ctx context.Context, activityNo int64) error
}

type WorkerMappingLoader interface {
	Load(ruleID string) (*WorkerMapping, error)
}
