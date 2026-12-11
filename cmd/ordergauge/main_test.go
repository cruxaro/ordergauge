package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/orivstelq/ordergauge"
)

func TestCommands(t *testing.T) {
	for _, trial := range []struct {
		name    string
		flags   []string
		input   string
		status  int
		verdict ordergauge.Verdict
	}{
		{"bad JSON", []string{"check"}, "bad", 64, ""},
		{"completed", []string{"check"}, `{"version":1,"model":"register","operations":[{"id":"a","client":"A","method":"read","call":1,"return":2,"output":null}]}`, 0, ordergauge.Linearizable},
		{"violation", []string{"check"}, `{"version":1,"model":"register","operations":[{"id":"a","client":"A","method":"read","call":1,"return":2,"output":4}]}`, 1, ordergauge.Nonlinearizable},
		{"budget", []string{"check", "-work", "1"}, `{"version":1,"model":"counter","operations":[{"id":"a","client":"A","method":"read","call":1,"return":2,"output":0}]}`, 2, ordergauge.Indeterminate},
		{"export violation", []string{"report"}, `{"version":1,"model":"register","operations":[{"id":"a","client":"A","method":"read","call":1,"return":2,"output":4}]}`, 0, ""},
	} {
		t.Run(trial.name, func(t *testing.T) {
			var stdout bytes.Buffer
			status, err := run(context.Background(), append(trial.flags, "-"), strings.NewReader(trial.input), &stdout, io.Discard)
			if status != trial.status || (err != nil) != (status == 64) {
				t.Fatalf("status %d, %v", status, err)
			}
			if trial.verdict != "" {
				var report ordergauge.Result
				if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || report.Verdict != trial.verdict {
					t.Fatalf("invalid result %s: %v", stdout.Bytes(), err)
				}
			}
			if trial.flags[0] == "report" && !bytes.HasPrefix(stdout.Bytes(), []byte("<!doctype html>")) {
				t.Fatal("report did not render HTML")
			}
		})
	}
}
