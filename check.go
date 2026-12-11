package ordergauge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Verdict is the result of a bounded decision procedure.
type Verdict string

const (
	Linearizable    Verdict = "linearizable"
	Nonlinearizable Verdict = "nonlinearizable"
	Indeterminate   Verdict = "indeterminate"
)

// Limits caps one check, including witness reduction. MemoryBytes estimates
// search-owned retained state and memo entries. Limits are shared across keys.
type Limits struct {
	Work             uint64
	MemoryBytes      uint64
	Timeout          time.Duration
	MinimizeAttempts int
}

// DefaultLimits returns the CLI and library defaults.
func DefaultLimits() Limits {
	return Limits{Work: 2_000_000, MemoryBytes: 32 << 20, Timeout: 2 * time.Second, MinimizeAttempts: 128}
}

func (limits Limits) normalized() (Limits, error) {
	defaults := DefaultLimits()
	if limits.Work == 0 {
		limits.Work = defaults.Work
	}
	if limits.MemoryBytes == 0 {
		limits.MemoryBytes = defaults.MemoryBytes
	}
	if limits.Timeout == 0 {
		limits.Timeout = defaults.Timeout
	}
	if limits.MinimizeAttempts == 0 {
		limits.MinimizeAttempts = defaults.MinimizeAttempts
	}
	if limits.Work > 50_000_000 || limits.MemoryBytes > 128<<20 ||
		limits.Timeout < 0 || limits.Timeout > time.Minute ||
		limits.MinimizeAttempts < -1 || limits.MinimizeAttempts > 2048 {
		return limits, errors.New("search limits exceed supported bounds")
	}
	return limits, nil
}

// Step is one entry in a witness. Pending entries have a model-inferred output.
type Step struct {
	ID      string `json:"id"`
	Point   int64  `json:"point"`
	Output  Value  `json:"output"`
	Pending bool   `json:"pending,omitempty"`
}

// Rejection describes a model result differing from the observed response.
type Rejection struct {
	ID       string `json:"id"`
	Expected Value  `json:"expected,omitempty"`
	Observed Value  `json:"observed,omitempty"`
	Reason   string `json:"reason"`
}

// Failure records one explored ordering that could not continue.
type Failure struct {
	Prefix       []Step      `json:"prefix"`
	Rejections   []Rejection `json:"rejections"`
	BlockedAfter string      `json:"blocked_after,omitempty"`
}

// Counterexample is a proven violating subhistory and one blocked prefix.
// OneMinimal means deleting any single remaining operation passed verification.
type Counterexample struct {
	Operations    []Operation `json:"operations"`
	Partition     string      `json:"partition,omitempty"`
	Failure       Failure     `json:"failure"`
	Original      Failure     `json:"original_failure"`
	OneMinimal    bool        `json:"one_minimal"`
	ReductionStop string      `json:"reduction_stop,omitempty"`
}

// Stats reports deterministic work and the peak estimated retained search bytes.
type Stats struct {
	Partitions       int    `json:"partitions"`
	States           uint64 `json:"states"`
	Work             uint64 `json:"work"`
	MemoHits         uint64 `json:"memo_hits"`
	PrecedencePruned uint64 `json:"precedence_pruned"`
	PeakSearchBytes  uint64 `json:"peak_search_bytes"`
	ReductionChecks  int    `json:"reduction_checks"`
}

// Result is the versioned machine-readable verification report.
type Result struct {
	Version        int             `json:"version"`
	Verdict        Verdict         `json:"verdict"`
	Reason         string          `json:"reason,omitempty"`
	Witness        []Step          `json:"witness,omitempty"`
	Counterexample *Counterexample `json:"counterexample,omitempty"`
	Stats          Stats           `json:"stats"`
}

// Check verifies a history. A nil model selects the built-in named by the
// history. Invalid input is returned as an error. Budget exhaustion is reported
// as Indeterminate unless a violation was already established.
func Check(ctx context.Context, history History, model Model, settings Limits) (Result, error) {
	if err := history.Validate(); err != nil {
		return Result{}, err
	}
	limits, err := settings.normalized()
	if err != nil {
		return Result{}, err
	}
	if model == nil {
		model, err = Builtin(history.Model)
		if err != nil {
			return Result{}, err
		}
	}
	input := append([]Operation(nil), history.Operations...)
	sort.Slice(input, func(i, j int) bool { return input[i].Call < input[j].Call })
	byKey := false
	if internal, ok := model.(builtin); ok {
		if internal.name != history.Model {
			return Result{}, errors.New("built-in model does not match the history")
		}
		byKey = internal.name == "map"
		for _, op := range input {
			if err := internal.validate(op); err != nil {
				return Result{}, err
			}
		}
	}
	groups := partition(input, byKey)
	meter := meter{ctx: ctx, end: time.Now().Add(limits.Timeout), limits: limits}
	meter.stats.Partitions = len(groups)
	report := Result{Version: 1, Verdict: Linearizable}
	for _, part := range groups {
		outcome := search(model, part.operations, &meter)
		if outcome.err != nil {
			return Result{}, outcome.err
		}
		if outcome.status == Indeterminate {
			report.Verdict, report.Reason = Indeterminate, meter.reason
			report.Witness = nil
			break
		}
		if outcome.status == Nonlinearizable {
			report.Verdict = Nonlinearizable
			report.Witness = nil
			report.Counterexample = reduce(model, part, outcome.blocked, &meter)
			break
		}
		report.Witness = append(report.Witness, outcome.witness...)
	}
	// Points are nondecreasing inside each partition, and sorting stably
	// interleaves those independent legal sequences without reversing ties.
	sort.SliceStable(report.Witness, func(i, j int) bool {
		return report.Witness[i].Point < report.Witness[j].Point
	})
	report.Stats = meter.stats
	return report, nil
}

