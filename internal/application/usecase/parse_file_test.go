package usecase

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/golang-sql/civil"

	"parser-engine/internal/application/port"
	"parser-engine/internal/domain/rule"
)

type fakeRuleRepository struct{ value *rule.ParseRule }

func (f fakeRuleRepository) GetActiveRule(string) (*rule.ParseRule, error) { return f.value, nil }

type fakeObjectStore struct{ data string }

func (f fakeObjectStore) OpenObject(context.Context, string, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(f.data)), nil
}

type fakeDynamicTarget struct{ tx *fakeTargetTransaction }

func (f fakeDynamicTarget) EnsureTable(context.Context, port.TargetTable, []port.ColumnMapping, port.SystemColumns) error {
	return nil
}
func (f fakeDynamicTarget) Begin(context.Context, port.TargetTable, []port.ColumnMapping, port.SystemColumns) (port.TargetTransaction, error) {
	return f.tx, nil
}

type fakeTargetTransaction struct {
	rows       []map[string]interface{}
	committed  bool
	rolledBack bool
}

func (f *fakeTargetTransaction) Insert(_ context.Context, values map[string]interface{}) error {
	copy := make(map[string]interface{}, len(values))
	for key, value := range values {
		copy[key] = value
	}
	f.rows = append(f.rows, copy)
	return nil
}
func (f *fakeTargetTransaction) Commit() error   { f.committed = true; return nil }
func (f *fakeTargetTransaction) Rollback() error { f.rolledBack = true; return nil }

func intPointer(value int) *int { return &value }

func TestParseNoHeaderQRISTAP(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "QRIS_TAP", Delimiter: "|", BodyPrefix: "DH", DataStartIndex: 1, Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "RH|ignored\nDH|TERM01|20261208|153045|10000\nRT|ignored\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-1", RuleID: "QRIS_TAP", MinioPath: "path", FileName: "file.txt", FileDate: "2026-12-08",
		Target:        port.TargetTable{ConnectionKey: "RECON", Schema: "dbo", Table: "target"},
		SystemColumns: port.SystemColumns{FileName: "FileName", FileDate: "FileDate"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), TargetColumn: "terminal_id", DataType: "string"},
			{SourceIndex: intPointer(1), TargetColumn: "transaction_date", DataType: "date", SourceFormat: "yyyyMMdd"},
			{SourceIndex: intPointer(2), TargetColumn: "transaction_time", DataType: "time", SourceFormat: "HHmmss"},
			{SourceIndex: intPointer(3), TargetColumn: "transaction_amount", DataType: "decimal", SourceScale: 2},
		},
	}
	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || summary.SkippedRows != 2 || !tx.committed || tx.rolledBack {
		t.Fatalf("unexpected result: summary=%+v tx=%+v", summary, tx)
	}
	if got := tx.rows[0]["transaction_amount"]; got != "100.00" {
		t.Fatalf("transaction_amount = %v, want 100.00", got)
	}
	if tx.rows[0]["FileName"] != "file.txt" || tx.rows[0]["FileDate"] != "2026-12-08" {
		t.Fatalf("system columns = %+v", tx.rows[0])
	}
}

func TestParseFindsHeaderFromMapping(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "HEADER", HasHeader: true, Delimiter: "|", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "report title\nNAME|CODE\nBudi|C01\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-2", RuleID: "HEADER", MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{ConnectionKey: "REPORTING", Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceHeader: "CODE", TargetColumn: "code", DataType: "string"},
			{SourceHeader: "NAME", TargetColumn: "name", DataType: "string"},
		},
	}
	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || tx.rows[0]["code"] != "C01" || tx.rows[0]["name"] != "Budi" {
		t.Fatalf("unexpected result: summary=%+v rows=%+v", summary, tx.rows)
	}
}

func TestParseAppliesConfiguredHeaderFooterSkipAndTextQualifier(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "DELIMITED", Delimiter: "|", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "REPORT HEADER\n\"A\"|\"1\"\n\"B\"|\"2\"\nREPORT FOOTER\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true,
	}
	command := ParseCommand{
		RequestID: "request-skip", RuleID: parseRule.ID, MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string"},
			{SourceIndex: intPointer(1), TargetColumn: "value", DataType: "integer"},
		},
		HeaderRowSkip: 1,
		FooterRowSkip: 1,
		TextQualifier: `"`,
	}
	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.TotalLines != 4 || summary.InsertedRows != 2 || summary.SkippedRows != 2 {
		t.Fatalf("summary = %+v", summary)
	}
	if tx.rows[0]["code"] != "A" || tx.rows[0]["value"] != int64(1) {
		t.Fatalf("first row = %+v", tx.rows[0])
	}
}

