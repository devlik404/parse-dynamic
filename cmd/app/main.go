package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"syscall"

	"parser-engine/internal/application/usecase"
	"parser-engine/internal/infrastructure/config"
	"parser-engine/internal/infrastructure/emitter/sqlserver"
	localsource "parser-engine/internal/infrastructure/objectstore/local"
	minioclient "parser-engine/internal/infrastructure/objectstore/minio"
	sqlserverinfra "parser-engine/internal/infrastructure/persistence/sqlserver"
	"parser-engine/internal/infrastructure/rulemapping"
	httpiface "parser-engine/internal/interface/http"
	"parser-engine/pkg/logger"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	logg := logger.InitLogger(logger.Level(cfg.LogLevel))
	logg.Info("parser-engine starting")

	// =====================================================
	//  Connect DB ParamDynamic (RULE SOURCE)
	// =====================================================
	db, err := sqlserverinfra.NewConnection(sqlserverinfra.Config{
		Host:     cfg.DB.Host,
		Port:     cfg.DB.Port,
		User:     cfg.DB.User,
		Password: cfg.DB.Password,
		Database: cfg.DB.Name,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// =====================================================
	// Rule Repository (SQL Server ONLY)
	// =====================================================
	ruleRepo := sqlserverinfra.NewRuleRepository(db)
	loadRuleUC := usecase.NewLoadRuleUseCase(ruleRepo)
	configuredTargets := make(map[string]sqlserver.TargetConnectionConfig, len(cfg.TargetDBs))
	for key, targetCfg := range cfg.TargetDBs {
		configuredTargets[key] = sqlserver.TargetConnectionConfig{
			Host: targetCfg.Host, Port: targetCfg.Port, User: targetCfg.User,
			Password: targetCfg.Password, Database: targetCfg.Name,
		}
	}
	dynamicTarget := sqlserver.NewDynamicTarget(
		sqlserver.TargetConnectionConfig{
			Host: cfg.DB.Host, Port: cfg.DB.Port, User: cfg.DB.User,
			Password: cfg.DB.Password, Database: cfg.DB.Name,
		},
		configuredTargets,
	)
	defer dynamicTarget.Close()

	parseUC := &usecase.ParseFileUseCase{
		LoadRuleUC:    loadRuleUC,
		Target:        dynamicTarget,
		MaxErrorCount: cfg.MaxErrorCount,
		SkipEmptyLine: cfg.SkipEmptyLine,
		MaxLineBytes:  cfg.MaxLineBytes,
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Mode)) {
	case "http":
		objectStore, err := minioclient.New(cfg.MinIO.BaseURL, cfg.MinIO.BucketName, cfg.MinIO.ConnectTimeout)
		if err != nil {
			log.Fatal(err)
		}
		parseUC.ObjectStore = objectStore
		handler := httpiface.NewHandler(parseUC)
		router := httpiface.NewRouter(handler)

		logg.Info("HTTP server listening on :%s", cfg.HTTPPort)
		log.Fatal(http.ListenAndServe(":"+cfg.HTTPPort, router))

	case "worker", "scheduler":
		localSource, err := localsource.New(cfg.Worker.LocalRoot)
		if err != nil {
			log.Fatal(err)
		}
		mappingLoader, err := rulemapping.New(cfg.Worker.MappingDir)
		if err != nil {
			log.Fatal(err)
		}
		repo := sqlserverinfra.NewWorkerRepository(db)
		worker := &usecase.Worker{
			Repository:    repo,
			MappingLoader: mappingLoader,
			LocalSource:   localSource,
			Parser:        parseUC,
			Config: usecase.WorkerConfig{
				Modul:        cfg.Worker.Modul,
				SubModul:     cfg.Worker.SubModul,
				Entity:       cfg.Worker.Entity,
				PollInterval: cfg.Worker.PollInterval,
			},
			OnError: func(workerErr error) {
				logg.Error("worker cycle failed: %v", workerErr)
			},
			OnSuccess: func(result *usecase.WorkerResult) {
				logg.Info("activity %d completed: submodule=%q rule=%s file=%s inserted=%d skipped=%d errors=%d",
					result.ActivityNo, result.SubModul, result.RuleID, result.Filename, result.Summary.InsertedRows,
					result.Summary.SkippedRows, result.Summary.ErrorRows)
			},
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		filter := cfg.Worker.SubModul
		if filter == "" {
			filter = "*"
		}
		logg.Info("%s started: activity=%s/%s/%s interval=%s", cfg.Mode,
			cfg.Worker.Modul, filter, cfg.Worker.Entity, cfg.Worker.PollInterval)
		if err := worker.Run(ctx); err != nil {
			log.Fatal(err)
		}

	default:
		log.Fatalf("unsupported MODE: %s (allowed: http, worker, scheduler)", cfg.Mode)
	}
}
