package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCredentialReviewInputPrivacy(t *testing.T) {
	t.Run("same-user anonymous pipe", func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		if _, err := writer.WriteString("[]"); err != nil {
			t.Fatal(err)
		}
		writer.Close()
		if _, err := readCredentialReview(reader); err != nil {
			t.Fatal(err)
		}
	})
	for _, tc := range []struct {
		name string
		mode os.FileMode
		want bool
	}{
		{"private filesystem FIFO", 0600, true},
		{"group-readable filesystem FIFO", 0640, false},
		{"world-writable filesystem FIFO", 0602, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "review")
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteString("[]"); err != nil {
				t.Fatal(err)
			}
			writer.Close()
			_, err = readCredentialReview(reader)
			if tc.want && err != nil || !tc.want && (err == nil || !strings.Contains(err.Error(), "owner-only")) {
				t.Fatalf("unexpected review input result: %v", err)
			}
		})
	}
}
