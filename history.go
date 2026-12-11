// Package ordergauge verifies bounded recorded histories against sequential
// specifications. A verified result describes one supplied history.
package ordergauge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode/utf8"
)

const (
	// MaxOperations is the maximum number of imported records.
	MaxOperations = 2048
	// MaxJSONBytes bounds one history input before parsing.
	MaxJSONBytes = 4 << 20
	// MaxInteger is the largest exactly represented integer in supported scalar values.
	MaxInteger int64 = 1<<53 - 1
	maxText          = 256
	maxID            = 96
)

// Value is a canonical scalar JSON value. Its zero value means absent.
type Value string

// Null is a present JSON null.
const Null Value = "null"

// String encodes a string scalar. Strings in imported histories are at most
// 256 UTF-8 bytes.
func String(s string) Value {
	encoded, _ := json.Marshal(s)
	return Value(encoded)
}

// Integer encodes a scalar integer. Values must be within ±MaxInteger.
func Integer(n int64) Value { return Value(strconv.FormatInt(n, 10)) }

// Boolean encodes a scalar boolean.
func Boolean(b bool) Value { return Value(strconv.FormatBool(b)) }

// ParseValue accepts scalar JSON and returns its canonical representation.
func ParseValue(data []byte) (Value, error) {
	data = bytes.TrimSpace(data)
	if !json.Valid(data) {
		return "", errors.New("expected a JSON scalar")
	}
	switch string(data) {
	case "null", "true", "false":
		return Value(data), nil
	}
	if len(data) != 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return "", err
		}
		if len(s) > maxText {
			return "", errors.New("string exceeds 256 bytes")
		}
		return String(s), nil
	}
	n, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || n < -MaxInteger || n > MaxInteger {
		return "", errors.New("expected null, boolean, a string, or a safe JSON integer")
	}
	return Integer(n), nil
}

func (v Value) MarshalJSON() ([]byte, error) {
	if v == "" {
		return []byte(Null), nil
	}
	canonical, err := ParseValue([]byte(v))
	if err != nil {
		return nil, err
	}
	return []byte(canonical), nil
}

func (v *Value) UnmarshalJSON(data []byte) error {
	scalar, err := ParseValue(data)
	if err == nil {
		*v = scalar
	}
	return err
}

// Int returns the safe integer value if this scalar is an integer.
func (v Value) Int() (int64, bool) {
	n, err := strconv.ParseInt(string(v), 10, 64)
	return n, err == nil && n >= -MaxInteger && n <= MaxInteger
}

// Operation records an invocation and its optional observed response. Event
// positions are unique within a history. A nil Return means the response was
// absent from the recording.
type Operation struct {
	ID     string `json:"id"`
	Client string `json:"client"`
	Key    string `json:"key,omitempty"`
	Method string `json:"method"`
	Call   int64  `json:"call"`
	Return *int64 `json:"return,omitempty"`
	Input  Value  `json:"input,omitempty"`
	Output Value  `json:"output,omitempty"`
}

// History is the version-one single-object trace format. The map model's
// key-specific operations can be checked as independent subhistories.
type History struct {
	Version    int         `json:"version"`
	Model      string      `json:"model"`
	Operations []Operation `json:"operations"`
}

// Decode reads and validates one bounded JSON history.
func Decode(reader io.Reader) (History, error) {
	var history History
	data, err := io.ReadAll(io.LimitReader(reader, MaxJSONBytes+1))
	if err != nil {
		return history, err
	}
	if len(data) > MaxJSONBytes {
		return history, errors.New("input exceeds four MiB")
	}
	if !utf8.Valid(data) {
		return history, errors.New("input must be UTF-8")
	}
	shape := json.NewDecoder(bytes.NewReader(data))
	shape.UseNumber()
	if err := checkObject(shape, false); err != nil {
		return history, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&history); err != nil {
		return history, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return history, errors.New("expected exactly one JSON object")
	}
	return history, history.Validate()
}

func checkObject(decoder *json.Decoder, operation bool) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return errors.New("expected a JSON object")
	}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		field := token.(string)
		var known bool
		if operation {
			switch field {
			case "id", "client", "method", "key", "call", "return", "input", "output":
				known = true
			}
		} else {
			known = field == "version" || field == "model" || field == "operations"
		}
		if !known || seen[field] {
			return fmt.Errorf("unknown or duplicate JSON member %q", field)
		}
		seen[field] = true
		token, err = decoder.Token()
		if err != nil {
			return err
		}
		if field == "operations" {
			if token != json.Delim('[') {
				return errors.New("operations must be an array")
			}
			for count := 0; decoder.More(); count++ {
				if count == MaxOperations {
					return errors.New("operations exceed 2048 records")
				}
				if err := checkObject(decoder, true); err != nil {
					return err
				}
			}
			if _, err := decoder.Token(); err != nil {
				return err
			}
		} else if _, compound := token.(json.Delim); compound {
			return fmt.Errorf("JSON member %q must be scalar", field)
		}
	}
	if !operation && !seen["operations"] {
		return errors.New("operations array is required")
	}
	_, err = decoder.Token()
	return err
}

// Validate checks event identities, response pairing, and sequential clients.
func (h History) Validate() error {
	if h.Version != 1 || !label(h.Model) || len(h.Operations) > MaxOperations {
		return errors.New("expected version 1, a model name, and at most 2048 operations")
	}
	ids := make(map[string]bool, len(h.Operations))
	events := make(map[int64]bool, len(h.Operations)*2)
	ordered := append([]Operation(nil), h.Operations...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Call < ordered[j].Call })
	last := make(map[string]Operation)
	for _, op := range ordered {
		if !label(op.ID) || !label(op.Client) || !label(op.Method) || (op.Key != "" && !label(op.Key)) {
			return fmt.Errorf("operation %q has an invalid ID, client, key or method", op.ID)
		}
		if ids[op.ID] {
			return fmt.Errorf("duplicate operation ID %q", op.ID)
		}
		ids[op.ID] = true
		if op.Call <= 0 || op.Call > MaxInteger || events[op.Call] {
			return fmt.Errorf("operation %q has an invalid or duplicate call position", op.ID)
		}
		events[op.Call] = true
		if before, ok := last[op.Client]; ok && (before.Return == nil || *before.Return >= op.Call) {
			return fmt.Errorf("operation %q overlaps previous operation %q of client %q", op.ID, before.ID, op.Client)
		}
		last[op.Client] = op
		if op.Return != nil {
			if *op.Return <= op.Call || *op.Return > MaxInteger || events[*op.Return] {
				return fmt.Errorf("operation %q has an invalid or duplicate return position", op.ID)
			}
			events[*op.Return] = true
		}
		if (op.Return == nil) != (op.Output == "") {
			return fmt.Errorf("operation %q must pair its return position with an observed output", op.ID)
		}
		for _, value := range []Value{op.Input, op.Output} {
			if value != "" {
				canonical, err := ParseValue([]byte(value))
				if err != nil || value != canonical {
					return fmt.Errorf("operation %q contains a noncanonical scalar", op.ID)
				}
			}
		}
	}
	return nil
}

func label(s string) bool {
	return s != "" && len(s) <= maxID && utf8.ValidString(s)
}
