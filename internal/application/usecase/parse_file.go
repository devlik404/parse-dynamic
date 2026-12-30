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
	HeaderRowSkip int
	FooterRowSkip int
	TextQualifier string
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
	if parseRule.HasHeader && hasSourceHeaders(command.Columns) {
		for _, column := range command.Columns {
			if autoJoin(column) {
				return summary, fmt.Errorf("source_joiner auto requires index-based whitespace mapping")
			}
		}
	}
	if strings.TrimSpace(parseRule.Delimiter) != "" {
		for _, column := range command.Columns {
			if strings.TrimSpace(column.SourceJoiner) != "" {
				return summary, fmt.Errorf("source_joiner is supported only for whitespace delimiter")
			}
		}
	}
	if uc.ObjectStore == nil || uc.Target == nil {
		return summary, fmt.Errorf("parser dependencies are not configured")
	}

	stream, err := uc.ObjectStore.OpenObject(ctx, command.MinioPath, command.FileName)
	if err != nil {
		return summary, fmt.Errorf("open source object: %w", err)
	}
	streamClosed := false
	defer func() {
		if !streamClosed {
			_ = stream.Close()
		}
	}()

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
	type pendingLine struct {
		number int
		text   string
	}
	pendingFooter := make([]pendingLine, 0, command.FooterRowSkip+1)
	processLine := func(line string, lineNumber int) error {
		if strings.TrimSpace(line) == "" && uc.SkipEmptyLine {
			summary.SkippedRows++
			return nil
		}
		whitespaceMode := strings.TrimSpace(parseRule.Delimiter) == ""
		fields := splitInput(line, parseRule.Delimiter, whitespaceMode)
		fields = stripTextQualifier(fields, command.TextQualifier)

		if !headerFound {
			indexes, ok := matchHeader(fields, command.Columns)
			if !ok {
				summary.SkippedRows++
				return nil
			}
			headerIndexes = indexes
			headerFound = true
			return nil
		}

		if parseRule.BodyPrefix != "" {
			if len(fields) == 0 || !strings.EqualFold(strings.TrimSpace(fields[0]), parseRule.BodyPrefix) {
				summary.SkippedRows++
				return nil
			}
		}
		if parseRule.DataStartIndex > len(fields) {
			summary.ErrorRows++
			if uc.errorLimitReached(summary.ErrorRows) {
				return fmt.Errorf("max error reached at line %d: data_start_index exceeds field count", lineNumber)
			}
			return nil
		}
		dataFields := fields[parseRule.DataStartIndex:]
		var values map[string]interface{}
		bodyCandidate := true
		if whitespaceMode && !usesHeaderNames {
			values, bodyCandidate, err = mapWhitespaceValues(dataFields, command.Columns)
		} else {
			values, err = mapValues(dataFields, headerIndexes, usesHeaderNames, command.Columns)
		}
		if err != nil {
			if whitespaceMode {
				summary.SkippedRows++
				// A line becomes a body candidate only after its first token matches
				// the first schema field. Report titles, headers, totals, and notes
				// therefore remain ordinary skipped lines without a misleading
				// first_skip_reason.
				if bodyCandidate && summary.FirstSkipReason == "" {
					summary.FirstSkipLine = lineNumber
					summary.FirstSkipReason = err.Error()
				}
				return nil
			}
			if skipUntilFirstBody {
				summary.SkippedRows++
				return nil
			}
			summary.ErrorRows++
			if uc.errorLimitReached(summary.ErrorRows) {
				return fmt.Errorf("max error reached at line %d: %w", lineNumber, err)
			}
			return nil
		}
		if len(values) == 0 {
			summary.SkippedRows++
			return nil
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
			return fmt.Errorf("insert line %d: %w", lineNumber, err)
		}
		summary.InsertedRows++
		return nil
	}

	for scanner.Scan() {
		summary.TotalLines++
		line := pendingLine{number: summary.TotalLines, text: strings.TrimSuffix(scanner.Text(), "\r")}
		if summary.TotalLines <= command.HeaderRowSkip {
			summary.SkippedRows++
			continue
		}
		pendingFooter = append(pendingFooter, line)
		if len(pendingFooter) <= command.FooterRowSkip {
			continue
		}
		current := pendingFooter[0]
		pendingFooter = pendingFooter[1:]
		if err := processLine(current.text, current.number); err != nil {
			return summary, err
		}
	}
	if err := scanner.Err(); err != nil {
		return summary, err
	}
	if err := stream.Close(); err != nil {
		return summary, fmt.Errorf("close source object: %w", err)
	}
	streamClosed = true
	summary.SkippedRows += len(pendingFooter)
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
		return fmt.Errorf("request_id, rule_id, source path, and file name are required")
	}
	if command.Target.Schema == "" || command.Target.Table == "" {
		return fmt.Errorf("target table_schema and table_name are required")
	}
	if len(command.Columns) == 0 {
		return fmt.Errorf("column_mapping is required")
	}
	if command.HeaderRowSkip < 0 || command.FooterRowSkip < 0 {
		return fmt.Errorf("header_row_skip and footer_row_skip cannot be negative")
	}
	if command.SystemColumns.FileDate != "" && command.FileDate == "" {
		return fmt.Errorf("file_date is required when system file_date column is configured")
	}
	seen := make(map[string]struct{}, len(command.Columns))
	sourceIndexes := make(map[int]string, len(command.Columns))
	for _, column := range command.Columns {
		if column.TargetColumn == "" || column.DataType == "" {
			return fmt.Errorf("target_column and data_type are required")
		}
		if column.SourceLength < 0 {
			return fmt.Errorf("source_length cannot be negative for %s", column.TargetColumn)
		}
		if column.SourceIndex != nil {
			if *column.SourceIndex < 0 {
				return fmt.Errorf("source_index cannot be negative for %s", column.TargetColumn)
			}
			if previous, exists := sourceIndexes[*column.SourceIndex]; exists {
				return fmt.Errorf("source_index %d is used by both %s and %s", *column.SourceIndex, previous, column.TargetColumn)
			}
			sourceIndexes[*column.SourceIndex] = column.TargetColumn
		}
		if _, _, err := sourceJoinIndex(column); err != nil {
			return err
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
	for _, column := range command.Columns {
		if autoJoin(column) {
			var next *port.ColumnMapping
			for i := range command.Columns {
				c := &command.Columns[i]
				if c.SourceIndex == nil {
					return fmt.Errorf("source_joiner auto requires source_index on all columns")
				}
				if *c.SourceIndex > *column.SourceIndex && (next == nil || *c.SourceIndex < *next.SourceIndex) {
					next = c
				}
			}
			if next != nil && autoJoin(*next) {
				return fmt.Errorf("adjacent source_joiner auto columns %s and %s have no boundary", column.TargetColumn, next.TargetColumn)
			}
		}
		joinIndex, joins, _ := sourceJoinIndex(column)
		if !joins {
			continue
		}
		if target, exists := sourceIndexes[joinIndex]; exists {
			return fmt.Errorf("source_joiner index %d for %s is also mapped by %s", joinIndex, column.TargetColumn, target)
		}
	}
	return nil
}

func autoJoin(column port.ColumnMapping) bool {
	return strings.EqualFold(strings.TrimSpace(column.SourceJoiner), "auto")
}

func sourceJoinIndex(column port.ColumnMapping) (int, bool, error) {
	raw := strings.TrimSpace(column.SourceJoiner)
	if raw == "" {
		return 0, false, nil
	}
	if column.SourceIndex == nil {
		return 0, false, fmt.Errorf("source_index is required when source_joiner is set for %s", column.TargetColumn)
	}
	if autoJoin(column) {
		if !strings.EqualFold(column.DataType, "string") {
			return 0, false, fmt.Errorf("source_joiner auto requires string data_type for %s", column.TargetColumn)
		}
		return 0, false, nil
	}
	index, err := strconv.Atoi(raw)
	if err != nil || index < 0 {
		return 0, false, fmt.Errorf("source_joiner must be a non-negative source index for %s", column.TargetColumn)
	}
	if index != *column.SourceIndex+1 {
		return 0, false, fmt.Errorf("source_joiner for %s must be the next source index %d", column.TargetColumn, *column.SourceIndex+1)
	}
	return index, true, nil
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

func stripTextQualifier(fields []string, qualifier string) []string {
	qualifier = strings.TrimSpace(qualifier)
	if qualifier == "" {
		return fields
	}
	for index, field := range fields {
		trimmed := strings.TrimSpace(field)
		if strings.HasPrefix(trimmed, qualifier) && strings.HasSuffix(trimmed, qualifier) && len(trimmed) >= len(qualifier)*2 {
			trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, qualifier), qualifier)
		}
		fields[index] = trimmed
	}
	return fields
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

// mapWhitespaceValues matches collapsed whitespace tokens against the logical
// schema order. SourceIndex orders schema fields; it is not an absolute raw
// token position. The first field anchors a body row. After that, unknown
// tokens are skipped while the parser searches forward for the current field.
//
// The returned boolean reports whether the first field matched, allowing the
// caller to distinguish ordinary report/header lines from malformed body rows.
func mapWhitespaceValues(tokens []string, columns []port.ColumnMapping) (map[string]interface{}, bool, error) {
	ordered := append([]port.ColumnMapping(nil), columns...)
	for _, column := range ordered {
		if column.SourceIndex == nil {
			return nil, false, fmt.Errorf("source_index is required for whitespace column %s", column.TargetColumn)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return *ordered[i].SourceIndex < *ordered[j].SourceIndex
	})

	if len(tokens) == 0 || len(ordered) == 0 {
		return nil, false, nil
	}

	result := make(map[string]interface{}, len(ordered))
	firstValue, firstConsumed, firstMatches := matchWhitespaceField(tokens, 0, ordered)
	if !firstMatches {
		return nil, false, nil
	}
	result[ordered[0].TargetColumn] = firstValue
	tokenIndex := firstConsumed

	for columnIndex := 1; columnIndex < len(ordered); columnIndex++ {
		column := ordered[columnIndex]
		matched := false

		for tokenIndex < len(tokens) {
			value, consumed, matches := matchWhitespaceField(tokens, tokenIndex, ordered[columnIndex:])
			if matches {
				result[column.TargetColumn] = value
				tokenIndex += consumed
				matched = true
				break
			}

			// A nullable field is absent when the current token already matches
			// a later schema field. Preserve the token so that later field can
			// consume it. Otherwise the token is unrelated and may be skipped.
			if column.Nullable && matchesAnyWhitespaceColumn(tokens, tokenIndex, ordered[columnIndex+1:]) {
				result[column.TargetColumn] = nil
				matched = true
				break
			}
			// Never silently drop leading words from an invalid joined value.
			if autoJoin(column) {
				return nil, true, fmt.Errorf("invalid joined field %s", column.TargetColumn)
			}
			tokenIndex++
		}

		if matched {
			continue
		}
		if column.Nullable {
			result[column.TargetColumn] = nil
			continue
		}
		return nil, true, fmt.Errorf("required field %s was not found", column.TargetColumn)
	}

	return result, true, nil
}

func matchesAnyWhitespaceColumn(tokens []string, tokenIndex int, columns []port.ColumnMapping) bool {
	for i := range columns {
		if _, _, matches := matchWhitespaceField(tokens, tokenIndex, columns[i:]); matches {
			return true
		}
	}
	return false
}

func matchWhitespaceField(tokens []string, start int, columns []port.ColumnMapping) (interface{}, int, bool) {
	column := columns[0]
	if !autoJoin(column) {
		return matchWhitespaceTokens(tokens, start, column)
	}
	end := len(tokens)
	if len(columns) > 1 {
		for i := start; i < len(tokens); i++ {
			if _, _, ok := matchWhitespaceTokens(tokens, i, columns[1]); ok {
				end = i
				break
			}
		}
	}
	if end == start {
		return nil, 0, false
	}
	raw := strings.Join(tokens[start:end], " ")
	value, ok := matchWhitespaceToken(raw, column)
	return value, end - start, ok
}

func matchWhitespaceTokens(tokens []string, tokenIndex int, column port.ColumnMapping) (interface{}, int, bool) {
	if tokenIndex < 0 || tokenIndex >= len(tokens) {
		return nil, 0, false
	}
	raw := strings.TrimSpace(tokens[tokenIndex])
	consumed := 1
	if strings.TrimSpace(column.SourceJoiner) != "" {
		if tokenIndex+1 >= len(tokens) {
			return nil, 0, false
		}
		raw += " " + strings.TrimSpace(tokens[tokenIndex+1])
		consumed = 2
	}
	value, matches := matchWhitespaceToken(raw, column)
	return value, consumed, matches
}

func matchWhitespaceToken(raw string, column port.ColumnMapping) (interface{}, bool) {
	if column.SourceLength > 0 && utf8.RuneCountInString(raw) != column.SourceLength {
		return nil, false
	}
	if column.SourcePattern != "" {
		pattern, _ := compileSourcePattern(column.SourcePattern)
		if !pattern.MatchString(raw) && !joinedSimplePatternMatches(raw, column) {
			return nil, false
		}
	}
	value, err := castDynamic(raw, column)
	return value, err == nil
}

// For a joined field, a friendly pattern such as huruf=6 counts the inserted
// space in the total length while validating all non-space characters as the
// requested class. Thus PMT + CA becomes "PMT CA" and matches huruf=6.
func joinedSimplePatternMatches(raw string, column port.ColumnMapping) bool {
	if strings.TrimSpace(column.SourceJoiner) == "" {
		return false
	}
	match := simplePattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(column.SourcePattern)))
	if len(match) != 3 {
		return false
	}
	expectedLength, err := strconv.Atoi(match[2])
	if err != nil || utf8.RuneCountInString(raw) != expectedLength {
		return false
	}
	for _, character := range raw {
		if character == ' ' {
			continue
		}
		switch match[1] {
		case "angka":
			if character < '0' || character > '9' {
				return false
			}
		case "huruf":
			if (character < 'A' || character > 'Z') && (character < 'a' || character > 'z') {
				return false
			}
		case "alfanumerik":
			if (character < '0' || character > '9') && (character < 'A' || character > 'Z') && (character < 'a' || character > 'z') {
				return false
			}
		}
	}
	return true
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
