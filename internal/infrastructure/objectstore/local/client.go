package local

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Client exposes server-local files through the same streaming port used by
// the parser. If root is configured, LocalPath cannot escape that directory.
type Client struct {
	root string
}

func New(root string) (*Client, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return &Client{}, nil
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve WORKER_LOCAL_ROOT: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(absolute))
	if err != nil {
		return nil, fmt.Errorf("resolve WORKER_LOCAL_ROOT symlinks: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("inspect WORKER_LOCAL_ROOT: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("WORKER_LOCAL_ROOT is not a directory")
	}
	return &Client{root: resolved}, nil
}

func (c *Client) OpenObject(ctx context.Context, objectPath, fileName string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	objectPath = strings.TrimSpace(objectPath)
	fileName = strings.TrimSpace(fileName)
	if objectPath == "" || fileName == "" {
		return nil, fmt.Errorf("local path and file name are required")
	}
	if fileName == "." || fileName == ".." || filepath.Base(fileName) != fileName || strings.ContainsAny(fileName, `/\\`) {
		return nil, fmt.Errorf("invalid local file name %q", fileName)
	}

	var candidate string
	if filepath.IsAbs(objectPath) {
		candidate = filepath.Join(filepath.Clean(objectPath), fileName)
	} else if c.root != "" {
		candidate = filepath.Join(c.root, filepath.Clean(objectPath), fileName)
	} else {
		absolute, err := filepath.Abs(filepath.Join(filepath.Clean(objectPath), fileName))
		if err != nil {
			return nil, fmt.Errorf("resolve local file: %w", err)
		}
		candidate = absolute
	}
	candidate = filepath.Clean(candidate)
	if c.root != "" {
		if err := ensureWithinRoot(c.root, candidate); err != nil {
			return nil, err
		}
	}

	file, err := os.Open(candidate)
	if err != nil {
		return nil, fmt.Errorf("open local file %q: %w", candidate, err)
	}
	if c.root != "" {
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("resolve local file symlinks: %w", err)
		}
		if err := ensureWithinRoot(c.root, resolved); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	return file, nil
}

func ensureWithinRoot(root, candidate string) error {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return fmt.Errorf("validate local file path: %w", err)
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("local file path %q is outside WORKER_LOCAL_ROOT", candidate)
	}
	return nil
}
