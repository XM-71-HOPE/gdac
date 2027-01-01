"""Exercise process pools and the pause handshake in a temporary GDAC job."""

import multiprocessing as mp
import os
from pathlib import Path
import socket
import sys


def send_value(queue):
    queue.put(17)


def check_workers(method):
    ctx = mp.get_context(method)
    queue = ctx.SimpleQueue()
    child = ctx.Process(target=send_value, args=(queue,))
    child.start()
    child.join(10)
    if child.is_alive():
        child.terminate()
        child.join(5)
        raise TimeoutError(method)
    assert child.exitcode == 0 and not queue.empty()
    assert queue.get() == 17
    queue.close()
    with ctx.Pool(1) as pool:
        assert pool.apply_async(pow, (2, 5)).get(10) == 32


def run(phase):
    tmp = Path(os.environ["GDAC_TMP"])
    out = Path(os.environ["GDAC_OUTPUTS"])
    endpoint = str(tmp / "pause.sock")
    if phase == "interrupt":
        assert os.environ["GDAC_INTERRUPT_REASON"] == "pause"
        with socket.socket(socket.AF_UNIX) as client:
            client.settimeout(10)
            client.connect(endpoint)
            client.sendall(b"P")
            assert client.recv(1) == b"S"
        return

    assert not Path(endpoint).exists()
    if phase == "resume":
        assert not (tmp / "first-attempt").exists()
        assert (out / "checkpoint").read_text() == "17"
        check_workers("spawn")
        (out / "result").write_text("18")
        return

    assert phase == "start"
    check_workers("forkserver")
    (tmp / "first-attempt").touch()
    with socket.socket(socket.AF_UNIX) as server:
        server.settimeout(20)
        server.bind(endpoint)
        server.listen(1)
        Path(os.environ["GDAC_PROGRESS"]).write_text("listening")
        conn, _ = server.accept()
        with conn:
            conn.settimeout(10)
            assert conn.recv(1) == b"P"
            (out / "checkpoint").write_text("17")
            conn.sendall(b"S")


if __name__ == "__main__":
    run(sys.argv[1])
