package rulemapping

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"parser-engine/internal/application/port"
)

const maxMappingBytes = 2 * 1024 * 1024

var ruleIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type JSONLoader struct {
	directory string
}

func New(directory string) (*JSONLoader, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return nil, fmt.Errorf("WORKER_MAPPING_DIR is required")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return nil, fmt.Errorf("resolve mapping directory: %w", err)
	}
	return &JSONLoader{directory: filepath.Clean(absolute)}, nil
}

func (l *JSONLoader) Load(ruleID string) (*port.WorkerMapping, error) {
	ruleID = strings.TrimSpace(ruleID)
	if !ruleIDPattern.MatchString(ruleID) {
		return nil, fmt.Errorf("invalid rule_id %q for mapping filename", ruleID)
	}

	file, err := os.Open(filepath.Join(l.directory, ruleID+".json"))
	if err != nil {
		return nil, fmt.Errorf("open mapping for rule %q: %w", ruleID, err)
	}
	defer file.Close()

	decoder := json.NewDecoder(io.LimitReader(file, maxMappingBytes+1))
	decoder.DisallowUnknownFields()
	var mapping port.WorkerMapping
	if err := decoder.Decode(&mapping); err != nil {
		return nil, fmt.Errorf("decode mapping for rule %q: %w", ruleID, err)
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("mapping for rule %q contains more than one JSON value", ruleID)
		}
		return nil, fmt.Errorf("decode mapping for rule %q: %w", ruleID, err)
	}
	if mapping.RuleID == "" {
		mapping.RuleID = ruleID
	}
	if !strings.EqualFold(mapping.RuleID, ruleID) {
		return nil, fmt.Errorf("mapping rule_id %q does not match requested rule %q", mapping.RuleID, ruleID)
	}
	return &mapping, nil
}