type group struct {
	key        string
	operations []Operation
}

func partition(ops []Operation, byKey bool) []group {
	if !byKey {
		return []group{{operations: ops}}
	}
	inputs := make(map[string][]Operation)
	for _, op := range ops {
		inputs[op.Key] = append(inputs[op.Key], op)
	}
	result := make([]group, 0, len(inputs))
	for key, subset := range inputs {
		result = append(result, group{key, subset})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].key < result[j].key })
	return result
}

type meter struct {
	ctx    context.Context
	end    time.Time
	limits Limits
	stats  Stats
	bytes  uint64
	reason string
}

func (m *meter) available() bool {
	switch {
	case m.reason != "":
	case m.ctx.Err() != nil:
		m.reason = "canceled"
	case !time.Now().Before(m.end):
		m.reason = "time_budget"
	default:
		return true
	}
	return false
}

func (m *meter) tick() bool {
	if !m.available() {
		return false
	}
	if m.stats.Work >= m.limits.Work {
		m.reason = "work_budget"
		return false
	}
	m.stats.Work++
	return true
}

func (m *meter) retain(bytes uint64) bool {
	if bytes > m.limits.MemoryBytes-m.bytes {
		m.reason = "memory_budget"
		return false
	}
	m.bytes += bytes
	m.stats.PeakSearchBytes = max(m.bytes, m.stats.PeakSearchBytes)
	return true
}

type stateKey struct {
	placed string
	state  string
}

type blocked struct {
	prefix     []Step
	rejections []Rejection
	frontier   string
}

type outcome struct {
	status  Verdict
	witness []Step
	blocked blocked
	err     error
}

type solver struct {
	model    Model
	ops      []Operation
	finishes []int
	mask     []byte
	memo     map[stateKey]struct{}
	path     []Step
	deadend  blocked
	witness  []Step
	meter    *meter
	err      error
}

func search(model Model, ops []Operation, limit *meter) outcome {
	// Each partition releases all scratch state before the next one begins.
	s := solver{
		model: model, ops: ops, mask: make([]byte, (len(ops)+7)/8),
		memo: make(map[stateKey]struct{}), meter: limit,
	}
	for i, op := range ops {
		if op.Return != nil {
			s.finishes = append(s.finishes, i)
		}
	}
	sort.Slice(s.finishes, func(i, j int) bool {
		return *ops[s.finishes[i]].Return < *ops[s.finishes[j]].Return
	})
	initialBytes := limit.bytes
	status := s.visit(model.Initial(), len(s.finishes))
	limit.bytes = initialBytes
	return outcome{status, s.witness, s.deadend, s.err}
}

func (s *solver) placed(index int) bool {
	return s.mask[index/8]&(1<<uint(index%8)) != 0
}

func (s *solver) toggle(index int) { s.mask[index/8] ^= 1 << uint(index%8) }

