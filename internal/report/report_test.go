package report

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/orivstelq/ordergauge"
)

func TestReportPreservesTextWithoutEmittingTags(t *testing.T) {
	trace := ordergauge.History{Version: 1, Model: "queue", Operations: []ordergauge.Operation{
		{ID: "<operator>", Client: "operator", Method: "enqueue", Call: 1, Input: ordergauge.String("<value>&")},
	}}
	var output bytes.Buffer
	err := Write(&output, trace, ordergauge.Result{Version: 1, Verdict: ordergauge.Linearizable})
	if err != nil {
		t.Fatal(err)
	}
	page := output.Bytes()
	if bytes.Contains(page, []byte("<operator>")) || bytes.Contains(page, []byte("<value>")) {
		t.Fatal("unescaped trace data appears as HTML")
	}
	start := []byte(`<script type="application/json" id="report-data">`)
	_, body, found := bytes.Cut(page, start)
	data, _, ended := bytes.Cut(body, []byte("</script>"))
	if !found || !ended {
		t.Fatal("embedded JSON missing")
	}
	var payload struct{ History ordergauge.History }
	if err := json.Unmarshal(data, &payload); err != nil || payload.History.Operations[0].ID != "<operator>" {
		t.Fatalf("payload changed: %s (%v)", data, err)
	}
}
