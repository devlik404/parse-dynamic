package port

import (
	"context"
	"io"
)

// ObjectStore provides streaming, read-only access to source files.
type ObjectStore interface {
	OpenObject(ctx context.Context, objectPath, fileName string) (io.ReadCloser, error)
}
