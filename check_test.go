package ordergauge

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestExamplesAndReplay(t *testing.T) {
	for _, scenario := range []struct {
		name string
		want Verdict
		size int
	}{
		{"pending-write", Linearizable, 0},
		{"queue-reversal", Nonlinearizable, 1},
		{"queue-stale-empty", Nonlinearizable, 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			file, err := os.Open("examples/" + scenario.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			h, err := Decode(file)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Check(context.Background(), h, nil, Limits{})
			if err != nil || got.Verdict != scenario.want {
				t.Fatalf("%#v, %v", got, err)
			}
			if got.Verdict == Linearizable {
				if len(got.Witness) != 3 || got.Witness[0].ID != "store-open" || !got.Witness[0].Pending {
					t.Fatalf("unexpected witness %+v", got.Witness)
				}
				if err := VerifyWitness(h, nil, got.Witness); err != nil {
					t.Fatal(err)
				}
				changed := slices.Clone(got.Witness)
				changed[0].Point = MaxInteger
				if VerifyWitness(h, nil, changed) == nil {
					t.Fatal("accepted a point outside its legal order")
				}
			} else {
				at := got.Counterexample
				if !at.OneMinimal || len(at.Operations) != scenario.size || len(at.Failure.Rejections) == 0 ||
					len(at.Original.Prefix) == 0 || len(at.Original.Rejections) == 0 {
					t.Fatalf("wrong counterexample %+v", at)
				}
				reduced := h
				reduced.Operations = at.Operations
				for i := range at.Operations {
					trial := reduced
					trial.Operations = slices.Delete(slices.Clone(at.Operations), i, i+1)
					result, err := Check(context.Background(), trial, nil, Limits{})
					if err != nil || result.Verdict != Linearizable {
						t.Fatalf("removing %q: %+v %v", at.Operations[i].ID, result, err)
					}
				}
			}
			again, err := Check(context.Background(), h, nil, Limits{})
			if err != nil || !reflect.DeepEqual(got, again) {
				t.Fatalf("nondeterministic report: %+v vs %+v, %v", got, again, err)
			}
		})
	}
}

func TestBudgetAndPendingPrecedence(t *testing.T) {
	h := History{1, "register", []Operation{
		completed("read-future", "read", "", 3, 4, "", Integer(7)),
		{ID: "late-write", Client: "other", Method: "write", Call: 5, Input: Integer(7)},
	}}
	check := func(limits Limits, want Verdict, reason string) {
		t.Helper()
		result, err := Check(context.Background(), h, nil, limits)
		if err != nil || result.Verdict != want || result.Reason != reason {
			t.Fatalf("want %s/%s got %+v (%v)", want, reason, result, err)
		}
	}
	check(Limits{}, Nonlinearizable, "")
	check(Limits{Work: 1}, Indeterminate, "work_budget")
	check(Limits{MemoryBytes: 1}, Indeterminate, "memory_budget")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := Check(ctx, h, nil, Limits{})
	if err != nil || result.Verdict != Indeterminate || result.Reason != "canceled" {
		t.Fatalf("cancellation: %+v %v", result, err)
	}
}

func completed(id, method, key string, call, end int64, input, output Value) Operation {
	return Operation{ID: id, Client: id, Method: method, Key: key, Call: call, Return: &end, Input: input, Output: output}
}

func TestExhaustivePermutationOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(184))
	const casesPerModel = 240
	for _, model := range []string{"register", "counter", "queue", "map"} {
		for trial := 0; trial < casesPerModel; trial++ {
			h := History{Version: 1, Model: model}
			n := rng.Intn(7) + 1
			order := rng.Perm(2 * n)
			for i := range n {
				id := fmt.Sprintf("op-%d", i)
				in, out := int64(order[2*i]+1), int64(order[2*i+1]+1)
				call, end := min(in, out), max(in, out)
				key := ""
				var method string
				var input, output Value
				query := rng.Intn(2) == 0
				value := Integer(int64(rng.Intn(3)))
				switch model {
				case "register":
					method, input, output = "write", value, Boolean(true)
					if query {
						method, input, output = "read", "", rngValue(rng)
					}
				case "counter":
					method, input, output = "add", value, Integer(int64(rng.Intn(8)))
					if query {
						method, input = "read", ""
					}
				case "queue":
					method, input, output = "enqueue", value, Boolean(true)
					if query {
						method, input, output = "dequeue", "", rngValue(rng)
					}
				case "map":
					key = []string{"amber", "ink", "silver"}[rng.Intn(3)]
					method, input, output = "put", value, rngValue(rng)
					if query {
						method, input = []string{"get", "delete"}[rng.Intn(2)], ""
					}
				}
				op := completed(id, method, key, call, end, input, output)
				if rng.Intn(4) == 0 {
					op.Return, op.Output = nil, ""
				}
				h.Operations = append(h.Operations, op)
			}
			actual, err := Check(context.Background(), h, nil, Limits{MinimizeAttempts: -1})
			want := oracle(h)
			if err != nil || (actual.Verdict == Linearizable) != want || actual.Verdict == Indeterminate {
				t.Fatalf("%s trial %d, want linearizable=%v, got %+v (%v) . %v", model, trial, want, actual, err, h.Operations)
			}
			if want {
				if err := VerifyWitness(h, nil, actual.Witness); err != nil {
					t.Fatalf("invalid %s trial %d witness: %v", model, trial, err)
				}
			}
		}
	}
}

func rngValue(rng *rand.Rand) Value {
	return []Value{Null, Integer(0), Integer(1), Integer(2)}[rng.Intn(4)]
}

