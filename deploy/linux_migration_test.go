package deploy_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func linuxInstaller(t *testing.T, root, action, review string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("sh", "linux/install.sh", root, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()), action)
	cmd.Env = append(os.Environ(), "LINUX_CONFIG_REVIEW="+review)
	return cmd.CombinedOutput()
}

func migrationWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxMigrationRequiresExactReviewBeforeBinaryReplacement(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "etc/freefsm.conf")
	unit := filepath.Join(root, "etc/systemd/system/freefsm.service")
	binary := filepath.Join(root, "usr/local/bin/freefsm")
	migrationWrite(t, config, `FREEFSM_DB_PASSWORD="legacy$VALUE #canary"`+"\n")
	migrationWrite(t, unit, "[Service]\nEnvironmentFile=/etc/freefsm.conf\nExecStart=/usr/local/bin/freefsm\n")
	migrationWrite(t, binary, "old binary")
	artifact := filepath.Join(t.TempDir(), "artifact")
	migrationWrite(t, artifact, "replacement binary")
	before := map[string]string{}
	for _, path := range []string{config, unit, binary} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = string(data)
	}
	cmd := exec.Command(gnuMake(t), "-C", "..", "install-linux-prebuilt", "DESTDIR="+root, "ARTIFACT="+artifact,
		"SERVICE_USER="+strconv.Itoa(os.Getuid()), "SERVICE_GROUP="+strconv.Itoa(os.Getgid()))
	cmd.Env = append(os.Environ(), "LINUX_CONFIG_REVIEW=")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "migration requires review") || strings.Contains(string(out), "canary") {
		t.Fatalf("missing secret-free migration rejection: %v %s", err, out)
	}
	for path, want := range before {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("rejection modified %s", path)
		}
	}

	// An operator prepares a reviewed dotenv representation of the OLD effective
	// value, not a blind copy of the old EnvironmentFile quoting.
	migrationWrite(t, config, "FREEFSM_DB_PASSWORD='legacy$VALUE #canary'\n")
	review, err := linuxInstaller(t, root, "--review", "")
	if err != nil {
		t.Fatalf("review: %v %s", err, review)
	}
	digest := strings.TrimSpace(string(review))
	if len(digest) != 64 || strings.Contains(digest, "canary") {
		t.Fatal("review must return only a digest")
	}
	drop := filepath.Join(root, "etc/systemd/system/freefsm.service.d/operator.conf")
	migrationWrite(t, drop, "[Service]\nEnvironment=FREEFSM_ADDR=127.0.0.1:18087\n")
	if out, err := linuxInstaller(t, root, "install", digest); err == nil {
		t.Fatalf("stale review accepted after override change: %s", out)
	}
	review, err = linuxInstaller(t, root, "--review", "")
	if err != nil {
		t.Fatalf("review: %v %s", err, review)
	}
	if out, err := linuxInstaller(t, root, "install", strings.TrimSpace(string(review))); err != nil {
		t.Fatalf("reviewed migration: %v %s", err, out)
	}
	decoded, err := godotenv.Read(config)
	if err != nil || decoded["FREEFSM_DB_PASSWORD"] != "legacy$VALUE #canary" {
		t.Fatal("reviewed effective secret changed")
	}
	data, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "EnvironmentFile=") ||
		!strings.Contains(string(data), "ExecStart=/usr/local/bin/freefsm -config /etc/freefsm.conf") ||
		!strings.Contains(string(data), "User="+strconv.Itoa(os.Getuid())+"\n") ||
		!strings.Contains(string(data), "Group="+strconv.Itoa(os.Getgid())+"\n") {
		t.Fatal("service parser or selected identity changed")
	}
	// Overrides are never silently deleted or treated as part of the managed
	// unit. A reinstall with overrides needs a current explicit review as well.
	if out, err := linuxInstaller(t, root, "install", ""); err == nil {
		t.Fatalf("override-bearing reinstall silently accepted: %s", out)
	}
	if err := os.Remove(drop); err != nil {
		t.Fatal(err)
	}
	if out, err := linuxInstaller(t, root, "install", ""); err != nil {
		t.Fatalf("managed dotenv reinstall: %v %s", err, out)
	}
	decoded, err = godotenv.Read(config)
	if err != nil || decoded["FREEFSM_DB_PASSWORD"] != "legacy$VALUE #canary" {
		t.Fatal("reinstall changed effective value")
	}
	stat, err := os.Stat(config)
	if err != nil || stat.Mode().Perm() != 0640 {
		t.Fatal("config read/write permissions changed")
	}
}

