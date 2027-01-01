package deploy_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func gnuMake(t *testing.T) string {
	t.Helper()
	name := "make"
	if runtime.GOOS == "freebsd" {
		name = "gmake"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFreeBSDInstallProtectsAndPreservesLiveConfig(t *testing.T) {
	root := t.TempDir()
	install := func() {
		t.Helper()
		cmd := exec.Command("sh", "freebsd/install.sh", root, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("install: %v: %s", err, out)
		}
	}
	install()
	config := filepath.Join(root, "usr/local/etc/freefsm.conf")
	stat, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0600 {
		t.Fatalf("live config mode %o; want 600", stat.Mode().Perm())
	}
	owner := stat.Sys().(*syscall.Stat_t)
	if int(owner.Uid) != os.Getuid() || int(owner.Gid) != os.Getgid() {
		t.Fatal("live config not owned by selected service identity")
	}
	// A second installation preserves secrets while tightening legacy modes.
	if err := os.WriteFile(config, []byte("retained-operator-config\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0644); err != nil {
		t.Fatal(err)
	}
	install()
	value, err := os.ReadFile(config)
	if err != nil || string(value) != "retained-operator-config\n" {
		t.Fatal("operator configuration overwritten")
	}
	stat, err = os.Stat(config)
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("legacy config permissions not restricted")
	}
	if _, err := os.Stat(filepath.Join(root, "usr/local/etc/rc.d/freefsm")); err != nil {
		t.Fatal("missing third-party rc.d service", err)
	}
	for _, path := range []string{"var/db/freefsm/state", "var/db/freefsm/uploads", "var/log/freefsm"} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(gnuMake(t), "-C", "..", "install-freebsd", "DESTDIR="+root, "SERVICE_USER="+strconv.Itoa(os.Getuid()), "SERVICE_GROUP="+strconv.Itoa(os.Getgid()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("staged Makefile install: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "usr/local/bin/freefsm")); err != nil {
		t.Fatal(err)
	}
}

func TestFreeBSDInstallRejectsConfigSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "operator-file")
	if err := os.WriteFile(target, []byte("retained"), 0644); err != nil {
		t.Fatal(err)
	}
	// Establish the exact mode even when the test runner has a restrictive umask.
	if err := os.Chmod(target, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr/local/etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "usr/local/etc/freefsm.conf")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "freebsd/install.sh", root, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()))
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("symlink accepted: %s", out)
	} else if !strings.Contains(string(out), "Live FreeFSM configuration must be a regular file, not a symlink") {
		t.Fatalf("unexpected install failure: %v: %s", err, out)
	}
	stat, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0644 {
		t.Fatalf("symlink target mode %o; want 644", stat.Mode().Perm())
	}
	if value, err := os.ReadFile(target); err != nil || string(value) != "retained" {
		t.Fatalf("symlink target content modified: %q: %v", value, err)
	}
}

func TestFreeBSDStopReportsSupervisorOutcome(t *testing.T) {
	rc, err := os.ReadFile("freebsd/freefsm")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the shipped stop command without an rc daemon or real signals.
	script := strings.Replace(string(rc), ". /etc/rc.subr", `
load_rc_config() { :; }
run_rc_command() { pidfile=$TEST_PIDFILE; "$stop_cmd"; }
pgrep() {
    [ "$*" = "-L -F $pidfile -U root -fx $supervisor_title" ] || exit 2
    [ "$scenario" != stale ] || return 1
    cat "$pidfile"
}
pkill() {
    echo "pkill" >> "$trace"
    [ "$*" = "-TERM -L -F $pidfile -U root -s 1234 -fx $supervisor_title" ] &&
        [ "$scenario" != denied ]
}
kill() {
    echo "kill $*" >> "$trace"
    case "$*" in
        "-0 1234") [ "$scenario" = running ] || [ "$scenario" = zombie ];;
        *) return 2;;
    esac
}
pwait() {
    echo "pwait $*" >> "$trace"
    # Plain pwait succeeds while a zombie is still visible to kill -0.
    if [ "$1" = -r ]; then
        shift
        if [ "$scenario" = zombie ]; then scenario=stopped; fi
    fi
    [ "$*" = "-t 35 1234" ] && [ "$scenario" != timeout ]
}
`, 1)
	for _, tc := range []struct {
		scenario string
		wantOK   bool
		trace    string
	}{
		{"stale", false, ""},
		{"denied", false, "pkill\n"},
		{"timeout", false, "pkill\npwait -r -t 35 1234\n"},
		{"running", false, "pkill\npwait -r -t 35 1234\nkill -0 1234\n"},
		{"zombie", true, "pkill\npwait -r -t 35 1234\nkill -0 1234\n"},
		{"stopped", true, "pkill\npwait -r -t 35 1234\nkill -0 1234\n"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			root := t.TempDir()
			pidfile, trace := filepath.Join(root, "service.pid"), filepath.Join(root, "trace")
			migrationWrite(t, pidfile, "1234\n")
			migrationWrite(t, trace, "")
			cmd := exec.Command("sh", "-c", script, "rc", "stop")
			cmd.Env = append(os.Environ(), "TEST_PIDFILE="+pidfile, "trace="+trace, "scenario="+tc.scenario)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.wantOK {
				t.Fatalf("stop: %v: %s", err, out)
			}
			got, err := os.ReadFile(trace)
			if err != nil || string(got) != tc.trace {
				t.Fatalf("command trace %q: %v", got, err)
			}
			if _, err := os.Stat(pidfile); err != nil {
				t.Fatalf("stop removed daemon-owned pidfile: %v", err)
			}
		})
	}
}

