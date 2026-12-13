# Ordergauge

Ordergauge checks whether a recorded concurrent execution can be explained as a legal sequential execution. It reads operation intervals and observed responses, then produces a replayable witness, a reduced violating history, or an indeterminate result with a budget reason.

Use it in integration tests for registers, counters, FIFO queues and single-key map operations. The CLI accepts trace files directly. The Go library also accepts a deterministic sequential model.

## Run a check

Use Go 1.25 or newer.

Download the [v0.1.0 source archive and SHA-256 manifest](https://github.com/cruxaro/ordergauge/releases/tag/v0.1.0)
with access to the private repository. Verify the archive with
`shasum -a 256 -c SHA256SUMS` before extracting it. Run the commands below
from the extracted directory or a source checkout.

~~~sh
go install ./cmd/ordergauge
ordergauge check examples/pending-write.json > witness.json
ordergauge replay examples/pending-write.json witness.json
ordergauge report examples/queue-stale-empty.json > queue-history.html
~~~

Open the HTML report locally. It shows invocations by client, the modeled sequence, and the output observed for a selected operation. For violations, switch between the original history and the reduced case to see the corresponding blocked prefix. The self-contained report contains the complete trace.

The pending-write example contains a write whose response is missing. The read returns its value while they overlap, so the witness includes the pending write. The FIFO example records an empty dequeue after an enqueue has already completed. Its reduced case retains the enqueue and the dequeue.

![Ordergauge showing the inferred pending write and the passing read sequence](docs/screenshots/witness.png)

[See the reduced FIFO counterexample](docs/screenshots/counterexample.png).

## Inputs and results

Each operation has a unique ID, a client, a method and a positive call position. Completed operations include a return position and scalar output. A missing return marks a pending invocation. Positions order events across clients. The [history format](docs/history.md) defines all supported methods, values and results.

The JSON report is versioned. `check` uses status `0` for a linearizable history, `1` for a proven violation, `2` for indeterminate, `64` for invalid arguments or inputs, and `74` for an output error. `report` returns `0` after a successful export for any verdict. `replay` checks the supplied witness against the original history and model.

Use `-work`, `-memory`, and `-timeout` to bound search. `-minimize` sets the number of reduction attempts. The memory number estimates retained search data in bytes. Separate allocations include the Go runtime, parsed input, model callbacks, and report data. Modeled work is deterministic for the same history and configuration, subject to the wall-clock limit.

## Algorithm

The solver explores legal prefixes using an exact memo key composed of the placed-operation bitset and canonical sequential state. A candidate can run when no unplaced completed operation returns before its call. The built-in map model separates histories by key and merges successful witnesses into one global order. The [design notes](docs/design.md) describe the search, limits, and test oracle.

Counterexample reduction removes an operation only after the smaller trace is rechecked. Deletion can change the explanation. For instance, removing a producer can turn FIFO reversal into a dequeue of an item the remaining history never observed. Reports retain an original blocked prefix and the reduced case.

## Build and verify

Use Go 1.25 or later. The application and build use the standard library.

~~~sh
go test ./...
go vet ./...
GOMAXPROCS=1 go test -p=1 -run '^$' -bench BenchmarkDecision -benchmem -benchtime 10x -count 5
~~~

Verification includes a separate brute-force permutation oracle across all four built-in models, including pending calls and cross-key orderings. See [security and privacy](SECURITY.md) before processing or sharing real traces.
