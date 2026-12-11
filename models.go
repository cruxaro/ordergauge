package ordergauge

import (
	"fmt"
	"strings"
)

// Model describes a deterministic sequential object. States are canonical
// strings and transitions depend only on the state and invocation. Step must
// ignore the operation's observed output, be pure, and return a bounded state.
type Model interface {
	Initial() string
	Step(state string, operation Operation) (next string, output Value, allowed bool)
}

type builtin struct{ name string }

// Builtin selects a reference sequential model.
func Builtin(name string) (Model, error) {
	switch name {
	case "register", "counter", "queue", "map":
		return builtin{name}, nil
	default:
		return nil, fmt.Errorf("unknown model %q (use register, counter, queue or map)", name)
	}
}

func (model builtin) Initial() string {
	switch model.name {
	case "register", "map":
		return string(Null)
	case "counter":
		return "0"
	default:
		return ""
	}
}

func (model builtin) validate(op Operation) error {
	var valid bool
	switch model.name {
	case "register":
		valid = op.Key == "" && ((op.Method == "read" && op.Input == "") ||
			(op.Method == "write" && op.Input != ""))
	case "counter":
		_, integer := op.Input.Int()
		valid = op.Key == "" && ((op.Method == "read" && op.Input == "") ||
			(op.Method == "add" && integer))
	case "queue":
		valid = op.Key == "" && ((op.Method == "dequeue" && op.Input == "") ||
			(op.Method == "enqueue" && op.Input != "" && op.Input != Null))
	case "map":
		valid = op.Key != "" && (((op.Method == "get" || op.Method == "delete") && op.Input == "") ||
			(op.Method == "put" && op.Input != "" && op.Input != Null))
	}
	if !valid {
		return fmt.Errorf("operation %q has an unsupported %s invocation", op.ID, model.name)
	}
	return nil
}

func (model builtin) Step(state string, op Operation) (string, Value, bool) {
	switch model.name {
	case "register":
		if op.Method == "read" {
			return state, Value(state), true
		}
		return string(op.Input), Boolean(true), true
	case "counter":
		if op.Method == "read" {
			return state, Value(state), true
		}
		old, _ := Value(state).Int()
		change, _ := op.Input.Int()
		next := old + change
		if next < -MaxInteger || next > MaxInteger {
			return state, Null, true
		}
		return string(Integer(next)), Integer(next), true
	case "queue":
		if op.Method == "enqueue" {
			return state + string(op.Input) + "\n", Boolean(true), true
		}
		if state == "" {
			return state, Null, true
		}
		head, tail, _ := strings.Cut(state, "\n")
		return tail, Value(head), true
	case "map":
		// The checker invokes this transition with the state of one key.
		switch op.Method {
		case "put":
			return string(op.Input), Value(state), true
		case "delete":
			return string(Null), Value(state), true
		default:
			return state, Value(state), true
		}
	}
	return state, "", false
}
