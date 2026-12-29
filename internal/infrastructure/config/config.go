package config

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Mode string

	HTTPPort string

	MaxErrorCount int
	SkipEmptyLine bool

	LogLevel     string
	MinIO        MinIOConfig
	Worker       WorkerConfig
	MaxLineBytes int

	DB        DBConfig
	TargetDBs map[string]DBConfig
}

type MinIOConfig struct {
	BaseURL        string
	BucketName     string
	ConnectTimeout time.Duration
}

type WorkerConfig struct {
	PollInterval time.Duration
	Modul        string
	SubModul     string
	Entity       string
	MappingDir   string
	LocalRoot    string
}

type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
}

// LoadConfig
// ----------
// Load .env → environment
func LoadConfig() (*Config, error) {
	// load .env (ignore error in prod)
	_ = godotenv.Load()

	cfg := &Config{
		Mode:          strings.ToLower(strings.TrimSpace(getEnv("MODE", "http"))),
		HTTPPort:      getEnv("HTTP_PORT", "8080"),
		LogLevel:      getEnv("LOG_LEVEL", "INFO"),
		MaxErrorCount: getEnvAsInt("MAX_ERROR_COUNT", 0),
		SkipEmptyLine: getEnvAsBool("SKIP_EMPTY_LINE", true),
		MaxLineBytes:  getEnvAsInt("FILE_PROCESSING_MAX_LINE_BYTES", 10*1024*1024),
		MinIO: MinIOConfig{
			BaseURL:        getEnv("MINIO_BASE_URL", ""),
			BucketName:     getEnv("MINIO_BUCKET_NAME", ""),
			ConnectTimeout: getEnvAsDuration("MINIO_CONNECT_TIMEOUT", 30*time.Second),
		},
		Worker: WorkerConfig{
			PollInterval: getEnvAsDuration("WORKER_POLL_INTERVAL", 30*time.Second),
			Modul:        getEnv("WORKER_MODUL", "ATMAlto"),
			SubModul:     getEnv("WORKER_SUB_MODUL", "Transfer - Issuer Alto - Beneficiary BRI"),
			Entity:       getEnv("WORKER_ENTITY", "ParseAlto"),
			MappingDir:   getEnv("WORKER_MAPPING_DIR", "./config/rules"),
			LocalRoot:    getEnv("WORKER_LOCAL_ROOT", ""),
		},
		DB: DBConfig{
			Host:     getEnv("RULE_DB_HOST", getEnv("DB_HOST", "")),
			Port:     getEnvAsInt("RULE_DB_PORT", getEnvAsInt("DB_PORT", 1433)),
			User:     getEnv("RULE_DB_USER", getEnv("DB_USER", "")),
			Password: getEnv("RULE_DB_PASSWORD", getEnv("DB_PASSWORD", "")),
			Name:     getEnv("RULE_DB_NAME", getEnv("DB_NAME", "")),
		},
		TargetDBs: loadTargetDBs(),
	}

	return cfg, nil
}

func loadTargetDBs() map[string]DBConfig {
	result := make(map[string]DBConfig)
	for _, rawKey := range strings.Split(getEnv("TARGET_CONNECTION_KEYS", ""), ",") {
		key := strings.ToUpper(strings.TrimSpace(rawKey))
		if key == "" {
			continue
		}
		prefix := "TARGET_" + key + "_"
		result[key] = DBConfig{
			Host:     getEnv(prefix+"HOST", ""),
			Port:     getEnvAsInt(prefix+"PORT", 1433),
			User:     getEnv(prefix+"USER", ""),
			Password: getEnv(prefix+"PASSWORD", ""),
			Name:     getEnv(prefix+"DATABASE", ""),
		}
	}
	return result
}

func getEnvAsDuration(key string, defaultVal time.Duration) time.Duration {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	d, err := time.ParseDuration(val)
	if err != nil || d <= 0 {
		return defaultVal
	}
	return d
}

// =========================
// Helpers
// =========================

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func getEnvAsInt(key string, defaultVal int) int {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	if i, err := strconv.Atoi(val); err == nil {
		return i
	}
	return defaultVal
}

func getEnvAsBool(key string, defaultVal bool) bool {
	val := strings.ToLower(os.Getenv(key))
	if val == "true" || val == "1" || val == "yes" {
		return true
	}
	if val == "false" || val == "0" || val == "no" {
		return false
	}
	return defaultVal
}
