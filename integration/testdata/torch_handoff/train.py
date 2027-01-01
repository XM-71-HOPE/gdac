"""A CPU-only checkpoint test with two PyTorch data loader workers."""

import os
from pathlib import Path
import socket
import sys

scratch = Path(os.environ["GDAC_TMP"])
output = Path(os.environ["GDAC_OUTPUTS"])
endpoint = str(scratch / "pause.sock")
checkpoint = output / "checkpoint.pt"


def interrupt():
    assert os.environ["GDAC_INTERRUPT_REASON"] == "pause"
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(15)
        client.connect(endpoint)
        client.sendall(b"P")
        assert client.recv(1) == b"S" and checkpoint.is_file()
        print("checkpoint acknowledged", flush=True)


class Samples:
    def __init__(self, first):
        self.first = first

    def __len__(self):
        return 32 - self.first

    def __getitem__(self, index):
        import torch

        i = self.first + index
        return i, torch.tensor((i + 1) / 32.0), os.getpid()


def train(phase):
    import torch
    from torch.utils.data import DataLoader

    assert not Path(endpoint).exists()
    assert not (scratch / "first-attempt").exists()
    if phase == "resume":
        saved = torch.load(checkpoint, map_location="cpu", weights_only=True)
        seen, w = saved["seen"], saved["w"]
        assert seen == list(range(16))
    else:
        assert phase in ("start", "reference")
        seen, w = [], torch.tensor(0.0)
    loader = DataLoader(Samples(len(seen)), batch_size=4, num_workers=2, timeout=15)
    pids = set()
    for ids, x, workers in loader:
        seen.extend(ids.tolist())
        pids.update(workers.tolist())
        w.requires_grad_()
        ((w * x - 3 * x) ** 2).mean().backward()
        w = w.detach() - 0.1 * w.grad
        if phase == "start" and len(seen) == 16:
            assert len(pids) == 2 and os.getpid() not in pids
            (scratch / "first-attempt").touch()
            with socket.socket(socket.AF_UNIX) as server:
                server.settimeout(25)
                server.bind(endpoint)
                server.listen(1)
                Path(os.environ["GDAC_PROGRESS"]).write_text("listening")
                conn, _ = server.accept()
                with conn:
                    conn.settimeout(15)
                    assert conn.recv(1) == b"P"
                    temp = checkpoint.with_suffix(".tmp")
                    torch.save({"seen": seen, "w": w}, temp)
                    os.replace(temp, checkpoint)
                    conn.sendall(b"S")
            print("paused", len(seen), w.item().hex(), flush=True)
            return
    assert phase != "start" and seen == list(range(32))
    assert len(pids) == 2 and os.getpid() not in pids
    result = f"{len(seen)} {w.item().hex()}\n"
    (output / "result").write_text(result)
    print(phase, result, end="", flush=True)


if __name__ == "__main__":
    if sys.argv[1] == "interrupt":
        interrupt()
    else:
        train(sys.argv[1])
