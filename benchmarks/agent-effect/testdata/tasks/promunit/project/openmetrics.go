package export

import (
	"io"

	dto "github.com/prometheus/client_model/go"
)

// WriteOpenMetrics writes the families in the OpenMetrics text format.
func WriteOpenMetrics(w io.Writer, families []*dto.MetricFamily) error {
	panic("not implemented")
}
