package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"parser-engine/internal/application/port"
	"parser-engine/internal/domain/rule"
)

type WorkerConfig struct {
	Modul        string
	SubModul     string
	Entity       string
	PollInterval time.Duration
}

type WorkerResult struct {
	ActivityNo int64
	Filename   string
	FileDate   string
	Summary    ParseSummary
}

type Worker struct {
	Repository    port.WorkerRepository
	MappingLoader port.WorkerMappingLoader
	LocalSource   port.ObjectStore
	Parser        *ParseFileUseCase
	Config        WorkerConfig
	OnError       func(error)
	OnSuccess     func(*WorkerResult)
}

func (w *Worker) Run(ctx context.Context) error {
	if err := w.validate(); err != nil {
		return err
	}
	for {
		result, processed, err := w.RunOnce(ctx)
		if err != nil && w.OnError != nil {
			w.OnError(err)
		}
		if err == nil && processed && w.OnSuccess != nil {
			w.OnSuccess(result)
		}

		timer := time.NewTimer(w.Config.PollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil
		case <-timer.C:
		}
	}
}

func (w *Worker) RunOnce(ctx context.Context) (*WorkerResult, bool, error) {
	if err := w.validate(); err != nil {
		return nil, false, err
	}
	activity, err := w.Repository.FindPendingActivity(ctx, w.Config.Modul, w.Config.SubModul, w.Config.Entity)
	if errors.Is(err, port.ErrNoPendingActivity) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find pending LogActivity: %w", err)
	}
	if activity == nil {
		return nil, false, fmt.Errorf("find pending LogActivity returned no activity")
	}
	jobConfig, err := w.Repository.LoadJobConfig(ctx, w.Config.Modul, w.Config.SubModul, w.Config.Entity)
	if err != nil {
		return nil, true, fmt.Errorf("load local parse parameters: %w", err)
	}
	if jobConfig == nil {
		return nil, true, fmt.Errorf("load local parse parameters returned no configuration")
	}
	if jobConfig.IsFixedCol {
		return nil, true, fmt.Errorf("IsFixedCol=1 is not supported by column_mapping without character start positions")
	}
	mapping, err := w.MappingLoader.Load(jobConfig.Rule.ID)
	if err != nil {
		return nil, true, fmt.Errorf("load JSON mapping: %w", err)
	}
	if mapping == nil {
		return nil, true, fmt.Errorf("load JSON mapping returned no mapping")
	}
	if len(mapping.Columns) == 0 {
		return nil, true, fmt.Errorf("JSON mapping column_mapping is empty")
	}

	fileDate := activity.DataDate.AddDate(0, 0, jobConfig.FilenameDateAdd)
	filename, err := renderFilename(jobConfig.Filename, fileDate)
	if err != nil {
		return nil, true, fmt.Errorf("render Filename for activity %d: %w", activity.No, err)
	}
	if strings.TrimSpace(jobConfig.TableDestination) == "" {
		return nil, true, fmt.Errorf("TableDestination is empty")
	}

	parser := *w.Parser
	parser.ObjectStore = w.LocalSource
	parser.LoadRuleUC = NewLoadRuleUseCase(fixedRuleRepository{value: &jobConfig.Rule})
	target := mapping.Target
	target.Table = strings.TrimSpace(jobConfig.TableDestination)
	// Scheduled jobs may only write to an existing table. Table creation stays
	// available for the explicit HTTP flow, but is never enabled by JSON here.
	system := mapping.SystemColumns
	system.FileName = strings.TrimSpace(jobConfig.FieldFilename)
	system.FileDate = strings.TrimSpace(jobConfig.FieldFiledate)
	sourcePath, err := renderFilename(strings.TrimSpace(jobConfig.LocalPath), fileDate)
	if err != nil {
		return nil, true, fmt.Errorf("resolve ParamParseFile.LocalPath for activity %d: %w", activity.No, err)
	}

	summary, err := parser.Execute(ctx, ParseCommand{
		RequestID:     fmt.Sprintf("WORKER-%d", activity.No),
		RuleID:        jobConfig.Rule.ID,
		MinioPath:     sourcePath,
		FileName:      filename,
		FileDate:      fileDate.Format("2006-01-02"),
		Target:        target,
		SystemColumns: system,
		Columns:       mapping.Columns,
		HeaderRowSkip: jobConfig.HeaderRowSkip,
		FooterRowSkip: jobConfig.FooterRowSkip,
		TextQualifier: jobConfig.TextQualifier,
	})
	if err != nil {
		return nil, true, fmt.Errorf("parse activity %d file %q: %w", activity.No, filename, err)
	}
	if summary.InsertedRows == 0 {
		return nil, true, fmt.Errorf("parse completed without inserted rows; LogActivity remains pending")
	}
	if err := w.Repository.MarkActivityDone(ctx, activity.No); err != nil {
		return nil, true, fmt.Errorf("mark LogActivity %d done after parse commit: %w", activity.No, err)
	}
	return &WorkerResult{
		ActivityNo: activity.No,
		Filename:   filename,
		FileDate:   fileDate.Format("2006-01-02"),
		Summary:    summary,
	}, true, nil
}

func (w *Worker) validate() error {
	if w.Repository == nil || w.MappingLoader == nil || w.LocalSource == nil || w.Parser == nil {
		return fmt.Errorf("worker dependencies are not configured")
	}
	if strings.TrimSpace(w.Config.Modul) == "" || strings.TrimSpace(w.Config.SubModul) == "" || strings.TrimSpace(w.Config.Entity) == "" {
		return fmt.Errorf("worker Modul, SubModul, and Entity are required")
	}
	if w.Config.PollInterval <= 0 {
		return fmt.Errorf("worker poll interval must be positive")
	}
	return nil
}

type fixedRuleRepository struct{ value *rule.ParseRule }

func (r fixedRuleRepository) GetActiveRule(ruleID string) (*rule.ParseRule, error) {
	if r.value == nil || !r.value.Active || !strings.EqualFold(r.value.ID, ruleID) {
		return nil, fmt.Errorf("active rule %q not found", ruleID)
	}
	copy := *r.value
	return &copy, nil
}

var filenameTokenPattern = regexp.MustCompile(`\{([^{}]+)\}`)

func renderFilename(template string, date time.Time) (string, error) {
	if strings.TrimSpace(template) == "" {
		return "", fmt.Errorf("Filename is empty")
	}
	var formatErr error
	result := filenameTokenPattern.ReplaceAllStringFunc(template, func(token string) string {
		format := strings.TrimSuffix(strings.TrimPrefix(token, "{"), "}")
		layout, err := strftimeLayout(format)
		if err != nil {
			formatErr = err
			return token
		}
		return date.Format(layout)
	})
	if formatErr != nil {
		return "", formatErr
	}
	return result, nil
}

func strftimeLayout(format string) (string, error) {
	replacer := strings.NewReplacer("%Y", "2006", "%y", "06", "%m", "01", "%d", "02")
	layout := replacer.Replace(format)
	if strings.Contains(layout, "%") {
		return "", fmt.Errorf("unsupported filename date format %q", format)
	}
	return layout, nil
}