func TestFreeBSDInstallPreservesAndRepairsExistingLog(t *testing.T) {
	root := t.TempDir()
	log := filepath.Join(root, "var/log/freefsm/freefsm.log")
	if err := os.MkdirAll(filepath.Dir(log), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte("retained service history\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "freebsd/install.sh", root, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install: %v: %s", err, out)
	}
	data, err := os.ReadFile(log)
	if err != nil || string(data) != "retained service history\n" {
		t.Fatal("existing log lost", err)
	}
	stat, err := os.Stat(log)
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("existing log permissions not repaired", err)
	}
}

func TestLinuxStagedInstallProvidesWritableLogAndRecoveryRoots(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("sh", "linux/install.sh", root, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Linux staging: %v: %s", err, out)
	}
	for _, path := range []string{"var/log/freefsm", "var/lib/freefsm", "var/lib/freefsm/uploads", "var/lib/freefsm/state"} {
		stat, err := os.Stat(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		owner := stat.Sys().(*syscall.Stat_t)
		if int(owner.Uid) != os.Getuid() || int(owner.Gid) != os.Getgid() || stat.Mode().Perm()&0200 == 0 {
			t.Fatalf("service cannot write %s", path)
		}
	}
	config := filepath.Join(root, "etc/freefsm.conf")
	stat, err := os.Stat(config)
	if err != nil || stat.Mode().Perm() != 0640 {
		t.Fatal("Linux application config must be operator-owned and group-readable", err)
	}
	if err := os.WriteFile(config, []byte("retained-config"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(gnuMake(t), "-C", "..", "install-linux", "DESTDIR="+root, "SERVICE_USER="+strconv.Itoa(os.Getuid()), "SERVICE_GROUP="+strconv.Itoa(os.Getgid()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("staged Linux Makefile: %v: %s", err, out)
	}
	value, err := os.ReadFile(config)
	if err != nil || string(value) != "retained-config" {
		t.Fatal("Linux live config overwritten")
	}
	if _, err := os.Stat(filepath.Join(root, "etc/systemd/system/freefsm.service")); err != nil {
		t.Fatal(err)
	}
}

func TestPrebuiltInstall(t *testing.T) {
	for _, platform := range []string{"linux", "freebsd"} {
		t.Run(platform, func(t *testing.T) {
			temp := t.TempDir()
			root := filepath.Join(temp, "staged host")
			artifact := filepath.Join(temp, "selected artifact")
			write := func(path, value string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), mode); err != nil {
					t.Fatal(err)
				}
			}
			// A forbidden command must leave evidence even if its failure is ignored.
			marker := filepath.Join(temp, "forbidden-command")
			sentinel := "#!/bin/sh\nprintf invoked > '" + marker + "'\nexit 99\n"
			bin := filepath.Join(temp, "sentinels")
			if err := os.Mkdir(bin, 0755); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"go", "systemctl", "service"} {
				write(filepath.Join(bin, name), sentinel, 0755)
			}
			run := func(selected string) ([]byte, error) {
				t.Helper()
				cmd := exec.Command(gnuMake(t), "-C", "..", "install-"+platform+"-prebuilt",
					"ARTIFACT="+selected, "DESTDIR="+root,
					"GO="+filepath.Join(bin, "go"),
					"SERVICE_USER="+strconv.Itoa(os.Getuid()), "SERVICE_GROUP="+strconv.Itoa(os.Getgid()))
				cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				return cmd.CombinedOutput()
			}
			write(artifact, "exact selected bytes\x00\n", 0644)
			for _, invalid := range []string{"", filepath.Join(temp, "missing"), temp} {
				if out, err := run(invalid); err == nil {
					t.Fatalf("accepted invalid artifact %q: %s", invalid, out)
				}
				if _, err := os.Stat(root); !os.IsNotExist(err) {
					t.Fatalf("invalid artifact wrote destination: %v", err)
				}
			}
			if out, err := run(artifact); err != nil {
				t.Fatalf("prebuilt install: %v: %s", err, out)
			}
			config, state, unit := "etc/freefsm.conf", "var/lib/freefsm/state", "etc/systemd/system/freefsm.service"
			if platform == "freebsd" {
				config, state, unit = "usr/local/etc/freefsm.conf", "var/db/freefsm/state", "usr/local/etc/rc.d/freefsm"
			}
			write(filepath.Join(root, config), "operator secrets\n", 0600)
			write(filepath.Join(root, state, "retained"), "persistent state\n", 0600)
			write(artifact, "replacement bytes\x00\n", 0644)
			if out, err := run(artifact); err != nil {
				t.Fatalf("prebuilt reinstall: %v: %s", err, out)
			}
			installed := filepath.Join(root, "usr/local/bin/freefsm")
			for path, want := range map[string]string{
				installed:                              "replacement bytes\x00\n",
				filepath.Join(root, config):            "operator secrets\n",
				filepath.Join(root, state, "retained"): "persistent state\n",
			} {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("%s: got %q, want %q: %v", path, got, want, err)
				}
			}
			if stat, err := os.Stat(installed); err != nil || stat.Mode().Perm() != 0755 {
				t.Fatalf("installed executable mode: %v: %v", stat, err)
			}
			if _, err := os.Stat(filepath.Join(root, unit)); err != nil {
				t.Fatal(err)
			}
			empty := filepath.Join(temp, "empty artifact")
			write(empty, "", 0644)
			for _, invalid := range []string{"", filepath.Join(temp, "missing"), temp, empty} {
				if out, err := run(invalid); err == nil {
					t.Fatalf("accepted invalid artifact %q: %s", invalid, out)
				}
				got, err := os.ReadFile(installed)
				if err != nil || string(got) != "replacement bytes\x00\n" {
					t.Fatalf("invalid artifact replaced existing binary: %q: %v", got, err)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("compiler or service manager invoked: %v", err)
			}
		})
	}
}

func TestFreeBSDMakeInstallRefusesBeforeReplacement(t *testing.T) {
	for _, target := range []string{"install-freebsd", "install-freebsd-prebuilt"} {
		for _, tc := range []struct{ path, diagnostic string }{
			{"etc/rc.d/freefsm", "Legacy /etc/rc.d/freefsm exists"},
			{"usr/local/etc/freefsm.conf", "Live FreeFSM configuration must be a regular file"},
			{"var/log/freefsm/freefsm.log", "FreeFSM log must be a regular file"},
		} {
			t.Run(target+"/"+filepath.Base(tc.path), func(t *testing.T) {
				root, build := t.TempDir(), t.TempDir()
				candidate := filepath.Join(build, "freefsm")
				migrationWrite(t, candidate, "candidate")
				originals := map[string]string{
					"usr/local/bin/freefsm":             "previous executable",
					"usr/local/etc/rc.d/freefsm":        "previous rc script",
					"usr/local/etc/freefsm.conf.sample": "previous config sample",
					"var/db/freefsm/state/retained":     "previous state",
				}
				for path, value := range originals {
					migrationWrite(t, filepath.Join(root, path), value)
				}
				path := filepath.Join(root, tc.path)
				if tc.path == "etc/rc.d/freefsm" {
					migrationWrite(t, path, "legacy rc script")
				} else {
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(candidate, path); err != nil {
						t.Fatal(err)
					}
				}
				// Supply a completed build to exercise the normal install recipe.
				cmd := exec.Command(gnuMake(t), "-C", "..", "-o", "compile", target, "DESTDIR="+root,
					"BUILD_DIR="+build, "ARTIFACT="+candidate, "SERVICE_USER="+strconv.Itoa(os.Getuid()),
					"SERVICE_GROUP="+strconv.Itoa(os.Getgid()))
				if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), tc.diagnostic) {
					t.Fatalf("expected %q refusal: %v: %s", tc.diagnostic, err, out)
				}
				for path, want := range originals {
					got, err := os.ReadFile(filepath.Join(root, path))
					if err != nil || string(got) != want {
						t.Errorf("refusal changed %s: %v", path, err)
					}
				}
			})
		}
	}
}

