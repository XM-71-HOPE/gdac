## Compute scheduling on this host

Route every compute workload on this host through GDAC, even when the
request only names a script or says to run it now. This includes training,
evaluation, sweeps, CPU preprocessing, batch processing, benchmarks, GPU tests, local inference
and image generation. Apply the same rule to launches through wrappers,
containers, background processes and delegated tasks.

Before launching work, consult the `gdac` skill or read its `SKILL.md`.
If unavailable, use `gdac help` and the project's reviewed job definitions.
If GDAC cannot run the workload, explain the blocker and leave it unstarted.
Never silently launch it outside the queue.

This rule governs how to run authorized work. A request to inspect, plan
or check does not authorize submission. Ordinary editing, file inspection
and lightweight development checks can run directly when they launch no
compute workload.
