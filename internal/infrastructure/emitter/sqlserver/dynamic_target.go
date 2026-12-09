package sqlserver

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"parser-engine/internal/application/port"
	sqlserverinfra "parser-engine/internal/infrastructure/persistence/sqlserver"
)

type TargetConnectionConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
}

type DynamicTarget struct {
	defaultServer TargetConnectionConfig
	configured    map[string]TargetConnectionConfig
	databases     map[string]*sql.DB
	mutex         sync.Mutex
}

func NewDynamicTarget(defaultServer TargetConnectionConfig, configured map[string]TargetConnectionConfig) *DynamicTarget {
	normalized := make(map[string]TargetConnectionConfig, len(configured))
	for key, value := range configured {
		normalized[strings.ToUpper(strings.TrimSpace(key))] = value
	}
	return &DynamicTarget{
		defaultServer: defaultServer,
		configured:    normalized,
		databases:     make(map[string]*sql.DB),
	}
}

func (d *DynamicTarget) database(key string) (*sql.DB, error) {
	normalizedKey := strings.ToUpper(strings.TrimSpace(key))
	if normalizedKey == "" {
		normalizedKey = "__DEFAULT__"
	}
	d.mutex.Lock()
	defer d.mutex.Unlock()
	if db, ok := d.databases[normalizedKey]; ok {
		return db, nil
	}

	connection, ok := d.configured[normalizedKey]
	if strings.TrimSpace(key) == "" {
		connection = d.defaultServer
	} else if !ok {
		if len(d.configured) > 0 {
			return nil, fmt.Errorf("target connection_key %q is not configured", key)
		}
		// No target registry: use the rule DB server/credentials and treat the
		// request connection_key as the target database name.
		connection = d.defaultServer
		connection.Database = strings.TrimSpace(key)
	}
	db, err := sqlserverinfra.NewConnection(sqlserverinfra.Config{
		Host: connection.Host, Port: connection.Port, User: connection.User,
		Password: connection.Password, Database: connection.Database,
	})
	if err != nil {
		return nil, fmt.Errorf("connect target database %q: %w", connection.Database, err)
	}
	d.databases[normalizedKey] = db
	return db, nil
}

func (d *DynamicTarget) Close() error {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	var firstErr error
	for key, db := range d.databases {
		if err := db.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("close target %s: %w", key, err)
		}
	}
	return firstErr
}

func (d *DynamicTarget) EnsureTable(ctx context.Context, target port.TargetTable, columns []port.ColumnMapping, system port.SystemColumns) error {
	if err := validateTarget(target, columns, system); err != nil {
		return err
	}
	db, err := d.database(target.ConnectionKey)
	if err != nil {
		return err
	}
	var exists int
	err = db.QueryRowContext(ctx, `
		SELECT COUNT(1)
		FROM sys.tables AS t
		INNER JOIN sys.schemas AS s ON s.schema_id = t.schema_id
		WHERE s.name = @p1 AND t.name = @p2
	`, target.Schema, target.Table).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check target table: %w", err)
	}
	if exists == 0 {
		if !target.CreateIfMissing {
			return fmt.Errorf("target table %s.%s does not exist", target.Schema, target.Table)
		}
		if _, err := db.ExecContext(ctx, buildCreateTable(target, columns, system)); err != nil {
			return fmt.Errorf("create target table: %w", err)
		}
		return nil
	}

	required := orderedColumns(columns, system)
	rows, err := db.QueryContext(ctx, `
		SELECT COLUMN_NAME
		FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = @p1 AND TABLE_NAME = @p2
	`, target.Schema, target.Table)
	if err != nil {
		return fmt.Errorf("read target schema: %w", err)
	}
	defer rows.Close()
	existing := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		existing[strings.ToLower(name)] = struct{}{}
	}
	for _, name := range required {
		if _, ok := existing[strings.ToLower(name)]; !ok {
			return fmt.Errorf("target column %q does not exist in %s.%s", name, target.Schema, target.Table)
		}
	}
	return rows.Err()
}

func (d *DynamicTarget) Begin(ctx context.Context, target port.TargetTable, columns []port.ColumnMapping, system port.SystemColumns) (port.TargetTransaction, error) {
	db, err := d.database(target.ConnectionKey)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &dynamicTransaction{
		tx:      tx,
		table:   quoteIdentifier(target.Schema) + "." + quoteIdentifier(target.Table),
		columns: orderedColumns(columns, system),
	}, nil
}

type dynamicTransaction struct {
	tx      *sql.Tx
	table   string
	columns []string
}

