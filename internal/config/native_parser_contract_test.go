package config

import (
	"os"
	"testing"
)

// Both service adapters must enter this same application parser. These fixtures
// retain the real native divergence probes as an explicit dotenv contract.
func TestNativeFileParserContract(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{"double-dollar", `"$NATIVE107_UNSET.log"`, ".log"},
		{"single-dollar", `'$NATIVE107_UNSET.log'`, "$NATIVE107_UNSET.log"},
		{"inline-comment", `inline.log # comment`, "inline.log"},
		{"quoted-hash", `"literal#hash.log"`, "literal#hash.log"},
		{"quoted-space", `"literal space.log"`, "literal space.log"},
		{"escaped-dollar", `"\$NATIVE107_UNSET.log"`, "$NATIVE107_UNSET.log"},
		{"escape", `"first\nsecond"`, "first\nsecond"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedConfig(t)
			t.Setenv("NATIVE107_UNSET", "inherited-is-not-file-interpolation")
			if err := os.WriteFile("native.conf", []byte("FREEFSM_LOG_FILE="+tc.value+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := LoadFile("native.conf"); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.LogFile != tc.want {
				t.Fatal("native dotenv decoding changed")
			}
		})
	}
}

func TestNativeEnvironmentPrecedesBothFiles(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
		present           bool
	}{
		{"unset", "", "file$literal # value", false},
		{"empty", "", "", true},
		{"value", "environment$literal # value", "environment$literal # value", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedConfig(t)
			if tc.present {
				t.Setenv("FREEFSM_DB_PASSWORD", tc.value)
			}
			for file, contents := range map[string]string{
				"native.conf": "FREEFSM_DB_PASSWORD='file$literal # value'\n",
				".env":        "FREEFSM_DB_PASSWORD=implicit\n",
			} {
				if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := LoadFile("native.conf"); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DBPassword != tc.want {
				t.Fatal("environment > explicit > implicit precedence changed")
			}
		})
	}
}