func (s *solver) visit(state string, remaining int) Verdict {
	if !s.meter.tick() {
		return Indeterminate
	}
	s.meter.stats.States++
	const frameBytes = 1024
	stackBytes := uint64(frameBytes + len(state))
	if !s.meter.retain(stackBytes) {
		return Indeterminate
	}
	defer func() { s.meter.bytes -= stackBytes }()
	if remaining == 0 {
		s.witness = append([]Step(nil), s.path...)
		return Linearizable
	}
	key := stateKey{string(s.mask), state}
	if _, known := s.memo[key]; known {
		s.meter.stats.MemoHits++
		return Nonlinearizable
	}
	frontier := -1
	for _, index := range s.finishes {
		if !s.placed(index) {
			frontier = index
			break
		}
	}
	end := *s.ops[frontier].Return
	tried := false
	var rejections []Rejection
	for index, op := range s.ops {
		if op.Call > end {
			s.meter.stats.PrecedencePruned += uint64(len(s.ops) - index)
			break
		}
		if s.placed(index) {
			continue
		}
		if !s.meter.tick() {
			return Indeterminate
		}
		invocation := op
		invocation.Return, invocation.Output = nil, ""
		next, output, legal := s.model.Step(state, invocation)
		if !s.meter.available() {
			return Indeterminate
		}
		if _, internal := s.model.(builtin); legal && !internal && !validOutput(output) {
			s.err = fmt.Errorf("model returned an invalid scalar for operation %q", op.ID)
			return Indeterminate
		}
		if !legal || (op.Return != nil && output != op.Output) {
			if len(rejections) < 8 {
				reason := "output_mismatch"
				if !legal {
					reason = "model_disallows_operation"
				}
				rejections = append(rejections, Rejection{op.ID, output, op.Output, reason})
			}
			continue
		}
		tried = true
		point := op.Call
		if len(s.path) != 0 {
			point = max(point, s.path[len(s.path)-1].Point)
		}
		s.path = append(s.path, Step{op.ID, point, output, op.Return == nil})
		s.toggle(index)
		nextRemaining := remaining
		if op.Return != nil {
			nextRemaining--
		}
		status := s.visit(next, nextRemaining)
		s.toggle(index)
		s.path = s.path[:len(s.path)-1]
		if status != Nonlinearizable {
			return status
		}
	}
	if !tried && (s.deadend.prefix == nil || len(s.path) > len(s.deadend.prefix)) {
		s.deadend = blocked{
			prefix: append([]Step{}, s.path...), rejections: rejections, frontier: s.ops[frontier].ID,
		}
	}
	estimated := uint64(72 + len(key.placed) + len(state))
	if !s.meter.retain(estimated) {
		return Indeterminate
	}
	key.state = strings.Clone(state)
	s.memo[key] = struct{}{}
	return Nonlinearizable
}

func reduce(model Model, part group, failure blocked, limit *meter) *Counterexample {
	ops := part.operations
	result := &Counterexample{
		Partition: part.key,
		Original:  Failure{failure.prefix, failure.rejections, failure.frontier},
	}
	for i := 0; i < len(ops); {
		if limit.stats.ReductionChecks >= limit.limits.MinimizeAttempts {
			result.ReductionStop = "attempt_budget"
			break
		}
		limit.stats.ReductionChecks++
		trial := make([]Operation, 0, len(ops)-1)
		trial = append(trial, ops[:i]...)
		trial = append(trial, ops[i+1:]...)
		outcome := search(model, trial, limit)
		if outcome.err != nil {
			result.ReductionStop = "model_output"
			break
		}
		if outcome.status == Indeterminate {
			result.ReductionStop = limit.reason
			break
		}
		if outcome.status == Nonlinearizable {
			ops, failure = trial, outcome.blocked
			i = 0
		} else {
			i++
		}
	}
	result.Operations = ops
	result.Failure = Failure{failure.prefix, failure.rejections, failure.frontier}
	result.OneMinimal = result.ReductionStop == ""
	return result
}

// VerifyWitness independently replays the claimed witness in list order and
// checks every completed operation, point, pending output and model transition.
func VerifyWitness(history History, model Model, witness []Step) error {
	if err := history.Validate(); err != nil {
		return err
	}
	var err error
	if model == nil {
		model, err = Builtin(history.Model)
		if err != nil {
			return err
		}
	}
	byKey := false
	if m, ok := model.(builtin); ok {
		if m.name != history.Model {
			return errors.New("built-in model does not match the history")
		}
		byKey = m.name == "map"
		for _, op := range history.Operations {
			if err := m.validate(op); err != nil {
				return err
			}
		}
	}
	ops := make(map[string]Operation, len(history.Operations))
	for _, op := range history.Operations {
		ops[op.ID] = op
	}
	states := make(map[string]string)
	var last int64
	for _, step := range witness {
		op, found := ops[step.ID]
		if !found {
			return fmt.Errorf("witness contains missing or repeated operation %q", step.ID)
		}
		pending := op.Return == nil
		if step.Pending != pending || step.Point < last || step.Point < op.Call ||
			(!pending && step.Point >= *op.Return) {
			return fmt.Errorf("witness point for operation %q violates its interval", step.ID)
		}
		key := ""
		if byKey {
			key = op.Key
		}
		state, found := states[key]
		if !found {
			state = model.Initial()
		}
		invocation := op
		invocation.Return, invocation.Output = nil, ""
		next, output, legal := model.Step(state, invocation)
		if !legal || !validOutput(output) || step.Output != output || (!pending && output != op.Output) {
			return fmt.Errorf("witness for operation %q conflicts with model output", step.ID)
		}
		states[key], last = next, step.Point
		delete(ops, step.ID)
	}
	for _, op := range history.Operations {
		if op.Return != nil {
			if _, missing := ops[op.ID]; missing {
				return fmt.Errorf("witness skips completed operation %q", op.ID)
			}
		}
	}
	return nil
}

func validOutput(output Value) bool {
	canonical, err := ParseValue([]byte(output))
	return err == nil && canonical == output
}