func TestParseWhitespaceInfersMissingNullableField(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "SPACE", HasHeader: true, Delimiter: " ", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "NOMOR CHANNEL KODE\nREFERENSI TYPE BANK\n123456789012       008\n123456789013 EDC\nTOTAL TRANSAKSI = 2\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-3", RuleID: "SPACE", MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), SourceLength: 12, TargetColumn: "reference_number", DataType: "integer"},
			{SourceIndex: intPointer(1), SourceLength: 3, SourcePattern: "huruf=3", TargetColumn: "channel_type", DataType: "string", Nullable: true},
			{SourceIndex: intPointer(2), SourceLength: 3, SourcePattern: "angka=3", TargetColumn: "bank_code", DataType: "string", Nullable: true},
		},
	}
	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 2 || summary.SkippedRows != 3 || summary.ErrorRows != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if tx.rows[0]["channel_type"] != nil || tx.rows[0]["bank_code"] != "008" {
		t.Fatalf("row = %+v", tx.rows[0])
	}
	if tx.rows[1]["channel_type"] != "EDC" || tx.rows[1]["bank_code"] != nil {
		t.Fatalf("row = %+v", tx.rows[1])
	}
}

func TestParseWhitespaceSkipsUnknownTokensWhileMatchingSchemaOrder(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "SPACE_SEQUENCE", Delimiter: " ", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "2005 babi 99 X domba 0092 fuyu\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-sequence", RuleID: parseRule.ID, MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), SourceLength: 4, SourcePattern: "angka=4", TargetColumn: "A", DataType: "string"},
			{SourceIndex: intPointer(1), SourceLength: 2, SourcePattern: "angka=2", TargetColumn: "B", DataType: "string"},
			{SourceIndex: intPointer(2), SourceLength: 1, SourcePattern: "huruf=1", TargetColumn: "C", DataType: "string"},
			{SourceIndex: intPointer(3), SourceLength: 5, SourcePattern: "huruf=5", TargetColumn: "D", DataType: "string"},
			{SourceIndex: intPointer(4), SourceLength: 4, SourcePattern: "angka=4", TargetColumn: "E", DataType: "string"},
			{SourceIndex: intPointer(5), SourceLength: 4, SourcePattern: "huruf=4", TargetColumn: "F", DataType: "string"},
		},
	}

	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || summary.SkippedRows != 0 || summary.ErrorRows != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	want := map[string]interface{}{"A": "2005", "B": "99", "C": "X", "D": "domba", "E": "0092", "F": "fuyu"}
	for column, expected := range want {
		if got := tx.rows[0][column]; got != expected {
			t.Fatalf("row[%s] = %v, want %v; row=%+v", column, got, expected, tx.rows[0])
		}
	}
}

func TestParseWhitespaceFirstFieldMismatchIsOrdinarySkip(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "SPACE_REPORT", Delimiter: " ", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC: NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "NOTE: TRANSACTIONS MARKED WITH A STAR ARE COUNTED BUT NOT ADDED\n" +
			"ALTATMB2 900276 / 000537\n"},
		Target: fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-report", RuleID: parseRule.ID, MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), SourceLength: 8, SourcePattern: "alfanumerik=8", TargetColumn: "terminal_no", DataType: "string"},
			{SourceIndex: intPointer(1), SourceLength: 6, SourcePattern: "angka=6", TargetColumn: "trace_acquirer", DataType: "string"},
			{SourceIndex: intPointer(2), SourceLength: 6, SourcePattern: "angka=6", TargetColumn: "trace_switching", DataType: "string"},
		},
	}

	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || summary.SkippedRows != 1 || summary.FirstSkipReason != "" {
		t.Fatalf("summary = %+v", summary)
	}
	if tx.rows[0]["trace_switching"] != "000537" {
		t.Fatalf("row = %+v", tx.rows[0])
	}
}

func TestParseWhitespaceJoinsTwoSourceIndexesIntoOneColumn(t *testing.T) {
	parseRule := &rule.ParseRule{ID: "SPACE_JOIN", Delimiter: " ", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: "ALTATMB2 PMT CA 7807202213060012\n"},
		Target:      fakeDynamicTarget{tx: tx}, SkipEmptyLine: true, MaxErrorCount: 1,
	}
	command := ParseCommand{
		RequestID: "request-join", RuleID: parseRule.ID, MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), SourceLength: 8, SourcePattern: "alfanumerik=8", TargetColumn: "terminal_no", DataType: "string"},
			{SourceIndex: intPointer(1), SourceJoiner: "2", SourceLength: 6, SourcePattern: "huruf=6", TargetColumn: "transaction_type", DataType: "string"},
			{SourceIndex: intPointer(3), SourceLength: 16, SourcePattern: "angka=16", TargetColumn: "destination_account", DataType: "string"},
		},
	}

	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || summary.SkippedRows != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if got := tx.rows[0]["transaction_type"]; got != "PMT CA" {
		t.Fatalf("transaction_type = %v, want PMT CA; row=%+v", got, tx.rows[0])
	}
	if got := tx.rows[0]["destination_account"]; got != "7807202213060012" {
		t.Fatalf("destination_account = %v; row=%+v", got, tx.rows[0])
	}
}

