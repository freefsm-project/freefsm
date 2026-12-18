package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

var (
	Version      = "dev"
	Commit       = "none"
	ExactRelease = "false"
	BuildKind    = "development"
)

func init() {
	// Plain go build may have a revision even without our linker metadata.
	// go run may have none; development identity does not require one.
	if Commit == "none" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					Commit = setting.Value
				}
			}
		}
	}
}

type Config struct {
	API        APIConfig
	DBHost     string
	DBPort     int
	DBName     string
	DBUser     string
	DBPassword string
	DBSSLMode  string

	Addr          string
	LogLevel      string
	LogFile       string
	SessionSecret string
	SetupToken    string
	PublicURL     string

	UploadDir     string
	StateDir      string
	MaxUploadSize int64
	TileURL       string
	GeocoderURL   string
}

func Load() (*Config, error) {
	return LoadWithFile("")
}

// LoadWithFile fills missing environment values from the selected file, then
// .env. Validate both files against the final, precedence-resolved roots.
func LoadWithFile(path string) (*Config, error) {
	var files []configFile
	for _, source := range []struct {
		path     string
		optional bool
	}{{path, false}, {".env", true}} {
		if source.path == "" {
			continue
		}
		file, err := loadEnvFile(source.path, source.optional)
		if err != nil {
			return nil, err
		}
		if file != nil {
			files = append(files, *file)
		}
	}
	if err := credentials.ValidateConfiguration(); err != nil {
		return nil, err
	}
	dbPort, err := boundedEnvInt64("FREEFSM_DB_PORT", 5432, 65535)
	if err != nil {
		return nil, err
	}
	// The guarded upload reader adds 1 MiB of multipart overhead and one
	// overflow-detection byte. Keep that budget representable as an int64.
	maxUploadSize, err := boundedEnvInt64("FREEFSM_MAX_UPLOAD_SIZE", 26214400, math.MaxInt64-(1<<20)-1)
	if err != nil {
		return nil, err
	}
	logLevel := "info"
	if raw, ok := os.LookupEnv("FREEFSM_LOG_LEVEL"); ok {
		switch raw {
		case "debug", "info", "warn", "error":
			logLevel = raw
		default:
			return nil, fmt.Errorf("FREEFSM_LOG_LEVEL must be debug, info, warn or error")
		}
	}
	uploadDefault := "/var/lib/freefsm/uploads"
	if runtime.GOOS == "freebsd" {
		uploadDefault = "/var/db/freefsm/uploads"
	}

	cfg := &Config{
		DBHost:        getEnv("FREEFSM_DB_HOST", "localhost"),
		DBPort:        int(dbPort),
		DBName:        getEnv("FREEFSM_DB_NAME", "freefsm"),
		DBUser:        getEnv("FREEFSM_DB_USER", "freefsm"),
		DBPassword:    getEnv("FREEFSM_DB_PASSWORD", ""),
		DBSSLMode:     getEnv("FREEFSM_DB_SSLMODE", "disable"),
		Addr:          getEnv("FREEFSM_ADDR", ":3000"),
		LogLevel:      logLevel,
		LogFile:       getEnv("FREEFSM_LOG_FILE", ""),
		SessionSecret: getEnv("FREEFSM_SESSION_SECRET", ""),
		SetupToken:    getEnv("FREEFSM_SETUP_TOKEN", ""),
		PublicURL:     strings.TrimRight(getEnv("FREEFSM_PUBLIC_URL", ""), "/"),
		UploadDir:     getEnv("FREEFSM_UPLOAD_DIR", uploadDefault),
		MaxUploadSize: maxUploadSize,
		TileURL:       getEnv("FREEFSM_TILE_URL", "https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png"),
		GeocoderURL:   strings.TrimRight(getEnv("FREEFSM_GEOCODER_URL", ""), "/"),
	}
	cfg.StateDir = getEnv("FREEFSM_STATE_DIR", filepath.Join(filepath.Dir(filepath.Clean(cfg.UploadDir)), "state"))
	if err := validateConfigPlacement(files, cfg.UploadDir, cfg.StateDir); err != nil {
		return nil, err
	}
	cfg.API, err = loadAPIConfig()
	if err != nil {
		return nil, err
	}

	if cfg.SessionSecret == "" {
		return nil, fmt.Errorf("FREEFSM_SESSION_SECRET is required")
	}
	if cfg.SetupToken == "" {
		return nil, fmt.Errorf("FREEFSM_SETUP_TOKEN is required")
	}
	if cfg.SessionSecret == "generate-a-random-secret-here" {
		return nil, fmt.Errorf("replace the sample FREEFSM_SESSION_SECRET with a generated secret")
	}
	if cfg.SetupToken == "generate-a-random-setup-token-here" {
		return nil, fmt.Errorf("replace the sample FREEFSM_SETUP_TOKEN with a generated token")
	}
	if cfg.DBPassword == "changeme" {
		return nil, fmt.Errorf("replace the sample FREEFSM_DB_PASSWORD with the configured database password")
	}
	if cfg.PublicURL != "" {
		parsed, err := url.Parse(cfg.PublicURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("FREEFSM_PUBLIC_URL must be a valid http(s) URL")
		}
	}

	return cfg, nil
}

// Declared releases require the exact-tag assertion and matching clean VCS
// metadata. Development builds need neither tags nor VCS metadata.
func BackupDisabledReason() string {
	if BuildKind == "development" {
		return ""
	}
	if BuildKind != "release" {
		return "Backup build kind is invalid. Rebuild with release or development metadata."
	}
	info, ok := debug.ReadBuildInfo()
	if ok && ExactRelease == "true" {
		settings := map[string]string{}
		for _, s := range info.Settings {
			settings[s.Key] = s.Value
		}
		if settings["vcs"] == "git" && settings["vcs.modified"] == "false" && settings["vcs.revision"] == Commit {
			return ""
		}
	}
	return "The declared release lacks matching clean tagged VCS metadata. Rebuild with correct build metadata."
}

func (c *Config) DSN() string {
	ssl := c.DBSSLMode
	if ssl == "" {
		ssl = "disable"
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(c.DBUser, c.DBPassword), Host: net.JoinHostPort(c.DBHost, strconv.Itoa(c.DBPort)), Path: "/" + c.DBName}
	q := url.Values{"sslmode": {ssl}}
	if strings.HasPrefix(c.DBHost, "/") {
		u.Host = ""
		q.Set("host", c.DBHost)
		q.Set("port", strconv.Itoa(c.DBPort))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func boundedEnvInt64(key string, def, max int64) (int64, error) {
	raw, supplied := os.LookupEnv(key)
	if !supplied {
		return def, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || n > max {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", key, max)
	}
	return n, nil
}
