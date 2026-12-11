# Technical interview notes

Ordergauge classifies a recorded history against a deterministic sequential specification. The CLI and report emphasize the observed input and output at a chosen operation. The library separates modeled counterexamples from a search that ran out of resources.

- **Frontier.** The smallest return position among unplaced completed operations identifies exactly which calls still have a required predecessor. That eliminates scanning or allocating a precedence graph.
- **Pending operations.** A call without a response can be skipped or included with an inferred response. A later pending write cannot justify an already-completed read. The original and corrected definitions are described in the design notes.
- **Memoization.** The canonical model state and placed bitset together determine the future transition space. The bitset matters even when different prefixes reach the same model state.
- **Partitioning.** Map operations touch one key. Local witnesses can be merged by assigned points in their intervals. A scan or transaction would invalidate this independence argument.
- **Reduction.** The minimized subset can fail for a different reason. During rehearsal, the queue reversal reduced to a dequeue of an item whose producer had been removed. The report now distinguishes the original blocked prefix from the reduced one.
- **Input fidelity.** The Go JSON decoder accepts duplicate fields by default. The importer checks exact names and duplicates before decoding typed operations so an ambiguous trace cannot silently select one recorded value.
- **Verification.** The checker was compared with a separate exhaustive permutation oracle on 960 fixed-seed histories with up to seven operations. The oracle checks interval constraints pairwise and implements its own sequential state changes. Browser rehearsal exercised the rendered witness and violation, scope filters, and sequence navigation.
- **Production scale.** Large histories need validated partitioning or proven decomposition at quiescent cuts. A wall-clock budget and an indeterminate status preserve the semantics when search remains exponential. Callback isolation would require a stronger execution boundary than a synchronous Go interface.
