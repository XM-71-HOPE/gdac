# GDAC development status

The [acceptance plan](DESIGN_REVIEW.md#验收计划) defines the release criteria.
An entry here describes what has actually been exercised. Design documents
describe the target.

| Area | Status |
| --- | --- |
| Scheduling and resource graph | Weighted peak tested against all legal return orders on 254,253 small cases. Release preserves waits in T34 and T36. Offline planner and CLI tested on recovery, multidimensional commitments, priority and GPU matching (T18, T24, T29, T31–36, T38–49, T55–56, T63 scheduling cases). No runtime or cluster in these tests. |
| Job lifecycle, dependencies and command grants | Planned |
| Replicated state, authenticated node communication and failover | Planned |
| Execution, supervision, reconciliation and device sampling | Planned |
| Package transfer, cleanup and isolated environments | Planned |
| Terminal client and operations guide | Planned |
