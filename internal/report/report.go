// Package report renders a self-contained operation-history workbench.
package report

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"

	"github.com/orivstelq/ordergauge"
)

//go:embed report.html
var template []byte

// Write embeds escaped JSON in the offline report.
func Write(w io.Writer, history ordergauge.History, result ordergauge.Result) error {
	payload, err := json.Marshal(struct {
		History ordergauge.History `json:"history"`
		Result  ordergauge.Result  `json:"result"`
	}{history, result})
	if err != nil {
		return err
	}
	start, end, _ := bytes.Cut(template, []byte("<!-- REPORT_DATA -->"))
	for _, part := range [][]byte{start, payload, end} {
		n, err := w.Write(part)
		if err != nil {
			return err
		}
		if n != len(part) {
			return io.ErrShortWrite
		}
	}
	return nil
}
