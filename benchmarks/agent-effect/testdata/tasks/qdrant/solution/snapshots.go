package vectors

import (
	"context"
	"fmt"
	"sort"

	"github.com/qdrant/go-client/qdrant"
)

// Rotate creates a snapshot and keeps only the newest keep snapshots.
func Rotate(ctx context.Context, c *qdrant.Client, collection string, keep int) (string, error) {
	created, err := c.CreateSnapshot(ctx, &qdrant.CreateSnapshotRequest{CollectionName: collection})
	if err != nil {
		return "", fmt.Errorf("create: %w", err)
	}
	list, err := c.ListSnapshots(ctx, collection)
	if err != nil {
		return "", fmt.Errorf("list: %w", err)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].GetCreationTime().AsTime().After(list[j].GetCreationTime().AsTime())
	})
	for i := keep; i < len(list); i++ {
		if err := c.DeleteSnapshot(ctx, &qdrant.DeleteSnapshotRequest{CollectionName: collection, SnapshotName: list[i].GetName()}); err != nil {
			return "", fmt.Errorf("delete: %w", err)
		}
	}
	return created.GetName(), nil
}