func TestChecksumToolSelection(t *testing.T) {
	for _, tc := range []struct {
		name, selected, args string
		available            []string
		fail                 bool
	}{
		{"gnu", "sha256sum", "", []string{"sha256sum", "sha256", "shasum"}, false},
		{"native", "sha256", "-q ", []string{"sha256", "shasum"}, false},
		{"perl", "shasum", "-a 256 ", []string{"shasum"}, false},
		{"gnu-file-failure", "sha256sum", "", []string{"sha256sum", "sha256", "shasum"}, true},
		{"native-file-failure", "sha256", "-q ", []string{"sha256", "shasum"}, true},
		{"unavailable", "", "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "calls")
			for _, name := range tc.available {
				code := "#!/bin/sh\nprintf '%s\\n' '" + name + "' \"$@\" >> '" + log + "'\n"
				if tc.fail && name == tc.selected {
					code += "exit 42\n"
				}
				if err := os.WriteFile(filepath.Join(bin, name), []byte(code), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(gnuMake(t), "-C", "..", "checksum", "BUILD_DIR=path with spaces", "PATH="+bin)
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fail {
				t.Fatalf("checksum: %v: %s", err, out)
			}
			if tc.selected == "" {
				if !strings.Contains(string(out), "No SHA256 tool available") {
					t.Fatalf("missing diagnostic: %s", out)
				}
				return
			}
			got, err := os.ReadFile(log)
			want := tc.selected + "\n" + strings.ReplaceAll(tc.args, " ", "\n") + "path with spaces/freefsm\n"
			if err != nil || string(got) != want {
				t.Fatalf("tool calls: %q, want %q: %v", got, want, err)
			}
		})
	}
}
