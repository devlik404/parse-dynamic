package usecase

import (
	"bufio"
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-sql/civil"

	"parser-engine/internal/application/port"
)

type ParseFileUseCase struct {
	LoadRuleUC    *LoadRuleUseCase
	ObjectStore   port.ObjectStore
	Target        port.DynamicTarget
	MaxErrorCount int
	SkipEmptyLine bool
	MaxLineBytes  int
}

type ParseCommand struct {
	RequestID     string
	RuleID        string
	MinioPath     string
	FileName      string
	FileDate      string
	Target        port.TargetTable
	SystemColumns port.SystemColumns
	Columns       []port.ColumnMapping
}

type ParseSummary struct {
	TotalLines      int    `json:"total_lines"`
	InsertedRows    int    `json:"inserted_rows"`
	SkippedRows     int    `json:"skipped_rows"`
	ErrorRows       int    `json:"error_rows"`
	FirstSkipLine   int    `json:"first_skip_line,omitempty"`
	FirstSkipReason string `json:"first_skip_reason,omitempty"`
}

func (uc *ParseFileUseCase) Execute(ctx context.Context, command ParseCommand) (summary ParseSummary, resultErr error) {
	if err := validateCommand(command); err != nil {
		return summary, err
	}
	parseRule, err := uc.LoadRuleUC.Execute(command.RuleID)
	if err != nil {
		return summary, err
	}
	if uc.ObjectStore == nil || uc.Target == nil {
		return summary, fmt.Errorf("parser dependencies are not configured")
	}

	stream, err := uc.ObjectStore.OpenObject(ctx, command.MinioPath, command.FileName)
	if err != nil {
		return summary, fmt.Errorf("open MinIO object: %w", err)
	}
	defer stream.Close()

	if err := uc.Target.EnsureTable(ctx, command.Target, command.Columns, command.SystemColumns); err != nil {
		return summary, err
	}
	tx, err := uc.Target.Begin(ctx, command.Target, command.Columns, command.SystemColumns)
	if err != nil {
		return summary, err
	}
	defer func() {
		if resultErr != nil {
			_ = tx.Rollback()
		}
	}()

	scanner := bufio.NewScanner(stream)
	maxLineBytes := uc.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = 10 * 1024 * 1024
	}
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)

	usesHeaderNames := parseRule.HasHeader && hasSourceHeaders(command.Columns)
	headerFound := !usesHeaderNames
	// Index-based formats may contain report titles and multi-line headers. Skip
	// non-matching leading lines until the first complete body record is found.
	skipUntilFirstBody := !usesHeaderNames
	headerIndexes := map[string]int{}
	for scanner.Scan() {
		summary.TotalLines++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.TrimSpace(line) == "" && uc.SkipEmptyLine {
			summary.SkippedRows++
			continue
		}
		whitespaceMode := strings.TrimSpace(parseRule.Delimiter) == ""
		fields := splitInput(line, parseRule.Delimiter, whitespaceMode)

		if !headerFound {
			indexes, ok := matchHeader(fields, command.Columns)
			if !ok {
				summary.SkippedRows++
				continue
			}
			headerIndexes = indexes
			headerFound = true
			continue
		}

		if parseRule.BodyPrefix != "" {
			if len(fields) == 0 || !strings.EqualFold(strings.TrimSpace(fields[0]), parseRule.BodyPrefix) {
				summary.SkippedRows++
				continue
			}
		}
		if parseRule.DataStartIndex > len(fields) {
			summary.ErrorRows++
			if uc.errorLimitReached(summary.ErrorRows) {
				return summary, fmt.Errorf("max error reached at line %d: data_start_index exceeds field count", summary.TotalLines)
			}
			continue
		}
		dataFields := fields[parseRule.DataStartIndex:]
		var values map[string]interface{}
		if whitespaceMode && !usesHeaderNames {
			values, err = mapWhitespaceValues(dataFields, command.Columns)
		} else {
			values, err = mapValues(dataFields, headerIndexes, usesHeaderNames, command.Columns)
		}
		if err != nil {
			if whitespaceMode || skipUntilFirstBody {
				summary.SkippedRows++
				// Report headers often contain no delimiter and are expected to be
				// skipped. Surface diagnostics only for lines that have enough
				// fields to be plausible body records.
				candidateFieldCount := len(fields) - parseRule.DataStartIndex
				if summary.FirstSkipReason == "" && candidateFieldCount >= len(command.Columns) {
					summary.FirstSkipLine = summary.TotalLines
					summary.FirstSkipReason = fmt.Sprintf("field_count=%d: %v", candidateFieldCount, err)
				}
				continue
			}
			summary.ErrorRows++
			if uc.errorLimitReached(summary.ErrorRows) {
				return summary, fmt.Errorf("max error reached at line %d: %w", summary.TotalLines, err)
			}
			continue
		}
		if len(values) == 0 {
			summary.SkippedRows++
			continue
		}
		skipUntilFirstBody = false
		if command.SystemColumns.CreatedAt != "" {
			values[command.SystemColumns.CreatedAt] = time.Now()
		}
		if command.SystemColumns.FileName != "" {
			values[command.SystemColumns.FileName] = command.FileName
		}
		if command.SystemColumns.FileDate != "" {
			values[command.SystemColumns.FileDate] = command.FileDate
		}
		if err := tx.Insert(ctx, values); err != nil {
			return summary, fmt.Errorf("insert line %d: %w", summary.TotalLines, err)
		}
		summary.InsertedRows++
	}
	if err := scanner.Err(); err != nil {
		return summary, err
	}
	if usesHeaderNames && !headerFound {
		return summary, fmt.Errorf("file header does not match column_mapping")
	}
	if err := tx.Commit(); err != nil {
		return summary, err
	}
	return summary, nil
}