func (t *dynamicTransaction) Insert(ctx context.Context, values map[string]interface{}) error {
	columnSQL := make([]string, len(t.columns))
	parameterSQL := make([]string, len(t.columns))
	args := make([]interface{}, len(t.columns))
	for index, column := range t.columns {
		columnSQL[index] = quoteIdentifier(column)
		parameterSQL[index] = fmt.Sprintf("@p%d", index+1)
		args[index] = values[column]
	}
	query := "INSERT INTO " + t.table + " (" + strings.Join(columnSQL, ",") + ") VALUES (" + strings.Join(parameterSQL, ",") + ")"
	_, err := t.tx.ExecContext(ctx, query, args...)
	return err
}

func (t *dynamicTransaction) Commit() error   { return t.tx.Commit() }
func (t *dynamicTransaction) Rollback() error { return t.tx.Rollback() }

var identifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func validateTarget(target port.TargetTable, columns []port.ColumnMapping, system port.SystemColumns) error {
	if target.ConnectionKey != "" && !identifierPattern.MatchString(target.ConnectionKey) {
		return fmt.Errorf("invalid target connection_key %q", target.ConnectionKey)
	}
	for label, value := range map[string]string{"schema": target.Schema, "table": target.Table} {
		if !identifierPattern.MatchString(value) {
			return fmt.Errorf("invalid target %s %q", label, value)
		}
	}
	seen := make(map[string]struct{}, len(columns)+3)
	for _, column := range columns {
		if !identifierPattern.MatchString(column.TargetColumn) {
			return fmt.Errorf("invalid target column %q", column.TargetColumn)
		}
		key := strings.ToLower(column.TargetColumn)
		if _, ok := seen[key]; ok {
			return fmt.Errorf("duplicate target column %q", column.TargetColumn)
		}
		seen[key] = struct{}{}
		if _, err := sqlType(column); err != nil {
			return err
		}
	}
	for _, column := range []string{system.CreatedAt, system.FileName, system.FileDate} {
		if column != "" && !identifierPattern.MatchString(column) {
			return fmt.Errorf("invalid system column %q", column)
		}
		key := strings.ToLower(column)
		if column != "" {
			if _, ok := seen[key]; ok {
				return fmt.Errorf("duplicate target column %q", column)
			}
			seen[key] = struct{}{}
		}
	}
	return nil
}

func buildCreateTable(target port.TargetTable, columns []port.ColumnMapping, system port.SystemColumns) string {
	definitions := []string{"[id] BIGINT IDENTITY(1,1) NOT NULL PRIMARY KEY"}
	for _, column := range columns {
		typeName, _ := sqlType(column)
		nullable := " NULL"
		if !column.Nullable {
			nullable = " NOT NULL"
		}
		definitions = append(definitions, quoteIdentifier(column.TargetColumn)+" "+typeName+nullable)
	}
	if system.CreatedAt != "" {
		definitions = append(definitions, quoteIdentifier(system.CreatedAt)+" DATETIME2(3) NOT NULL")
	}
	if system.FileName != "" {
		definitions = append(definitions, quoteIdentifier(system.FileName)+" VARCHAR(512) NULL")
	}
	if system.FileDate != "" {
		definitions = append(definitions, quoteIdentifier(system.FileDate)+" DATE NULL")
	}
	return "CREATE TABLE " + quoteIdentifier(target.Schema) + "." + quoteIdentifier(target.Table) + " (" + strings.Join(definitions, ",") + ")"
}

func sqlType(column port.ColumnMapping) (string, error) {
	switch strings.ToLower(column.DataType) {
	case "string":
		length := column.Length
		if length <= 0 {
			length = 255
		}
		if length > 8000 {
			return "VARCHAR(MAX)", nil
		}
		return fmt.Sprintf("VARCHAR(%d)", length), nil
	case "integer", "bigint":
		return "BIGINT", nil
	case "decimal":
		precision, scale := column.Precision, column.Scale
		if precision == 0 {
			precision, scale = 18, 2
		}
		if precision < 1 || precision > 38 || scale < 0 || scale > precision {
			return "", fmt.Errorf("invalid decimal precision/scale for %s", column.TargetColumn)
		}
		return fmt.Sprintf("DECIMAL(%d,%d)", precision, scale), nil
	case "date":
		return "DATE", nil
	case "time":
		return "TIME", nil
	case "datetime":
		return "DATETIME2(3)", nil
	default:
		return "", fmt.Errorf("unsupported data type %q", column.DataType)
	}
}

func orderedColumns(columns []port.ColumnMapping, system port.SystemColumns) []string {
	result := make([]string, 0, len(columns)+3)
	for _, column := range columns {
		result = append(result, column.TargetColumn)
	}
	for _, column := range []string{system.CreatedAt, system.FileName, system.FileDate} {
		if column != "" {
			result = append(result, column)
		}
	}
	return result
}

func quoteIdentifier(value string) string { return "[" + value + "]" }
