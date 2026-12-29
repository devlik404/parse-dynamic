package local

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenObjectWithinRoot(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "alto")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "report.txt"), []byte("record"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.OpenObject(context.Background(), "alto", "report.txt")
	if err != nil {
		t.Fatalf("OpenObject() error = %v", err)
	}
	defer stream.Close()
	content, err := io.ReadAll(stream)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "record" {
		t.Fatalf("content = %q", content)
	}
}

func TestOpenObjectRejectsPathOutsideRoot(t *testing.T) {
	client, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.OpenObject(context.Background(), "/tmp", "report.txt")
	if err == nil || !strings.Contains(err.Error(), "outside WORKER_LOCAL_ROOT") {
		t.Fatalf("OpenObject() error = %v", err)
	}
}

func TestOpenObjectRejectsFilenameTraversal(t *testing.T) {
	client, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.OpenObject(context.Background(), ".", "../report.txt")
	if err == nil || !strings.Contains(err.Error(), "invalid local file name") {
		t.Fatalf("OpenObject() error = %v", err)
	}
}