func TestLinuxMigrationRejectsUnsafePathsEvenWithReview(t *testing.T) {
	for _, kind := range []string{"config-symlink", "config-hardlink", "config-writable", "parent-symlink", "parent-writable", "unit-symlink", "binary-symlink", "override-symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(t.TempDir(), "target")
			migrationWrite(t, target, "retained-canary")
			config := filepath.Join(root, "etc/freefsm.conf")
			migrationWrite(t, config, "FREEFSM_SETUP_TOKEN=private-canary\n")
			var err error
			switch kind {
			case "config-symlink", "config-hardlink":
				if err = os.Remove(config); err != nil {
					t.Fatal(err)
				}
				if kind == "config-symlink" {
					err = os.Symlink(target, config)
				} else {
					err = os.Link(target, config)
				}
			case "config-writable":
				err = os.Chmod(config, 0660)
			case "parent-writable":
				err = os.Chmod(filepath.Dir(config), 0775)
			case "parent-symlink":
				if err = os.RemoveAll(filepath.Join(root, "etc")); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(filepath.Dir(target), filepath.Join(root, "etc"))
			default:
				path := "etc/systemd/system/freefsm.service"
				if kind == "binary-symlink" {
					path = "usr/local/bin/freefsm"
				}
				if kind == "override-symlink" {
					path = "etc/systemd/system/freefsm.service.d/override.conf"
				}
				link := filepath.Join(root, path)
				if err = os.MkdirAll(filepath.Dir(link), 0755); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(target, link)
			}
			if err != nil {
				t.Fatal(err)
			}
			out, err := linuxInstaller(t, root, "--review", "")
			if err == nil || strings.Contains(string(out), "canary") {
				t.Fatalf("unsafe review not rejected safely: %v %s", err, out)
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != "retained-canary" {
				t.Fatal("unsafe path target changed")
			}
		})
	}
}

func TestLinuxMigrationRejectsParserAndIdentityOverrides(t *testing.T) {
	for _, directive := range []string{
		"EnvironmentFile=/etc/freefsm.conf", "EnvironmentFile=",
		"EnvironmentFile\\\n=/etc/freefsm.conf",
		" ExecStart = /usr/local/bin/freefsm", "User=root", "Group=root",
	} {
		t.Run(strings.TrimSpace(strings.Split(directive, "=")[0]), func(t *testing.T) {
			root := t.TempDir()
			migrationWrite(t, filepath.Join(root, "etc/systemd/system/freefsm.service.d/legacy.conf"), "[Service]\n"+directive+"\n")
			out, err := linuxInstaller(t, root, "--review", "")
			if err == nil || !strings.Contains(string(out), "Reconcile systemd drop-ins") {
				t.Fatalf("incompatible override accepted: %v %s", err, out)
			}
		})
	}
}

func TestLinuxPartialInstallRequiresReview(t *testing.T) {
	for _, path := range []string{
		"etc/freefsm.conf", "etc/systemd/system/freefsm.service",
		"usr/local/bin/freefsm", "run/systemd/system.control/freefsm.service.d/runtime.conf",
	} {
		t.Run(path, func(t *testing.T) {
			root := t.TempDir()
			migrationWrite(t, filepath.Join(root, path), "retained\n")
			out, err := linuxInstaller(t, root, "--check", "")
			if err == nil || !strings.Contains(string(out), "migration requires review") {
				t.Fatalf("partial installation treated as fresh: %v %s", err, out)
			}
			data, err := os.ReadFile(filepath.Join(root, path))
			if err != nil || string(data) != "retained\n" {
				t.Fatal("partial install changed before review")
			}
		})
	}
}

