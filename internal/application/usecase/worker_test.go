package usecase

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"parser-engine/internal/application/port"
	"parser-engine/internal/domain/rule"
	"parser-engine/internal/infrastructure/objectstore/local"
)

type fakeWorkerRepository struct {
	activity   *port.PendingActivity
	pending    []port.PendingActivity
	jobs       map[string]*port.LocalJobConfig
	marked     []int64
	filter     string
	job        *port.LocalJobConfig
	findErr    error
	loadErr    error
	markErr    error
	markedNo   int64
	loadCalled bool
}

func (f *fakeWorkerRepository) FindPendingActivities(_ context.Context, _ string, sub string, _ string) ([]port.PendingActivity, error) {
	f.filter = sub
	if f.activity != nil {
		return []port.PendingActivity{*f.activity}, nil
	}
	return f.pending, f.findErr
}

func (f *fakeWorkerRepository) LoadJobConfig(_ context.Context, _ string, sub string, _ string) (*port.LocalJobConfig, error) {
	f.loadCalled = true
	if f.jobs != nil {
		return f.jobs[sub], nil
	}
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return f.job, nil
}

func (f *fakeWorkerRepository) MarkActivityDone(_ context.Context, no int64) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.markedNo = no
	f.marked = append(f.marked, no)
	return nil
}

type fakeWorkerMappingLoader struct {
	mapping       *port.WorkerMapping
	requestedRule string
	err           error
}

func (f *fakeWorkerMappingLoader) Load(ruleID string) (*port.WorkerMapping, error) {
	f.requestedRule = ruleID
	return f.mapping, f.err
}

type recordingLocalSource struct {
	data     string
	path     string
	filename string
}

func (f *recordingLocalSource) OpenObject(_ context.Context, path, filename string) (io.ReadCloser, error) {
	f.path, f.filename = path, filename
	return io.NopCloser(strings.NewReader(f.data)), nil
}

type recordingDynamicTarget struct {
	target port.TargetTable
	tx     *fakeTargetTransaction
}

func (f *recordingDynamicTarget) EnsureTable(_ context.Context, target port.TargetTable, _ []port.ColumnMapping, _ port.SystemColumns) error {
	f.target = target
	return nil
}

func (f *recordingDynamicTarget) Begin(context.Context, port.TargetTable, []port.ColumnMapping, port.SystemColumns) (port.TargetTransaction, error) {
	return f.tx, nil
}

func newTestWorker(repository *fakeWorkerRepository, loader *fakeWorkerMappingLoader, source *recordingLocalSource, target *recordingDynamicTarget) *Worker {
	return &Worker{
		Repository: repository, MappingLoader: loader, LocalSource: source,
		Parser: &ParseFileUseCase{Target: target, SkipEmptyLine: true},
		Config: WorkerConfig{Modul: "ATMAlto", SubModul: "Alto", Entity: "ParseAlto", PollInterval: time.Second},
	}
}

func TestWorkerRunOnceParsesLocalFileAndMarksActivityDone(t *testing.T) {
	repository := &fakeWorkerRepository{
		activity: &port.PendingActivity{No: 17, DataDate: time.Date(2021, 2, 25, 0, 0, 0, 0, time.UTC)},
		job: &port.LocalJobConfig{
			LocalPath: `G:\ATMAlto\{%Y%m}`, Filename: "Report_rekon_{%Y%m%d}.txt",
			TableDestination: "ExistingTransfer", FieldFilename: "FileName", FieldFiledate: "FileDate",
			FilenameDateAdd: -1,
			Rule:            rule.ParseRule{ID: "ALTO_TRANSFER", Delimiter: ";", Active: true},
		},
	}
	loader := &fakeWorkerMappingLoader{mapping: &port.WorkerMapping{
		RuleID:        "ALTO_TRANSFER",
		Target:        port.TargetTable{ConnectionKey: "ATMAlto", Schema: "dbo", Table: "ignored", CreateIfMissing: true},
		SystemColumns: port.SystemColumns{CreatedAt: "created_at"},
		Columns: []port.ColumnMapping{
			{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string", Nullable: false},
			{SourceIndex: intPointer(1), TargetColumn: "amount", DataType: "integer", Nullable: false},
		},
	}}
	source := &recordingLocalSource{data: "TRX;1000\n"}
	tx := &fakeTargetTransaction{}
	target := &recordingDynamicTarget{tx: tx}
	worker := newTestWorker(repository, loader, source, target)

	results, err := worker.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatal(results)
	}
	result := results[0]
	if result.Filename != "Report_rekon_20210224.txt" || result.FileDate != "2021-02-24" {
		t.Fatalf("result = %+v", result)
	}
	if source.path != `G:\ATMAlto\202102` || source.filename != result.Filename {
		t.Fatalf("local source path=%q filename=%q", source.path, source.filename)
	}
	if loader.requestedRule != "ALTO_TRANSFER" {
		t.Fatalf("requested mapping = %q", loader.requestedRule)
	}
	if target.target.Table != "ExistingTransfer" || !target.target.CreateIfMissing {
		t.Fatalf("target = %+v", target.target)
	}
	if repository.markedNo != 17 || !tx.committed || len(tx.rows) != 1 {
		t.Fatalf("repository=%+v transaction=%+v", repository, tx)
	}
	if tx.rows[0]["FileName"] != result.Filename || tx.rows[0]["FileDate"] != result.FileDate {
		t.Fatalf("row = %+v", tx.rows[0])
	}
}

func TestWorkerRunOnceNoPendingActivity(t *testing.T) {
	repository := &fakeWorkerRepository{}
	worker := newTestWorker(repository, &fakeWorkerMappingLoader{}, &recordingLocalSource{}, &recordingDynamicTarget{})
	result, err := worker.RunOnce(context.Background())
	if err != nil || len(result) != 0 || repository.filter != "Alto" || repository.loadCalled {
		t.Fatalf("result=%+v err=%v repository=%+v", result, err, repository)
	}
}

