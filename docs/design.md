# Sequential verification

## Problem

Concurrent tests often know only the call interval and the observed result of each operation. Checking a completion-sorted log can fail an execution that is legal under an overlapping reorder, or accidentally bless an execution that requires changing the order of nonoverlapping calls. Developers need a concrete ordering they can replay, or an attributed failure whose search finished within known bounds.

Logmantle tests the replication and ReadIndex invariants of its own Raft service. Faultline exercises event failures and retries. Ordergauge ingests histories from arbitrary recorders and checks a supplied sequential specification.

## Semantics

The predicate is linearizability with respect to a deterministic, prefix-closed sequential model. The release uses the corrected interpretation of the real-time constraint. A pending invocation can be omitted or given the response predicted by the model. If included, it follows every completed operation whose response preceded its call. It cannot justify a read that completed before the pending write arrived.
[Herlihy and Wing](https://www.cs.columbia.edu/~wing/publications/HerlihyWing90.pdf), [Sela, Herlihy and Petrank](https://arxiv.org/abs/2105.06737).

The checked history records intervals on one global event axis. Client subhistories are sequential by validation. Trace capture, event order and the chosen model determine the meaning of the verdict.

## Search and witnesses

At each prefix the earliest return of all still-unplaced completed operations is the frontier. An unplaced invocation whose call falls after this frontier still has a required predecessor. Every other unplaced invocation can be considered at that prefix. Search tries candidates in call order. A matching model transition creates the next state, and mismatched completed responses prune the branch.

The search succeeds when it places every completed operation. Any unplaced pending operations are then omitted. It memoizes fully disproven prefixes by exact bitset and canonical state. Both must match before reusing a failure, because an identical state reached with different remaining operations can have a different answer. Budget exhaustion yields an indeterminate result. Built-in transitions use integer arithmetic and immutable state strings.

Only the built-in map splits by key. Each operation can observe or change one key. Key partitions exclude scans, size, and transactions, since they could couple the states. Each partition's witness assigns an operation the maximum call position of its own prefix. That position stays within its interval because the partition respects precedence. Sorting all steps by point and preserving order across ties gives a legal global witness for the independent model states.
[Horn and Kroening](https://www.kroening.com/papers/forte2015-li.pdf), [Porcupine](https://github.com/anishathalye/porcupine).

Reduction checks each candidate deletion again from the model's initial state. After an accepted deletion it restarts the pass. It reports single-deletion minimality after the final complete pass. Larger deletion sets can produce a smaller failure with a different cause.

## Verification boundaries

The exact search is exponential in the worst case. Trace size, work, wall time, estimated memory and reduction attempts are bounded. A custom Go model executes trusted in-process code synchronously. Implementations must terminate and maintain output and state bounds because the checker cannot cancel a callback or constrain arbitrary application allocations.

The oracle enumerates pending subsets and every operation permutation for small histories. It checks real-time pairs directly, then interprets the permutation with an independent sequential model. It shares neither prefix pruning, memoization, nor key separation with the checker. Fixed seeds permit replay. Deterministic faults are useful for capturing reproducible input histories, independent of the verification logic.
[FoundationDB testing notes](https://apple.github.io/foundationdb/testing.html).

Ordergauge and Porcupine both check linearizability. This project provides a versioned bounded trace CLI, built-in models, budget-aware counterexample reduction and a no-server HTML view that distinguishes original and reduced failure paths. It uses its own search and sequential model implementations.
