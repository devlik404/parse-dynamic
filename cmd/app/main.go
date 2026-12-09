package main

import (
	"log"
	"net/http"

	"parser-engine/internal/application/usecase"
	"parser-engine/internal/infrastructure/config"
	"parser-engine/internal/infrastructure/emitter/sqlserver"
	minioclient "parser-engine/internal/infrastructure/objectstore/minio"
	sqlserverinfra "parser-engine/internal/infrastructure/persistence/sqlserver"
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
	objectStore, err := minioclient.New(cfg.MinIO.BaseURL, cfg.MinIO.BucketName, cfg.MinIO.ConnectTimeout)
	if err != nil {
		log.Fatal(err)
	}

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
		ObjectStore:   objectStore,
		Target:        dynamicTarget,
		MaxErrorCount: cfg.MaxErrorCount,
		SkipEmptyLine: cfg.SkipEmptyLine,
		MaxLineBytes:  cfg.MaxLineBytes,
	}

	// =====================================================
	// Run Application (HTTP MODE)
	// =====================================================
	switch cfg.Mode {
	case "http":
		handler := httpiface.NewHandler(parseUC)
		router := httpiface.NewRouter(handler)

		logg.Info("HTTP server listening on :%s", cfg.HTTPPort)
		log.Fatal(http.ListenAndServe(":"+cfg.HTTPPort, router))

	default:
		log.Fatalf("unsupported MODE: %s (only http allowed)", cfg.Mode)
	}
}
