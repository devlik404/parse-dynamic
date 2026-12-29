package rulemapping

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONLoaderLoadsRuleMapping(t *testing.T) {
	directory := t.TempDir()
	content := `{
  "rule_id": "QRIS_TAP",
  "target": {
    "connection_key": "ALTO",
    "table_schema": "dbo",
    "table_name": "ignored_by_worker",
    "create_if_not_exists": true
  },
  "system_columns": {"created_at": "created_at"},
  "column_mapping": [{
    "source_index": 0,
    "source_length": 8,
    "source_pattern": "alfanumerik=8",
    "target_column": "terminal_no",
    "data_type": "string",
    "length": 8,
    "nullable": false
  }]
}`
	if err := os.WriteFile(filepath.Join(directory, "QRIS_TAP.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	loader, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := loader.Load("QRIS_TAP")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if mapping.Target.ConnectionKey != "ALTO" || mapping.Target.Schema != "dbo" || len(mapping.Columns) != 1 {
		t.Fatalf("mapping = %+v", mapping)
	}
	if mapping.Columns[0].SourceIndex == nil || *mapping.Columns[0].SourceIndex != 0 {
		t.Fatalf("source_index = %v", mapping.Columns[0].SourceIndex)
	}
}

func TestJSONLoaderRejectsUnknownField(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "RULE.json"), []byte(`{"rule_id":"RULE","unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loader, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	_, err = loader.Load("RULE")
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestJSONLoaderRejectsUnsafeRuleID(t *testing.T) {
	loader, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = loader.Load("../RULE")
	if err == nil || !strings.Contains(err.Error(), "invalid rule_id") {
		t.Fatalf("Load() error = %v", err)
	}
}
