package export

import (
	"bytes"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

func ptr[T any](v T) *T { return &v }

func TestHiddenOpenMetrics(t *testing.T) {
	fam := []*dto.MetricFamily{{
		Name: ptr("disk_size_bytes"), Help: ptr("Disk size."), Unit: ptr("bytes"), Type: dto.MetricType_GAUGE.Enum(),
		Metric: []*dto.Metric{{Gauge: &dto.Gauge{Value: ptr(42.0)}}},
	}}
	var buf bytes.Buffer
	if err := WriteOpenMetrics(&buf, fam); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"# UNIT disk_size_bytes bytes\n", "disk_size_bytes 42"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if !strings.HasSuffix(out, "# EOF\n") || strings.Count(out, "# EOF") != 1 {
		t.Errorf("bad end: %s", out)
	}
}
