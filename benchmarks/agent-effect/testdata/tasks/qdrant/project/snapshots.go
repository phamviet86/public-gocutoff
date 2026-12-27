package vectors

import (
	"context"

	"github.com/qdrant/go-client/qdrant"
)

// Rotate creates a snapshot and keeps only the newest keep snapshots.
func Rotate(ctx context.Context, c *qdrant.Client, collection string, keep int) (string, error) {
	panic("not implemented")
}