func TestValidateCommandRejectsMappedSourceJoinerIndex(t *testing.T) {
	command := ParseCommand{
		RequestID: "request-invalid-join", RuleID: "SPACE_JOIN", MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), SourceJoiner: "1", TargetColumn: "combined", DataType: "string"},
			{SourceIndex: intPointer(1), TargetColumn: "duplicate_part", DataType: "string"},
		},
	}

	err := validateCommand(command)
	if err == nil || !strings.Contains(err.Error(), "source_joiner index 1") {
		t.Fatalf("validateCommand() error = %v", err)
	}
}

func TestCastDynamicDecimalRemovesThousandsSeparator(t *testing.T) {
	value, err := castDynamic("100,000", port.ColumnMapping{DataType: "decimal"})
	if err != nil {
		t.Fatalf("castDynamic() error = %v", err)
	}
	if value != "100000" {
		t.Fatalf("castDynamic() = %v, want 100000", value)
	}
}

func TestCastDynamicTimeUsesSQLServerTimeType(t *testing.T) {
	value, err := castDynamic("165733", port.ColumnMapping{DataType: "time", SourceFormat: "HHmmss"})
	if err != nil {
		t.Fatalf("castDynamic() error = %v", err)
	}
	parsed, ok := value.(civil.Time)
	if !ok {
		t.Fatalf("castDynamic() type = %T, want civil.Time", value)
	}
	if parsed.Hour != 16 || parsed.Minute != 57 || parsed.Second != 33 {
		t.Fatalf("castDynamic() = %+v, want 16:57:33", parsed)
	}
}

func TestParseSemicolon26Fields(t *testing.T) {
	line := "0210;231000;61;000000;0451000081382703475;260901;113749;001055125314;500352550994;BRI;BSM;memet2024                               ;99000000002;260901;113750;360;1000000;0000000081709604;260907;3;6012;0;0;0;0;1000000\n"
	parseRule := &rule.ParseRule{ID: "SEMICOLON_26_FIELDS", Delimiter: ";", Active: true}
	tx := &fakeTargetTransaction{}
	uc := &ParseFileUseCase{
		LoadRuleUC:  NewLoadRuleUseCase(fakeRuleRepository{value: parseRule}),
		ObjectStore: fakeObjectStore{data: line}, Target: fakeDynamicTarget{tx: tx},
		SkipEmptyLine: true, MaxErrorCount: 1,
	}
	lengths := []int{4, 6, 2, 6, 19, 6, 6, 12, 12, 3, 3, 0, 11, 6, 6, 3, 0, 16, 6, 1, 4, 0, 0, 0, 0, 0}
	patterns := []string{"angka=4", "angka=6", "angka=2", "angka=6", "angka=19", "angka=6", "angka=6", "angka=12", "angka=12", "huruf=3", "huruf=3", "", "angka=11", "angka=6", "angka=6", "angka=3", "", "angka=16", "angka=6", "angka=1", "angka=4", "", "", "", "", ""}
	columns := make([]port.ColumnMapping, 26)
	for index := range columns {
		columns[index] = port.ColumnMapping{
			SourceIndex: intPointer(index), SourceLength: lengths[index], SourcePattern: patterns[index],
			TargetColumn: fmt.Sprintf("FIELD_%02d", index+1), DataType: "string", Nullable: true,
		}
	}
	for _, index := range []int{5, 13, 18} {
		columns[index].DataType, columns[index].SourceFormat = "date", "yyMMdd"
	}
	for _, index := range []int{6, 14} {
		columns[index].DataType, columns[index].SourceFormat = "time", "HHmmss"
	}
	for _, index := range []int{16, 21, 22, 23, 24, 25} {
		columns[index].DataType = "decimal"
	}
	command := ParseCommand{
		RequestID: "request-26", RuleID: parseRule.ID, MinioPath: "path", FileName: "file.txt",
		Target: port.TargetTable{Schema: "dbo", Table: "target"}, Columns: columns,
	}
	summary, err := uc.Execute(context.Background(), command)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if summary.InsertedRows != 1 || summary.SkippedRows != 0 {
		t.Fatalf("summary = %+v", summary)
	}
}
