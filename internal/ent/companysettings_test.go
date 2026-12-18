package ent_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/freefsm-project/freefsm/internal/ent"
)

func TestCompanySettingsRedactsSMTPPassword(t *testing.T) {
	const plaintext = "legacy-smtp-formatting-canary"
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	encrypted, err := credentials.Seal(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	for name, password := range map[string]string{"legacy": plaintext, "encrypted": encrypted} {
		t.Run(name, func(t *testing.T) {
			settings := &ent.CompanySettings{SMTPPassword: password}
			body, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "smtp_password") || strings.Contains(string(body), password) {
				t.Error("JSON includes SMTP credential")
			}
			display := settings.String()
			if !strings.Contains(display, "smtp_password=<sensitive>") || strings.Contains(display, password) {
				t.Error("String() did not redact SMTP credential")
			}
			for _, format := range []string{"%v", "%+v", "%#v"} {
				for _, value := range []any{settings, *settings} {
					text := fmt.Sprintf(format, value)
					if strings.Contains(text, password) || !strings.Contains(text, "smtp_password=<sensitive>") {
						t.Errorf("%s on %T did not redact SMTP credential", format, value)
					}
				}
			}
		})
	}
}
