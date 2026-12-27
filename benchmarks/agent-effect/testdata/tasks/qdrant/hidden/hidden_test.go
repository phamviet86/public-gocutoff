package vectors

import (
	"context"
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fake struct {
	qdrant.UnimplementedSnapshotsServer
	snaps map[string]time.Time
	bad   bool
}

func (f *fake) Create(_ context.Context, r *qdrant.CreateSnapshotRequest) (*qdrant.CreateSnapshotResponse, error) {
	f.bad = f.bad || r.GetCollectionName() != "docs"
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	f.snaps["new"] = now
	return &qdrant.CreateSnapshotResponse{SnapshotDescription: &qdrant.SnapshotDescription{Name: "new", CreationTime: timestamppb.New(now)}}, nil
}

func (f *fake) List(_ context.Context, r *qdrant.ListSnapshotsRequest) (*qdrant.ListSnapshotsResponse, error) {
	f.bad = f.bad || r.GetCollectionName() != "docs"
	var names []string
	for n := range f.snaps {
		names = append(names, n)
	}
	sort.Strings(names)
	out := &qdrant.ListSnapshotsResponse{}
	for _, n := range names {
		out.SnapshotDescriptions = append(out.SnapshotDescriptions, &qdrant.SnapshotDescription{Name: n, CreationTime: timestamppb.New(f.snaps[n])})
	}
	return out, nil
}

func (f *fake) Delete(_ context.Context, r *qdrant.DeleteSnapshotRequest) (*qdrant.DeleteSnapshotResponse, error) {
	f.bad = f.bad || r.GetCollectionName() != "docs"
	delete(f.snaps, r.GetSnapshotName())
	return &qdrant.DeleteSnapshotResponse{}, nil
}

func TestHiddenRotate(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	day := func(d int) time.Time { return time.Date(2026, 5, d, 0, 0, 0, 0, time.UTC) }
	f := &fake{snaps: map[string]time.Time{"a": day(20), "b": day(1), "c": day(25), "d": day(10)}}
	srv := grpc.NewServer()
	qdrant.RegisterSnapshotsServer(srv, f)
	go srv.Serve(lis)
	defer srv.Stop()
	c, err := qdrant.NewClient(&qdrant.Config{Host: "127.0.0.1", Port: lis.Addr().(*net.TCPAddr).Port, SkipCompatibilityCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	name, err := Rotate(ctx, c, "docs", 3)
	if err != nil || name != "new" {
		t.Fatalf("Rotate = %q, %v", name, err)
	}
	var left []string
	for n := range f.snaps {
		left = append(left, n)
	}
	sort.Strings(left)
	if got := strings.Join(left, ","); got != "a,c,new" || f.bad {
		t.Fatalf("left %s, wrong collection %v", got, f.bad)
	}
}