func TestMissingLocalFileLeavesActivityPending(t *testing.T) {
	repo := &fakeWorkerRepository{activity: &port.PendingActivity{No: 17}, job: &port.LocalJobConfig{LocalPath: t.TempDir(), Filename: "file.rpt", TableDestination: "Existing", Rule: rule.ParseRule{ID: "RULE", Active: true, Delimiter: ";"}}}
	loader := &fakeWorkerMappingLoader{mapping: &port.WorkerMapping{Target: port.TargetTable{Schema: "dbo"}, Columns: []port.ColumnMapping{{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string"}}}}
	source := &recordingLocalSource{data: "old"}
	worker := newTestWorker(repo, loader, source, &recordingDynamicTarget{tx: &fakeTargetTransaction{}})
	worker.LocalSource, _ = local.New("")
	_, err := worker.RunOnce(context.Background())
	if !errors.Is(err, os.ErrNotExist) || source.filename != "" || repo.markedNo != 0 {
		t.Fatalf("err=%v source=%+v marked=%d", err, source, repo.markedNo)
	}
	if err := os.WriteFile(filepath.Join(repo.job.LocalPath, repo.job.Filename), []byte("OK\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := worker.RunOnce(context.Background())
	if err != nil || len(result) != 1 || result[0].Summary.InsertedRows != 1 || repo.markedNo != 17 {
		t.Fatalf("result=%+v err=%v marked=%d", result, err, repo.markedNo)
	}
}

func TestWorkerLeavesActivityPendingWhenNothingInserted(t *testing.T) {
	repository := &fakeWorkerRepository{
		activity: &port.PendingActivity{No: 18, DataDate: time.Now()},
		job: &port.LocalJobConfig{LocalPath: ".", Filename: "empty.txt", TableDestination: "Existing",
			Rule: rule.ParseRule{ID: "EMPTY", Delimiter: ";", Active: true}},
	}
	loader := &fakeWorkerMappingLoader{mapping: &port.WorkerMapping{
		Target:  port.TargetTable{Schema: "dbo"},
		Columns: []port.ColumnMapping{{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string"}},
	}}
	tx := &fakeTargetTransaction{}
	worker := newTestWorker(repository, loader, &recordingLocalSource{data: ""}, &recordingDynamicTarget{tx: tx})

	_, err := worker.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "without inserted rows") {
		t.Fatalf("error=%v", err)
	}
	if repository.markedNo != 0 || !tx.committed {
		t.Fatalf("repository=%+v transaction=%+v", repository, tx)
	}
}

func TestRenderFilenameRejectsUnsupportedDirective(t *testing.T) {
	_, err := renderFilename("report_{%H}.txt", time.Now())
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("renderFilename() error = %v", err)
	}
}

func TestWorkerReportsMarkFailureAfterCommittedParse(t *testing.T) {
	repository := &fakeWorkerRepository{
		activity: &port.PendingActivity{No: 19, DataDate: time.Now()}, markErr: errors.New("update failed"),
		job: &port.LocalJobConfig{LocalPath: ".", Filename: "record.txt", TableDestination: "Existing",
			Rule: rule.ParseRule{ID: "RULE", Delimiter: ";", Active: true}},
	}
	loader := &fakeWorkerMappingLoader{mapping: &port.WorkerMapping{
		Target:  port.TargetTable{Schema: "dbo"},
		Columns: []port.ColumnMapping{{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string"}},
	}}
	tx := &fakeTargetTransaction{}
	worker := newTestWorker(repository, loader, &recordingLocalSource{data: "OK\n"}, &recordingDynamicTarget{tx: tx})

	_, err := worker.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "after parse commit") || !tx.committed {
		t.Fatalf("error=%v transaction=%+v", err, tx)
	}
}

func TestWorkerPollsAllSubmodulesAndContinuesAfterFailure(t *testing.T) {
	repo := &fakeWorkerRepository{jobs: map[string]*port.LocalJobConfig{}}
	for i, sub := range []string{"transfer", "missing", "netting"} {
		repo.pending = append(repo.pending, port.PendingActivity{No: int64(i + 1), Modul: "ATMAlto", SubModul: sub, Entity: "ParseAlto", DataDate: time.Now()})
		if sub != "missing" {
			repo.jobs[sub] = &port.LocalJobConfig{LocalPath: ".", Filename: sub + ".rpt", TableDestination: sub, Rule: rule.ParseRule{ID: sub, Active: true, Delimiter: ";"}}
		}
	}
	loader := &fakeWorkerMappingLoader{mapping: &port.WorkerMapping{Target: port.TargetTable{Schema: "dbo"}, Columns: []port.ColumnMapping{{SourceIndex: intPointer(0), TargetColumn: "code", DataType: "string"}}}}
	worker := newTestWorker(repo, loader, &recordingLocalSource{data: "OK\n"}, &recordingDynamicTarget{tx: &fakeTargetTransaction{}})
	worker.Config.SubModul = ""
	worker.OnSuccess = func(r *WorkerResult) {
		if loader.requestedRule != r.SubModul || r.RuleID != r.SubModul || r.Filename != r.SubModul+".rpt" {
			t.Fatalf("wrong mapping: %+v", r)
		}
	}
	results, err := worker.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "activity 2") || repo.filter != "" || len(results) != 2 || len(repo.marked) != 2 || repo.marked[0] != 1 || repo.marked[1] != 3 {
		t.Fatalf("results=%v marked=%v err=%v", results, repo.marked, err)
	}
}
