package config

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLoadRequiresSetupToken(t *testing.T) {
	t.Setenv("FREEFSM_SESSION_SECRET", "secret")
	t.Setenv("FREEFSM_SETUP_TOKEN", "")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() error = nil, want setup token error")
	}
}

func TestLoadValidatesPublicURL(t *testing.T) {
	t.Setenv("FREEFSM_SESSION_SECRET", "secret")
	t.Setenv("FREEFSM_SETUP_TOKEN", "setup")
	t.Setenv("FREEFSM_PUBLIC_URL", "not-a-url")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() error = nil, want public URL error")
	}
}

func TestLoadTrimsPublicURLTrailingSlash(t *testing.T) {
	t.Setenv("FREEFSM_SESSION_SECRET", "secret")
	t.Setenv("FREEFSM_SETUP_TOKEN", "setup")
	t.Setenv("FREEFSM_PUBLIC_URL", "https://fsm.example.com/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.PublicURL != "https://fsm.example.com" {
		t.Fatalf("PublicURL = %q, want %q", cfg.PublicURL, "https://fsm.example.com")
	}
}

func isolatedConfig(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "FREEFSM_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("FREEFSM_SESSION_SECRET", "secret")
	t.Setenv("FREEFSM_SETUP_TOKEN", "setup")
}

func TestLoadRejectsSuppliedInvalidOperationalSettings(t *testing.T) {
	isolatedConfig(t)
	for key, values := range map[string][]string{
		"FREEFSM_DB_PORT":         {"", "0", "-1", "65536", "5432canary", "999999999999999999999", " 5432"},
		"FREEFSM_MAX_UPLOAD_SIZE": {"", "0", "-1", "25MiB-canary", "999999999999999999999", strconv.FormatInt(math.MaxInt64, 10), strconv.FormatInt(math.MaxInt64-(1<<20), 10)},
		"FREEFSM_LOG_LEVEL":       {"", "erorr-canary", "INFO", " info"},
	} {
		for _, value := range values {
			t.Run(key+"/"+value, func(t *testing.T) {
				t.Setenv(key, value)
				cfg, err := Load()
				if cfg != nil || err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("expected actionable %s rejection, got cfg=%v err=%v", key, cfg, err)
				}
				if strings.Contains(err.Error(), "canary") {
					t.Fatalf("configuration diagnostic exposed supplied value: %v", err)
				}
			})
		}
	}
}

func TestLoadOperationalDefaultsAndBounds(t *testing.T) {
	isolatedConfig(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPort != 5432 || cfg.MaxUploadSize != 25<<20 || cfg.LogLevel != "info" {
		t.Fatal("absent settings did not retain operational defaults")
	}
	for _, tc := range []struct {
		port, upload, level string
	}{
		{"1", "1", "debug"},
		{"65535", strconv.FormatInt(math.MaxInt64-(1<<20)-1, 10), "info"},
		{"5432", "26214400", "warn"},
		{"5433", "52428800", "error"},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Setenv("FREEFSM_DB_PORT", tc.port)
			t.Setenv("FREEFSM_MAX_UPLOAD_SIZE", tc.upload)
			t.Setenv("FREEFSM_LOG_LEVEL", tc.level)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if strconv.Itoa(cfg.DBPort) != tc.port || strconv.FormatInt(cfg.MaxUploadSize, 10) != tc.upload || cfg.LogLevel != tc.level {
				t.Fatal("valid operational values were replaced")
			}
			if cfg.MaxUploadSize+(1<<20)+1 <= cfg.MaxUploadSize {
				t.Fatal("upload reader budget overflows")
			}
		})
	}
}

func TestConfigFileFailuresAreSecretFree(t *testing.T) {
	isolatedConfig(t)
	for _, optional := range []bool{false, true} {
		for _, kind := range []string{"syntax", "unreadable", "directory", "dangling-symlink", "missing"} {
			t.Run(strconv.FormatBool(optional)+"/"+kind, func(t *testing.T) {
				t.Chdir(t.TempDir())
				path := ".env"
				if !optional {
					path = "path-canary.conf"
				}
				switch kind {
				case "syntax":
					if err := os.WriteFile(path, []byte("FREEFSM_DB_PASSWORD=\"secret-canary\n"), 0600); err != nil {
						t.Fatal(err)
					}
				case "unreadable":
					if os.Geteuid() == 0 {
						t.Skip("root bypasses file read permissions; directory case still exercises read errors")
					}
					if err := os.WriteFile(path, []byte("FREEFSM_DB_PASSWORD=secret-canary\n"), 0000); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				case "dangling-symlink":
					if err := os.Symlink(filepath.Join(t.TempDir(), "absent"), path); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				if optional {
					_, err = Load()
				} else {
					err = LoadFile(path)
				}
				if optional && kind == "missing" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "configuration file") {
					t.Fatalf("expected actionable file error, got %v", err)
				}
				for cause := err; cause != nil; cause = errors.Unwrap(cause) {
					if strings.Contains(cause.Error(), "canary") {
						t.Fatalf("file failure exposes sensitive content: %v", cause)
					}
				}
			})
		}
	}
}

func TestConfigFilePrecedenceAndLiteralSecrets(t *testing.T) {
	isolatedConfig(t)
	t.Setenv("FREEFSM_DB_PASSWORD", "")
	if err := os.Unsetenv("FREEFSM_DB_PASSWORD"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_DB_PORT", "5433")
	t.Setenv("FREEFSM_LOG_LEVEL", "")
	if err := os.Unsetenv("FREEFSM_LOG_LEVEL"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("explicit.conf", []byte("FREEFSM_DB_PORT=5434\nFREEFSM_DB_PASSWORD='literal$CANARY #secret'\nFREEFSM_LOG_LEVEL=warn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("FREEFSM_DB_PORT=5435\nFREEFSM_DB_PASSWORD=other\nFREEFSM_LOG_LEVEL=debug\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadFile("explicit.conf"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPort != 5433 || cfg.DBPassword != "literal$CANARY #secret" || cfg.LogLevel != "warn" {
		t.Fatal("environment > explicit file > .env precedence or literal secret changed")
	}
	t.Setenv("FREEFSM_LOG_LEVEL", "")
	if err := LoadFile("explicit.conf"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "FREEFSM_LOG_LEVEL") {
		t.Fatal("explicitly empty environment value must override file and fail validation")
	}
}
