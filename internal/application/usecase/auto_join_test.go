package usecase

import (
	"context"
	"strings"
	"testing"

	"parser-engine/internal/application/port"
	"parser-engine/internal/domain/rule"
	"parser-engine/internal/infrastructure/rulemapping"
)

func parseBilateral(t *testing.T, data string) []map[string]interface{} {
	t.Helper()
	loader, err := rulemapping.New("../../../config/rules")
	if err != nil {
		t.Fatal(err)
	}
	m, err := loader.Load("BILATERAL_NETTING_ANTAR_BANK")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Columns) != 7 {
		t.Fatalf("expected seven columns, got %d", len(m.Columns))
	}
	tx := &fakeTargetTransaction{}
	uc := ParseFileUseCase{
		LoadRuleUC: NewLoadRuleUseCase(fakeRuleRepository{value: &rule.ParseRule{ID: m.RuleID, Delimiter: " ", Active: true}}),
		Target:     fakeDynamicTarget{tx: tx}, ObjectStore: fakeObjectStore{data: data}, SkipEmptyLine: true,
	}
	m.Target.Table = "bilateral"
	s, err := uc.Execute(context.Background(), ParseCommand{RequestID: "test", RuleID: m.RuleID, MinioPath: ".", FileName: "report", Target: m.Target, Columns: m.Columns, SystemColumns: m.SystemColumns})
	if err != nil || s.ErrorRows != 0 || !tx.committed {
		t.Fatalf("summary=%+v err=%v", s, err)
	}
	return tx.rows
}

func TestBilateralAutoJoin(t *testing.T) {
	rows := parseBilateral(t, "No. Snd Bank Nama Bank\n1 009 BNI 0.00 0.00 0.00 0.00\n2 922 Bank   Sleman qq BDI 1,200.00 23.45 -6.00 7.89\n3 960003 0.00 0.00 0.00 0.00\n")
	if len(rows) != 2 || rows[0]["nama_bank"] != "BNI" || rows[0]["sandi_bank"] != "009" {
		t.Fatal(rows)
	}
	for key, want := range map[string]string{"nama_bank": "Bank Sleman qq BDI", "gross_kewajiban": "1200.00", "gross_hak": "23.45", "net_kewajiban": "-6.00", "net_hak": "7.89"} {
		if rows[1][key] != want {
			t.Fatalf("%s: got %v want %s", key, rows[1][key], want)
		}
	}
}

func TestAutoJoinOptionalAndTrailing(t *testing.T) {
	cols := []port.ColumnMapping{
		{SourceIndex: intPointer(0), TargetColumn: "id", DataType: "integer"},
		{SourceIndex: intPointer(1), TargetColumn: "name", DataType: "string", SourceJoiner: "auto", Nullable: true},
		{SourceIndex: intPointer(2), TargetColumn: "amount", DataType: "integer"},
		{SourceIndex: intPointer(3), TargetColumn: "notes", DataType: "string", SourceJoiner: "auto"},
	}
	row, _, err := mapWhitespaceValues(strings.Fields("1 500 FROM BANK NOBU"), cols)
	if err != nil || row["name"] != nil || row["amount"] != int64(500) || row["notes"] != "FROM BANK NOBU" {
		t.Fatalf("row=%v err=%v", row, err)
	}
}
