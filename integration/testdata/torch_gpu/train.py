"""Single-process PyTorch workload for the Native Worker acceptance test."""
import ctypes
import json
import os
from pathlib import Path
import sys
import time
import uuid

import torch


def physical_device():
    # Check the device that the CUDA driver actually opened, independently
    # of the visibility variable set by the runtime.
    assert torch.cuda.device_count() == 1
    torch.cuda.set_device(0)
    driver = ctypes.CDLL("libcuda.so.1")
    device = ctypes.c_int()
    raw = (ctypes.c_ubyte * 16)()
    assert driver.cuDeviceGet(ctypes.byref(device), 0) == 0
    assert driver.cuDeviceGetUuid(raw, device) == 0
    actual = "GPU-" + str(uuid.UUID(bytes=bytes(raw)))
    assert actual == os.environ["CUDA_VISIBLE_DEVICES"]
    assert 45101 <= os.getuid() == os.geteuid() == os.getgid() == os.getegid() <= 45116
    assert os.getgroups() == [45120]
    return actual


def train(phase, device):
    torch.set_num_threads(1)
    torch.manual_seed(71)
    torch.use_deterministic_algorithms(True)
    out = Path(os.environ["GDAC_OUTPUTS"])
    tmp = Path(os.environ["GDAC_TMP"])
    saved = out / "checkpoint.pt"
    assert not (tmp / "request").exists() and not (tmp / "ack").exists()
    assert not os.getenv("SSH_AUTH_SOCK")
    physical = physical_device() if device == "cuda" else None
    print(phase, device, torch.__version__, flush=True)

    # One process, eight batches. The momentum buffer must survive resume.
    x = torch.arange(128, dtype=torch.float32).reshape(32, 4) / 128
    y = 0.5 * x[:, :1] - 0.25
    model = torch.nn.Linear(4, 1).to(device)
    optimizer = torch.optim.SGD(model.parameters(), lr=0.05, momentum=0.8)
    seen = []
    if phase == "resume":
        state = torch.load(saved, map_location="cpu", weights_only=True)
        seen = state["seen"]
        assert seen == list(range(16))
        assert (state["uid"], state["gpu"]) == (os.getuid(), physical)
        model.load_state_dict(state["model"])
        optimizer.load_state_dict(state["optimizer"])
    else:
        assert phase in ("reference", "start") and not saved.exists()

    dataset = torch.utils.data.TensorDataset(torch.arange(len(seen), 32))
    for (ids,) in torch.utils.data.DataLoader(dataset, batch_size=4, num_workers=0):
        optimizer.zero_grad()
        loss = (model(x[ids].to(device)) - y[ids].to(device)).square().mean()
        assert torch.isfinite(loss).item() and loss.device.type == device
        loss.backward()
        optimizer.step()
        seen.extend(ids.tolist())
        if phase == "start" and len(seen) == 16:
            if physical:
                torch.cuda.synchronize()
            # Keep the context live until the real CLI interrupt or kill.
            Path(os.environ["GDAC_PROGRESS"]).write_text("halfway")
            deadline = time.monotonic() + 90
            while not (tmp / "request").exists():
                if time.monotonic() > deadline:
                    raise TimeoutError("missing interrupt")
                time.sleep(0.05)
            reason = (tmp / "request").read_text().strip()
            assert reason in ("pause", "cancel", "preempt")
            if reason != "cancel":
                torch.save(dict(seen=seen, model=model.state_dict(),
                                optimizer=optimizer.state_dict(),
                                uid=os.getuid(), gpu=physical), out / "partial")
                os.replace(out / "partial", saved)
            (out / "reason").write_text(reason)
            (tmp / "ack").touch()
            return

    assert phase != "start" and seen == list(range(32))
    def vector(parts):
        values = torch.nn.utils.parameters_to_vector(parts).detach().cpu()
        assert torch.isfinite(values).all()
        return values.tolist()

    result = dict(seen=seen, params=vector(model.parameters()), gpu=physical, device=device,
                  momentum=vector(optimizer.state[p]["momentum_buffer"] for p in model.parameters()))
    (out / "result.json").write_text(json.dumps(result))


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("enable Python assertions for this test")
    train(*sys.argv[1:])
