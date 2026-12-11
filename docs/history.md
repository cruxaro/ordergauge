# History and result format

A version-one history is one UTF-8 JSON object up to 4 MiB. Fields are case-sensitive. Duplicate and unknown fields are rejected. The `operations` array must be present and may contain up to 2,048 records.

~~~json
{
  "version": 1,
  "model": "map",
  "operations": [
    {"id":"put-1","client":"api-1","key":"mode","method":"put","call":1,"return":4,"input":"active","output":null},
    {"id":"read-1","client":"api-2","key":"mode","method":"get","call":3,"return":6,"output":"active"}
  ]
}
~~~

The `id`, `client` and `method` strings are nonempty, at most 96 UTF-8 bytes. `key` is required for map operations, with the same size bound. It is absent for the other built-ins. A client is one sequential actor. Assign distinct actor identifiers to concurrent requests from one application.

`call` and `return` are unique positive event positions at most `9007199254740991`. A response occurs after its own call. The importer rejects overlapping calls from one client. If your recording uses coarse timestamps, add ordering at the source or supply globally ordered sequence positions. Ordering independent clock samples without calibration can change the verdict.

A missing or null `return` requires an absent `output` and describes an invocation whose response was absent from the history. A completed operation always supplies `output`, including explicit `null`. Input and output accept JSON null, boolean, integer within ±9007199254740991, or a string of at most 256 UTF-8 bytes. JSON decimal and exponent forms are rejected. Absence and null are separate.

## Reference models

| Model | Initial state | Invocation | Output and transition |
| --- | --- | --- | --- |
| register | Null | `read` | Current scalar |
| register | Null | `write` with scalar input | True, then stores the input |
| counter | Zero | `read` | Current integer |
| counter | Zero | `add` with integer input | New value or null on safe-integer overflow, which leaves the counter unchanged |
| queue | Empty | `enqueue` with non-null scalar | True, then appends the value |
| queue | Empty | `dequeue` | Removes and returns the oldest value, or null when empty |
| map | Empty | `put` with key and non-null scalar | Previous value or null, then inserts or replaces |
| map | Empty | `get` with key | Current value or null |
| map | Empty | `delete` with key | Previous value or null, then removes the key |

Operations without an input argument must omit the field. Capture a known initial state by recording setup operations before workload calls. The built-ins handle calls on one object instance. Use a custom model for transactions, scans, counts, resets, or application-specific failures. If a transport timeout leaves an operation's outcome unknown, preserve its invocation as pending.

## Reports

`verdict` is `linearizable`, `nonlinearizable`, or `indeterminate`. Each linearization step contains `id`, `point` and `output`. A `pending` flag marks a response inferred by the model. Points lie within the recorded interval or after a pending call, and the list order breaks ties. Witness replay checks order, interval constraints, completeness and model results.

A violation has a `counterexample` with the remaining operations, the partition when applicable, and two failure explanations. `original_failure` describes one blocked prefix in the original failing partition. `failure` describes one blocked prefix in the rechecked subset. Each prefix includes eligible operations rejected by the model, up to eight. `blocked_after` identifies the earliest required return still pending in that search state. These are diagnostic paths. The verdict derives from exhaustive search within the model.

`one_minimal` means every single deletion from the reported subset passed verification. `reduction_stop` records a bound that prevented certification. An already-proven violation remains proven if reduction reaches a bound. An indeterminate check has a `reason` instead of a counterexample.

The search statistics count explored prefix states, modeled work, memo hits, precedence-pruned positions, estimated peak retained search bytes, and reduction checks. They include reduction work.
