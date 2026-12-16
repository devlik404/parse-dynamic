package port

import "context"

type TargetTable struct {
	ConnectionKey   string
	Schema          string
	Table           string
	CreateIfMissing bool
}

type ColumnMapping struct {
	SourceHeader  string
	SourceIndex   *int
	SourceJoiner  string
	SourceLength  int
	SourcePattern string
	TargetColumn  string
	DataType      string
	Length        int
	Precision     int
	Scale         int
	SourceFormat  string
	SourceScale   int
	Nullable      bool
}

type SystemColumns struct {
	CreatedAt string
	FileName  string
	FileDate  string
}

type TargetTransaction interface {
	Insert(ctx context.Context, values map[string]interface{}) error
	Commit() error
	Rollback() error
}

type DynamicTarget interface {
	EnsureTable(ctx context.Context, target TargetTable, columns []ColumnMapping, system SystemColumns) error
	Begin(ctx context.Context, target TargetTable, columns []ColumnMapping, system SystemColumns) (TargetTransaction, error)
}
