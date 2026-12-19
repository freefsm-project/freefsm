package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

// Admission verifies the installed generation even when no archive is staged.
// Stream settings one at a time; early schemas may lack the SMTP column.
func (m *Manager) verifyInstalledCredentials(ctx context.Context, forArchive bool) error {
	c, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	// Legacy plaintext must remain recoverable by backup. Startup preflight
	// and archive validation separately reject it for use or restore.
	var hasColumn bool
	if err := c.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_attribute WHERE attrelid='public.company_settings'::regclass AND attname='smtp_password' AND NOT attisdropped)`).Scan(&hasColumn); err != nil || !hasColumn {
		return err
	}
	rows, err := c.Query(ctx, `SELECT CASE WHEN NOT $1 OR octet_length(smtp_password) <= $2 THEN smtp_password END
		FROM public.company_settings WHERE smtp_password LIKE 'aesgcm:%'`, forArchive, maxArchiveCredential)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var value *string
		if err := rows.Scan(&value); err != nil {
			return err
		}
		if value == nil {
			return engineFailure(FailureProviderSize, "encrypted credential exceeds per-value archive limit")
		}
		if err := verifyProviderCredential(*value); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Compare the live settings by primary key against the reviewed COPY stream.
// Only one decrypted credential is verified at a time, even for a format-1
// archive without a manifest inventory.
func (m *Manager) verifyRestoredCredentials(ctx context.Context, j *job) error {
	c, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	var checked int64
	digest, err := validatePayload(ctx, j.dir, &j.manifest, func(rawID, want string) error {
		decoded, err := decodeCredentialField(rawID)
		if err != nil {
			return err
		}
		id, err := strconv.ParseInt(decoded, 10, 64)
		if err != nil {
			return engineFailure(FailureArchiveFormat, "invalid credential row identifier")
		}
		// A damaged restored row need not satisfy the reviewed bound. Check
		// its size before hashing in PostgreSQL; only a digest crosses the wire.
		var actual []byte
		err = c.QueryRow(ctx, `SELECT (SELECT CASE WHEN octet_length(smtp_password)=$2 THEN sha256(convert_to(smtp_password,'UTF8')) END FROM public.company_settings WHERE id=$1)`, id, len(want)).Scan(&actual)
		if err != nil {
			return err
		}
		expected := sha256.Sum256([]byte(want))
		if !bytes.Equal(actual, expected[:]) {
			return engineFailure(FailureArchiveIntegrity, "restored credential differs from reviewed row")
		}
		checked++
		return nil
	})
	if err != nil {
		return err
	}
	var actual int64
	// Early compatible schemas need not have the SMTP column. Avoid building
	// a JSON copy of each settings row just to count nonempty text values.
	var hasColumn bool
	if err = c.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_attribute WHERE attrelid='public.company_settings'::regclass AND attname='smtp_password' AND NOT attisdropped)`).Scan(&hasColumn); err != nil {
		return err
	}
	if hasColumn {
		if err = c.QueryRow(ctx, `SELECT count(*) FROM public.company_settings WHERE smtp_password<>''`).Scan(&actual); err != nil {
			return err
		}
	}
	if actual != checked || digest != j.dataDigest {
		return engineFailure(FailureArchiveIntegrity, "restored credentials differ from reviewed payload")
	}
	return nil
}

func verifyProviderCredential(value string) error {
	err := credentials.Verify(value)
	if errors.Is(err, credentials.ErrReview) {
		return engineFailure(FailureProviderFormat, "provider credential format requires review")
	}
	if err != nil {
		return engineFailure(FailureProviderKey, "provider credential key unavailable")
	}
	return nil
}

// Decode the COPY field in pieces: arbitrary legacy plaintext must remain
// recoverable in a backup without consuming its size in memory. Only a
// recognized envelope is buffered for the standard one-shot AES-GCM check.
type credentialField struct {
	raw         []byte
	value       strings.Builder
	discard     bool
	size        int
	base64Chars int
}

// Shipped encrypted-credential writers put every recognized envelope in
// the 32 MiB manifest. No individual envelope they archived exceeded this.
const maxArchiveCredential = 32 << 20
const credentialPrefix = "aesgcm:v1:"

func (f *credentialField) add(ch byte, review *payloadReview) error {
	if f.discard {
		return nil
	}
	f.raw = append(f.raw, ch)
	if len(f.raw) < 64<<10 {
		return nil
	}
	return f.decode(review, false)
}

func (f *credentialField) decode(review *payloadReview, final bool) error {
	part, n, err := decodeCredentialChunk(string(f.raw), final)
	if err != nil {
		return err
	}
	f.raw = f.raw[:copy(f.raw, f.raw[n:])]
	body := part
	if f.size == 0 {
		if !strings.HasPrefix(part, credentialPrefix) {
			if review.capture && !strings.HasPrefix(part, "aesgcm:") {
				f.discard = true
				return nil
			}
			return engineFailure(FailureProviderFormat, "provider credential format requires review")
		}
		body = part[len(credentialPrefix):]
	}
	if len(part) > maxArchiveCredential-f.size {
		return engineFailure(FailureProviderSize, "encrypted credential exceeds per-value archive limit")
	}
	f.size += len(part)
	// RawStdEncoding accepts the standard alphabet without padding and ignores
	// CR/LF. Check while streaming, including when optional metadata is omitted.
	for i := 0; i < len(body); i++ {
		ch := body[i]
		switch {
		case ch == '\r' || ch == '\n':
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '+' || ch == '/':
			f.base64Chars++
		default:
			return engineFailure(FailureProviderFormat, "invalid provider credential encoding")
		}
	}
	if review.capture && review.credentialBytes+f.size+3 > maxManifest {
		review.credentials = nil
		review.omitInventory = true
		f.value.Reset()
	}
	if !review.omitInventory {
		f.value.WriteString(part)
	}
	return nil
}

func (f *credentialField) finish(review *payloadReview, id string) error {
	defer func() { *f = credentialField{raw: f.raw[:0]} }()
	if f.discard {
		return nil
	}
	if f.size == 0 && (len(f.raw) == 0 || string(f.raw) == `\N`) {
		return nil
	}
	if len(f.raw) > 0 {
		if err := f.decode(review, true); err != nil {
			return err
		}
	}
	if f.discard {
		return nil
	}
	// An AES-GCM envelope contains a 12-byte nonce and a 16-byte tag.
	if f.base64Chars%4 == 1 || base64.RawStdEncoding.DecodedLen(f.base64Chars) < 12+16 {
		return engineFailure(FailureProviderFormat, "incomplete provider credential encoding")
	}
	if review.omitInventory {
		return nil
	}
	return review.recordCredential(id, f.value.String())
}
