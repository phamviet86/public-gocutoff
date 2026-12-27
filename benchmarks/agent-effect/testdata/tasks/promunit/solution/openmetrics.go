package export

import (
	"io"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
)

// WriteOpenMetrics writes the families in the OpenMetrics text format.
func WriteOpenMetrics(w io.Writer, families []*dto.MetricFamily) error {
	f, err := expfmt.NewOpenMetricsFormat(expfmt.OpenMetricsVersion_1_0_0)
	if err != nil {
		return err
	}
	enc := expfmt.NewEncoder(w, f)
	for _, fam := range families {
		if err := enc.Encode(fam); err != nil {
			return err
		}
	}
	if c, ok := enc.(expfmt.Closer); ok {
		return c.Close()
	}
	return nil
}
