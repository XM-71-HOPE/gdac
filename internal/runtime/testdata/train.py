"""Tiny deterministic CPU training loop for checkpoint/recovery tests."""

import json
import os
import time
from pathlib import Path

out = Path("outputs")
tmp = Path("tmp")
checkpoint = out / "checkpoint.json"
stage = os.environ.get("STOP_AT")
step, weight = json.loads(checkpoint.read_text()) if checkpoint.exists() else (0, 0.0)


def save():
    pending = out / "checkpoint.pending"
    pending.write_text(json.dumps([step, weight]))
    pending.replace(checkpoint)


def boundary(name):
    if stage == name:
        (out / "ready").write_text(name)
        limit = time.monotonic() + 10
        while not (tmp / "stop").exists():
            if time.monotonic() > limit:
                raise TimeoutError(name)
            time.sleep(0.01)
    if (tmp / "stop").exists():
        save()
        raise SystemExit(0)


boundary("init")
while step < 200:
    x = 1 + (step % 5)
    target = 3.25 * x
    weight -= 0.002 * (weight * x - target) * x
    step += 1
    if step == 60:
        validation_loss = (weight - 3.25) ** 2
        boundary("eval")
    if step % 100 == 0:
        save()
        boundary("checkpoint")
save()
(out / "finished").write_text(str(weight))
