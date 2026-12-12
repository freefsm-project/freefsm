package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Exercise the actual entry point without PostgreSQL: configuration rejection
// must precede instance state, database work, workers and the HTTP listener.
// This is development-binary evidence, not native service/release acceptance.
func TestConfigurationFailsBeforeStartup(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "freefsm")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	var cleanEnv []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "FREEFSM_") && !strings.HasPrefix(entry, "PG") {
			cleanEnv = append(cleanEnv, entry)
		}
	}
	for _, tc := range []struct {
		name, setting, file, contents, want string
		explicit, directory, unreadable     bool
		mode                                os.FileMode
		fifo, recovery                      bool
	}{
		{name: "port", setting: "FREEFSM_DB_PORT=port-canary", want: "FREEFSM_DB_PORT"},
		{name: "empty-port", setting: "FREEFSM_DB_PORT=", want: "FREEFSM_DB_PORT"},
		{name: "upload", setting: "FREEFSM_MAX_UPLOAD_SIZE=25MiB-canary", want: "FREEFSM_MAX_UPLOAD_SIZE"},
		{name: "negative-upload", setting: "FREEFSM_MAX_UPLOAD_SIZE=-1", want: "FREEFSM_MAX_UPLOAD_SIZE"},
		{name: "log", setting: "FREEFSM_LOG_LEVEL=erorr-canary", want: "FREEFSM_LOG_LEVEL"},
		{name: "keyring", setting: "FREEFSM_CREDENTIAL_KEYS=key-canary", want: "FREEFSM_CREDENTIAL_KEYS"},
		{name: "explicit-syntax", file: "path-canary.conf", contents: "FREEFSM_DB_PASSWORD=\"secret-canary\n", explicit: true, want: "invalid configuration file syntax"},
		{name: "explicit-missing", file: "missing-canary.conf", explicit: true, want: "cannot read configuration file"},
		{name: "explicit-read", file: "directory-canary.conf", explicit: true, directory: true, want: "cannot read configuration file"},
		{name: "dotenv-syntax", file: ".env", contents: "FREEFSM_DB_PASSWORD=\"secret-canary\n", want: "invalid configuration file syntax"},
		{name: "dotenv-read", file: ".env", directory: true, want: "cannot read configuration file"},
		{name: "dotenv-numeric", file: ".env", contents: "FREEFSM_DB_PORT=port-canary\n", want: "FREEFSM_DB_PORT"},
		{name: "explicit-log", file: "settings.conf", contents: "FREEFSM_LOG_LEVEL=erorr-canary\n", explicit: true, want: "FREEFSM_LOG_LEVEL"},
		{name: "explicit-unreadable", file: "private-canary.conf", contents: "FREEFSM_DB_PASSWORD=secret-canary\n", explicit: true, unreadable: true, want: "cannot read configuration file"},
		{name: "dotenv-unreadable", file: ".env", contents: "FREEFSM_DB_PASSWORD=secret-canary\n", unreadable: true, want: "cannot read configuration file"},
		{name: "explicit-group-writable", file: "settings-canary.conf", contents: "FREEFSM_DB_PASSWORD=secret-canary\n", explicit: true, mode: 0660, want: "configuration file permissions"},
		{name: "dotenv-world-readable", file: ".env", contents: "FREEFSM_DB_PASSWORD=secret-canary\n", mode: 0644, want: "configuration file permissions"},
		{name: "explicit-fifo", file: "fifo-canary.conf", explicit: true, fifo: true, want: "cannot read configuration file"},
		{name: "dotenv-fifo", file: ".env", fifo: true, want: "cannot read configuration file"},
		{name: "placeholder-session", setting: "FREEFSM_SESSION_SECRET=generate-a-random-secret-here", want: "replace the sample FREEFSM_SESSION_SECRET"},
		{name: "placeholder-setup", setting: "FREEFSM_SETUP_TOKEN=generate-a-random-setup-token-here", want: "replace the sample FREEFSM_SETUP_TOKEN"},
		{name: "placeholder-db", setting: "FREEFSM_DB_PASSWORD=changeme", want: "replace the sample FREEFSM_DB_PASSWORD"},
		{name: "explicit-upload", file: "settings-canary.conf", contents: "# secret-canary\n", explicit: true, setting: "FREEFSM_UPLOAD_DIR=.", want: "outside FREEFSM_UPLOAD_DIR"},
		{name: "recovery-explicit-upload", file: "settings-canary.conf", contents: "# secret-canary\n", explicit: true, recovery: true, setting: "FREEFSM_UPLOAD_DIR=.", want: "outside FREEFSM_UPLOAD_DIR"},
		{name: "dotenv-state", file: ".env", contents: "# secret-canary\n", setting: "FREEFSM_STATE_DIR=.", want: "outside FREEFSM_UPLOAD_DIR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unreadable && os.Geteuid() == 0 {
				t.Skip("unreadable-file control requires an unprivileged test process")
			}
			root := t.TempDir()
			if tc.fifo {
				if err := syscall.Mkfifo(filepath.Join(root, tc.file), 0600); err != nil {
					t.Fatal(err)
				}
			} else if tc.directory {
				if err := os.Mkdir(filepath.Join(root, tc.file), 0700); err != nil {
					t.Fatal(err)
				}
			} else if tc.contents != "" {
				if err := os.WriteFile(filepath.Join(root, tc.file), []byte(tc.contents), 0600); err != nil {
					t.Fatal(err)
				}
				if tc.unreadable {
					if err := os.Chmod(filepath.Join(root, tc.file), 0000); err != nil {
						t.Fatal(err)
					}
				}
				if tc.mode != 0 {
					if err := os.Chmod(filepath.Join(root, tc.file), tc.mode); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var args []string
			if tc.explicit {
				args = []string{"-config", tc.file}
			}
			if tc.recovery {
				args = append(args, "-recover-admin", "admin@example.test")
			}
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = root
			state := filepath.Join(root, "state")
			cmd.Env = append(append([]string{}, cleanEnv...),
				"FREEFSM_SESSION_SECRET=session-canary",
				"FREEFSM_SETUP_TOKEN=setup-canary",
				"FREEFSM_STATE_DIR="+state,
				"FREEFSM_UPLOAD_DIR="+filepath.Join(root, "uploads"))
			if tc.setting != "" {
				cmd.Env = append(cmd.Env, tc.setting)
			}
			output, err := cmd.CombinedOutput()
			if err == nil || ctx.Err() != nil {
				t.Fatalf("expected immediate nonzero exit, got err=%v context=%v\n%s", err, ctx.Err(), output)
			}
			text := string(output)
			if !strings.Contains(text, tc.want) {
				t.Fatalf("missing actionable diagnostic %q:\n%s", tc.want, text)
			}
			if strings.Contains(text, "canary") || strings.Contains(text, "generate-a-random") || strings.Contains(text, "changeme") {
				t.Fatalf("configuration failure disclosed sensitive content:\n%s", text)
			}
			if strings.Contains(text, "starting freefsm") || strings.Contains(text, "listening") {
				t.Fatalf("configuration failure reached startup:\n%s", text)
			}
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Fatalf("configuration failure reached instance state creation: %v", err)
			}
		})
	}
}