func (uc *ParseFileUseCase) errorLimitReached(count int) bool {
	return uc.MaxErrorCount > 0 && count >= uc.MaxErrorCount
}

func validateCommand(command ParseCommand) error {
	if command.RequestID == "" || command.RuleID == "" || command.MinioPath == "" || command.FileName == "" {
		return fmt.Errorf("request_id, rule_id, final_minio_path, and final_file_name are required")
	}
	if command.Target.Schema == "" || command.Target.Table == "" {
		return fmt.Errorf("target table_schema and table_name are required")
	}
	if len(command.Columns) == 0 {
		return fmt.Errorf("column_mapping is required")
	}
	if command.SystemColumns.FileDate != "" && command.FileDate == "" {
		return fmt.Errorf("file_date is required when system file_date column is configured")
	}
	seen := make(map[string]struct{}, len(command.Columns))
	for _, column := range command.Columns {
		if column.TargetColumn == "" || column.DataType == "" {
			return fmt.Errorf("target_column and data_type are required")
		}
		if column.SourceLength < 0 {
			return fmt.Errorf("source_length cannot be negative for %s", column.TargetColumn)
		}
		if column.SourcePattern != "" {
			if _, err := compileSourcePattern(column.SourcePattern); err != nil {
				return fmt.Errorf("invalid source_pattern for %s: %w", column.TargetColumn, err)
			}
		}
		if _, ok := seen[strings.ToLower(column.TargetColumn)]; ok {
			return fmt.Errorf("duplicate target column %q", column.TargetColumn)
		}
		seen[strings.ToLower(column.TargetColumn)] = struct{}{}
	}
	return nil
}

func matchHeader(fields []string, columns []port.ColumnMapping) (map[string]int, bool) {
	available := make(map[string]int, len(fields))
	for index, field := range fields {
		available[strings.ToLower(strings.TrimSpace(field))] = index
	}
	result := make(map[string]int, len(columns))
	for _, column := range columns {
		if column.SourceHeader == "" {
			return nil, false
		}
		index, ok := available[strings.ToLower(strings.TrimSpace(column.SourceHeader))]
		if !ok {
			return nil, false
		}
		result[column.TargetColumn] = index
	}
	return result, true
}

func hasSourceHeaders(columns []port.ColumnMapping) bool {
	if len(columns) == 0 {
		return false
	}
	for _, column := range columns {
		if strings.TrimSpace(column.SourceHeader) == "" {
			return false
		}
	}
	return true
}

func splitInput(line, delimiter string, whitespaceMode bool) []string {
	if whitespaceMode {
		return strings.Fields(line)
	}
	return strings.Split(line, delimiter)
}

func mapValues(fields []string, headerIndexes map[string]int, hasHeader bool, columns []port.ColumnMapping) (map[string]interface{}, error) {
	result := make(map[string]interface{}, len(columns))
	allEmpty := true
	for _, column := range columns {
		index := -1
		if hasHeader {
			index = headerIndexes[column.TargetColumn]
		} else if column.SourceIndex != nil {
			index = *column.SourceIndex
		} else {
			return nil, fmt.Errorf("source_index is required for %s", column.TargetColumn)
		}
		raw := ""
		if index >= 0 && index < len(fields) {
			raw = strings.TrimSpace(fields[index])
		}
		if raw == "" {
			if !column.Nullable {
				return nil, fmt.Errorf("required field %s is empty", column.TargetColumn)
			}
			result[column.TargetColumn] = nil
			continue
		}
		allEmpty = false
		if column.SourceLength > 0 && utf8.RuneCountInString(raw) != column.SourceLength {
			return nil, fmt.Errorf("field %s has length %d, expected %d", column.TargetColumn, utf8.RuneCountInString(raw), column.SourceLength)
		}
		if column.SourcePattern != "" {
			pattern, _ := compileSourcePattern(column.SourcePattern)
			if !pattern.MatchString(raw) {
				return nil, fmt.Errorf("field %s does not match source_pattern %q", column.TargetColumn, column.SourcePattern)
			}
		}
		value, err := castDynamic(raw, column)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", column.TargetColumn, err)
		}
		result[column.TargetColumn] = value
	}
	if allEmpty {
		return nil, nil
	}
	return result, nil
}