// This oracle enumerates each subset of pending calls and every permutation.
// It filters complete permutations using pairwise precedence and replays a
// separate sequential reference with ordinary Go values.
func oracle(h History) bool {
	var mandatory, pending []Operation
	for _, op := range h.Operations {
		if op.Return == nil {
			pending = append(pending, op)
		} else {
			mandatory = append(mandatory, op)
		}
	}
	for mask := 0; mask < 1<<len(pending); mask++ {
		permutation := slices.Clone(mandatory)
		for i, op := range pending {
			if mask&(1<<i) != 0 {
				permutation = append(permutation, op)
			}
		}
		var find func(int) bool
		find = func(n int) bool {
			if n == len(permutation) {
				for i, op := range permutation {
					for _, later := range permutation[i+1:] {
						if later.Return != nil && *later.Return < op.Call {
							return false
						}
					}
				}
				return oracleReplay(h.Model, permutation)
			}
			for i := n; i < len(permutation); i++ {
				permutation[n], permutation[i] = permutation[i], permutation[n]
				if find(n + 1) {
					return true
				}
				permutation[n], permutation[i] = permutation[i], permutation[n]
			}
			return false
		}
		if find(0) {
			return true
		}
	}
	return false
}

func oracleReplay(model string, ops []Operation) bool {
	var register Value = Null
	var counter int64
	var queue []Value
	items := make(map[string]Value)
	for _, op := range ops {
		var output Value
		switch model {
		case "register":
			output = register
			if op.Method == "write" {
				register, output = op.Input, Boolean(true)
			}
		case "counter":
			if op.Method == "add" {
				change, _ := op.Input.Int()
				counter += change
			}
			output = Integer(counter)
		case "queue":
			output = Null
			if op.Method == "enqueue" {
				queue, output = append(queue, op.Input), Boolean(true)
			} else if len(queue) != 0 {
				output, queue = queue[0], queue[1:]
			}
		case "map":
			output = items[op.Key]
			if output == "" {
				output = Null
			}
			switch op.Method {
			case "put":
				items[op.Key] = op.Input
			case "delete":
				delete(items, op.Key)
			}
		}
		if op.Return != nil && op.Output != output {
			return false
		}
	}
	return true
}

func TestInvalidIntervalAndInput(t *testing.T) {
	for _, input := range []string{
		`{"version":1,"model":"register","operations":[{"id":"a","client":"p","method":"read","call":1,"return":2}]}`,
		`{"version":1,"model":"register","operations":[{"id":"a","client":"p","method":"write","call":1,"input":1},{"id":"b","client":"p","method":"read","call":2,"return":3,"output":1}]}`,
		`{"version":1,"model":"queue","operations":[{"id":"a","client":"p","method":"enqueue","call":1,"input":[3]}]}`,
		`{"version":1,"model":"map","operations":[]} []`,
		`{"Version":1,"model":"map","operations":[]}`,
		`{"version":1,"model":"register","model":"map","operations":[]}`,
		`{"version":1,"model":"map","operations":null}`,
		`{"version":1,"model":"register","operations":[{"id":"a","client":"p","method":"read","call":1,"call":2}]}`,
	} {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

type toggleModel struct{}

func (toggleModel) Initial() string { return "off" }

func (toggleModel) Step(state string, op Operation) (string, Value, bool) {
	switch op.Method {
	case "flip":
		next := "on"
		if state == "on" {
			next = "off"
		}
		return next, String(next), true
	case "inspect":
		return state, String(state), true
	default:
		return state, "", false
	}
}

func TestCustomModel(t *testing.T) {
	history := History{1, "toggle", []Operation{
		{ID: "pending-flip", Client: "writer", Method: "flip", Call: 1},
		completed("inspect", "inspect", "", 2, 3, "", String("on")),
	}}
	result, err := Check(context.Background(), history, toggleModel{}, Limits{})
	if err != nil || result.Verdict != Linearizable || len(result.Witness) != 2 {
		t.Fatalf("custom model result %+v, %v", result, err)
	}
	if err := VerifyWitness(history, toggleModel{}, result.Witness); err != nil {
		t.Fatal(err)
	}
}

func FuzzHistoryDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"model":"map","operations":[]}`))
	f.Add([]byte(`{"version":1,"model":"queue","operations":[{"id":"a","client":"c","method":"dequeue","call":1,"return":3,"output":null}]}`))
	f.Add([]byte(`{"version":1,"model":"map","operations":[{"id":"a","client":"c","call":1,"call":2}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		history, err := Decode(strings.NewReader(string(data)))
		if err == nil {
			if err := history.Validate(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func BenchmarkDecision(b *testing.B) {
	ordered := History{Version: 1, Model: "counter"}
	for i := range int64(160) {
		ordered.Operations = append(ordered.Operations,
			completed(fmt.Sprint(i), "add", "", 2*i+1, 2*i+2, Integer(1), Integer(i+1)))
	}
	overlap := History{Version: 1, Model: "register"}
	for i := range int64(7) {
		id := fmt.Sprint(i)
		overlap.Operations = append(overlap.Operations,
			Operation{ID: id, Client: id, Method: "write", Call: i + 1, Input: Integer(i)})
	}
	overlap.Operations = append(overlap.Operations,
		completed("read", "read", "", 8, 9, "", Integer(10)))
	for _, test := range []struct {
		name    string
		history History
		verdict Verdict
	}{
		{"OrderedCounter", ordered, Linearizable},
		{"OverlappingPendingWrites", overlap, Nonlinearizable},
	} {
		b.Run(test.name, func(b *testing.B) {
			ctx := context.Background()
			for b.Loop() {
				report, err := Check(ctx, test.history, nil, Limits{MinimizeAttempts: -1})
				if err != nil || report.Verdict != test.verdict {
					b.Fatalf("unexpected benchmark verdict %+v (%v)", report, err)
				}
			}
		})
	}
}
