package http

import (
	"parser-engine/internal/application/port"
	"parser-engine/internal/application/usecase"
)

type ParseRequest struct {
	RequestID     string          `json:"request_id"`
	RuleID        string          `json:"rule_id"`
	MinioPath     string          `json:"final_minio_path"`
	FileName      string          `json:"final_file_name"`
	FileDate      string          `json:"file_date"`
	Target        TargetRequest   `json:"target"`
	SystemColumns SystemColumns   `json:"system_columns"`
	Columns       []ColumnMapping `json:"column_mapping"`
}

type TargetRequest struct {
	ConnectionKey   string `json:"connection_key"`
	Schema          string `json:"table_schema"`
	Table           string `json:"table_name"`
	CreateIfMissing bool   `json:"create_if_not_exists"`
}

type SystemColumns struct {
	CreatedAt string `json:"created_at"`
	FileName  string `json:"file_name"`
	FileDate  string `json:"file_date"`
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

func (r ParseRequest) command() usecase.ParseCommand {
	columns := make([]port.ColumnMapping, 0, len(r.Columns))
	for _, column := range r.Columns {
		columns = append(columns, port.ColumnMapping{
			SourceHeader: column.SourceHeader, SourceIndex: column.SourceIndex,
			SourceJoiner: column.SourceJoiner, SourceLength: column.SourceLength,
			SourcePattern: column.SourcePattern,
			TargetColumn:  column.TargetColumn, DataType: column.DataType,
			Length: column.Length, Precision: column.Precision, Scale: column.Scale,
			SourceFormat: column.SourceFormat, SourceScale: column.SourceScale,
			Nullable: column.Nullable,
		})
	}
	return usecase.ParseCommand{
		RequestID: r.RequestID, RuleID: r.RuleID, MinioPath: r.MinioPath,
		FileName: r.FileName, FileDate: r.FileDate,
		Target: port.TargetTable{
			ConnectionKey: r.Target.ConnectionKey, Schema: r.Target.Schema,
			Table: r.Target.Table, CreateIfMissing: r.Target.CreateIfMissing,
		},
		SystemColumns: port.SystemColumns{
			CreatedAt: r.SystemColumns.CreatedAt,
			FileName:  r.SystemColumns.FileName,
			FileDate:  r.SystemColumns.FileDate,
		},
		Columns: columns,
	}
}