// mapWhitespaceValues aligns collapsed whitespace tokens with the schema.
// source_length is treated as an exact length so an omitted nullable field can
// be distinguished from the next field.
func mapWhitespaceValues(tokens []string, columns []port.ColumnMapping) (map[string]interface{}, error) {
	ordered := append([]port.ColumnMapping(nil), columns...)
	for _, column := range ordered {
		if column.SourceIndex == nil {
			return nil, fmt.Errorf("source_index is required for whitespace column %s", column.TargetColumn)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return *ordered[i].SourceIndex < *ordered[j].SourceIndex
	})

	result := make(map[string]interface{}, len(ordered))
	tokenIndex := 0
	allEmpty := true
	for _, column := range ordered {
		if tokenIndex >= len(tokens) {
			if !column.Nullable {
				return nil, fmt.Errorf("required field %s is missing", column.TargetColumn)
			}
			result[column.TargetColumn] = nil
			continue
		}

		raw := strings.TrimSpace(tokens[tokenIndex])
		value, matches := matchWhitespaceToken(raw, column)
		if !matches {
			if !column.Nullable {
				return nil, fmt.Errorf("token %q does not match required field %s", raw, column.TargetColumn)
			}
			result[column.TargetColumn] = nil
			continue
		}
		result[column.TargetColumn] = value
		tokenIndex++
		allEmpty = false
	}
	if tokenIndex != len(tokens) {
		return nil, fmt.Errorf("%d unmatched token(s) remain", len(tokens)-tokenIndex)
	}
	if allEmpty {
		return nil, nil
	}
	return result, nil
}

func matchWhitespaceToken(raw string, column port.ColumnMapping) (interface{}, bool) {
	if column.SourceLength > 0 && utf8.RuneCountInString(raw) != column.SourceLength {
		return nil, false
	}
	if column.SourcePattern != "" {
		pattern, _ := compileSourcePattern(column.SourcePattern)
		if !pattern.MatchString(raw) {
			return nil, false
		}
	}
	value, err := castDynamic(raw, column)
	return value, err == nil
}

var decimalPattern = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)
var simplePattern = regexp.MustCompile(`^(angka|huruf|alfanumerik)=([1-9][0-9]*)$`)

func compileSourcePattern(value string) (*regexp.Regexp, error) {
	trimmed := strings.TrimSpace(value)
	match := simplePattern.FindStringSubmatch(strings.ToLower(trimmed))
	if len(match) == 3 {
		length, err := strconv.Atoi(match[2])
		if err != nil || length <= 0 {
			return nil, fmt.Errorf("invalid pattern length")
		}
		var characterClass string
		switch match[1] {
		case "angka":
			characterClass = "0-9"
		case "huruf":
			characterClass = "A-Za-z"
		case "alfanumerik":
			characterClass = "A-Za-z0-9"
		}
		return regexp.Compile(fmt.Sprintf("^[%s]{%d}$", characterClass, length))
	}
	return regexp.Compile(trimmed)
}

func castDynamic(raw string, column port.ColumnMapping) (interface{}, error) {
	switch strings.ToLower(column.DataType) {
	case "string":
		return raw, nil
	case "integer", "bigint":
		return strconv.ParseInt(raw, 10, 64)
	case "decimal":
		normalized := strings.ReplaceAll(raw, ",", "")
		if !decimalPattern.MatchString(normalized) {
			return nil, fmt.Errorf("invalid decimal %q", raw)
		}
		if column.SourceScale > 0 {
			return shiftDecimal(normalized, column.SourceScale), nil
		}
		return normalized, nil
	case "date":
		layout := goLayout(column.SourceFormat, "2006-01-02")
		parsed, err := time.Parse(layout, raw)
		if err != nil {
			return nil, err
		}
		return parsed, nil
	case "time":
		layout := goLayout(column.SourceFormat, "15:04:05")
		parsed, err := time.Parse(layout, raw)
		if err != nil {
			return nil, err
		}
		return civil.TimeOf(parsed), nil
	case "datetime":
		layout := goLayout(column.SourceFormat, "2006-01-02 15:04:05")
		return time.Parse(layout, raw)
	default:
		return nil, fmt.Errorf("unsupported data type %q", column.DataType)
	}
}

func goLayout(format, fallback string) string {
	if format == "" {
		return fallback
	}
	replacer := strings.NewReplacer("yyyy", "2006", "yy", "06", "MM", "01", "dd", "02", "HH", "15", "mm", "04", "ss", "05")
	return replacer.Replace(format)
}

func shiftDecimal(value string, scale int) string {
	sign := ""
	if value[0] == '-' || value[0] == '+' {
		sign, value = value[:1], value[1:]
	}
	parts := strings.SplitN(value, ".", 2)
	digits := parts[0]
	existingScale := 0
	if len(parts) == 2 {
		digits += parts[1]
		existingScale = len(parts[1])
	}
	totalScale := existingScale + scale
	if len(digits) <= totalScale {
		digits = strings.Repeat("0", totalScale-len(digits)+1) + digits
	}
	point := len(digits) - totalScale
	return sign + digits[:point] + "." + digits[point:]
}
