package port

import "context"

type TargetTable struct {
	ConnectionKey   string `json:"connection_key"`
	Schema          string `json:"table_schema"`
	Table           string `json:"table_name"`
	CreateIfMissing bool   `json:"create_if_not_exists"`
}

type ColumnMapping struct {
	SourceHeader  string `json:"source_header,omitempty"`
	SourceIndex   *int   `json:"source_index,omitempty"`
	SourceJoiner  string `json:"source_joiner,omitempty"`
	SourceLength  int    `json:"source_length,omitempty"`
	SourcePattern string `json:"source_pattern,omitempty"`
	TargetColumn  string `json:"target_column"`
	DataType      string `json:"data_type"`
	Length        int    `json:"length,omitempty"`
	Precision     int    `json:"precision,omitempty"`
	Scale         int    `json:"scale,omitempty"`
	SourceFormat  string `json:"source_format,omitempty"`
	SourceScale   int    `json:"source_scale,omitempty"`
	Nullable      bool   `json:"nullable"`
}

type SystemColumns struct {
	CreatedAt string `json:"created_at"`
	FileName  string `json:"file_name"`
	FileDate  string `json:"file_date"`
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