func TestLinuxMigrationRejectsShadowingUnit(t *testing.T) {
	root := t.TempDir()
	shadow := filepath.Join(root, "run/systemd/generator.early/freefsm.service")
	original := "[Service]\nEnvironmentFile=/etc/private-canary.conf\nExecStart=/legacy/private-canary\nUser=root\nGroup=root\n"
	migrationWrite(t, shadow, original)
	review, err := linuxInstaller(t, root, "--review", "")
	if err == nil {
		out, installErr := linuxInstaller(t, root, "install", strings.TrimSpace(string(review)))
		if installErr == nil {
			t.Fatalf("approved installation accepted a higher-priority legacy unit: %s", out)
		}
	} else if !strings.Contains(string(review), "higher-priority") || strings.Contains(string(review), "canary") {
		t.Fatalf("unexpected rejection: %v %s", err, review)
	}
	data, err := os.ReadFile(shadow)
	if err != nil || string(data) != original {
		t.Fatal("shadowing unit was modified")
	}
	for _, path := range []string{"etc/freefsm.conf", "etc/systemd/system/freefsm.service", "var/lib/freefsm"} {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatalf("rejected migration mutated %s", path)
		}
	}
}

func migrationTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		tree[path] = fmt.Sprintf("%s:%x", info.Mode(), sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestLinuxAlternateUnitSearchPrecedence(t *testing.T) {
	// Match systemd's system-unit search order, not just generator.early.
	for _, tc := range []struct {
		path    string
		shadows bool
	}{
		{"etc/systemd/system.control", true},
		{"run/systemd/system.control", true},
		{"run/systemd/transient", true},
		{"run/systemd/generator.early", true},
		{"etc/systemd/system.attached", false},
		{"run/systemd/system", false},
		{"run/systemd/system.attached", false},
		{"run/systemd/generator", false},
		{"usr/local/lib/systemd/system", false},
		{"usr/lib/systemd/system", false},
		{"lib/systemd/system", false},
		{"run/systemd/generator.late", false},
	} {
		for _, compatible := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/compatible=%t", tc.path, compatible), func(t *testing.T) {
				root := t.TempDir()
				if out, err := linuxInstaller(t, root, "install", ""); err != nil {
					t.Fatalf("initial managed install: %v %s", err, out)
				}
				managed := filepath.Join(root, "etc/systemd/system/freefsm.service")
				managedBytes, err := os.ReadFile(managed)
				if err != nil {
					t.Fatal(err)
				}
				// Preserve an installed binary as well as the config/unit when
				// rejecting a reviewed reinstall before any destination mutation.
				migrationWrite(t, filepath.Join(root, "usr/local/bin/freefsm"), "retained binary")
				beforeReview, err := linuxInstaller(t, root, "--review", "")
				if err != nil {
					t.Fatalf("initial review: %v %s", err, beforeReview)
				}
				alternate := filepath.Join(root, tc.path, "freefsm.service")
				contents := "[Service]\nEnvironmentFile=/etc/private-canary.conf\nExecStart=/legacy/private-canary\nUser=root\nGroup=root\n"
				if compatible {
					contents = string(managedBytes)
				}
				migrationWrite(t, alternate, contents)
				before := migrationTree(t, root)
				if tc.shadows {
					for _, action := range []string{"--review", "--check", "install"} {
						out, err := linuxInstaller(t, root, action, strings.TrimSpace(string(beforeReview)))
						if err == nil || !strings.Contains(string(out), "higher-priority") || strings.Contains(string(out), "canary") {
							t.Fatalf("%s did not reject shadow secret-free: %v %s", action, err, out)
						}
						if !reflect.DeepEqual(before, migrationTree(t, root)) {
							t.Fatal("shadow rejection mutated installation")
						}
					}
				} else {
					review, err := linuxInstaller(t, root, "--review", "")
					if err != nil {
						t.Fatalf("lower-priority review: %v %s", err, review)
					}
					// Review really binds alternate contents, rather than merely
					// relying on its path or existence.
					migrationWrite(t, alternate, contents+"# changed after review\n")
					if out, err := linuxInstaller(t, root, "install", strings.TrimSpace(string(review))); err == nil {
						t.Fatalf("changed alternate accepted under stale review: %s", out)
					}
					migrationWrite(t, alternate, contents)
					if out, err := linuxInstaller(t, root, "install", strings.TrimSpace(string(review))); err != nil {
						t.Fatalf("reviewed lower-priority unit rejected: %v %s", err, out)
					}
					data, err := os.ReadFile(alternate)
					if err != nil || string(data) != contents {
						t.Fatal("shadowed lower-priority unit was modified")
					}
					data, err = os.ReadFile(managed)
					if err != nil || string(data) != string(managedBytes) {
						t.Fatal("managed parser/identity unit changed")
					}
				}
			})
		}
	}
}
