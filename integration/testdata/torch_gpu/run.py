"""Opt-in, offline PyTorch acceptance on a fresh loopback voter and Worker."""
import argparse
import contextlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import socket
import subprocess
import tempfile
import time

MIB = 1024**2
READ_GID = 45120
INTERRUPT = """set -eu
echo "$GDAC_INTERRUPT_REASON" > tmp/pending
mv tmp/pending tmp/request
for i in $(seq 1 20); do
    if test -f tmp/ack; then exit 0; fi
    sleep 1
done
exit 1"""


def wait(description, probe, timeout=150):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        result = probe()
        if result:
            return result
        time.sleep(0.3)
    raise TimeoutError(description)


def port():
    # Give each node a block of three contiguous loopback ports.
    for _ in range(30):
        with contextlib.ExitStack() as ports:
            try:
                first = ports.enter_context(socket.socket())
                first.bind(("127.0.0.1", 0))
                base = first.getsockname()[1]
                for offset in range(1, 6):
                    s = ports.enter_context(socket.socket())
                    s.bind(("127.0.0.1", base + offset))
                return base
            except (OSError, OverflowError):
                continue
    raise RuntimeError("no free loopback ports")


def write_job(path, opts, phase):
    device = "cuda" if opts.unix_gpu else "cpu"
    packages = 'code={name="test/trainer",version="1.0.0"}'
    python = shlex.quote(opts.python)
    if opts.python_tree:
        packages += '\npython={name="test/python",version="1.0.0"}'
        python = '"$GDAC_INPUTS/python/bin/python3"'
    env = ('export TORCHINDUCTOR_CACHE_DIR="$GDAC_TMP/torchinductor" '
           'CUBLAS_WORKSPACE_CONFIG=:4096:8 OMP_NUM_THREADS=1 MKL_NUM_THREADS=1')
    if opts.pythonpath:
        env += " PYTHONPATH=" + shlex.quote(opts.pythonpath)
    entry = f"{env}\nexec {python} -sB inputs/code/train.py"
    path.write_text(f"""name={json.dumps(path.stem)}
preemptible=true
can_preempt=true
priority={1 if path.stem == 'urgent' else 0}
[requires]
ram="2 GiB"
exclusive="gpu"
[requires.node]
id="w"
[requires.gpu]
count=1
vram="2 GiB"
[requires.package]
{packages}
[commands]
start={json.dumps(f'{entry} {phase} {device}')}
interrupt={json.dumps(INTERRUPT)}
resume={json.dumps(f'{entry} resume {device}')}
finalize="test -s outputs/result.json && echo done >> outputs/final"
""")


class Network:
    def __init__(self, root, opts):
        self.root = root
        self.opts = opts
        self.dep = root / "net"
        self.env = dict(PATH="/usr/bin:/usr/local/nvidia/bin:/usr/local/bin:/bin",
                        HOME=str(root), GDAC_ROOT=str(self.dep), GDAC_HOME=str(self.dep / "client"))
        if opts.unix_gpu:
            self.env["LD_LIBRARY_PATH"] = "/usr/local/nvidia/lib64:/usr/local/nvidia/lib"
        self.active = set()

    def cli(self, *args, timeout=35):
        result = subprocess.run([self.opts.bin / "gdac", *args], cwd=self.root, env=self.env,
                                capture_output=True, text=True, timeout=timeout)
        if result.returncode:
            raise RuntimeError(f"{args}: {result.stderr or result.stdout}")
        return result.stdout

    def query(self, *args):
        return json.loads(self.cli("--json", *args))

    def configure(self):
        code = self.root / "code"
        code.mkdir()
        shutil.copyfile(Path(__file__).with_name("train.py"), code / "train.py")
        self.inputs = {"trainer": code}
        if self.opts.python_tree:
            self.inputs["python"] = self.opts.python_tree
        first = port()
        nodes = [dict(id=name, role=role, host="127.0.0.1", port=first + 3 * n,
                      link_roots=[str(p) for p in self.inputs.values()])
                 for n, (name, role) in enumerate([("v", "voter"), ("w", "worker")])]
        if self.opts.cpu:
            nodes[1].update(virtual=True, hardware=dict(ram=8192 * MIB, gpus=[
                dict(uuid="virtual-0", name="fixture", vram=4096 * MIB)]))
        machines = self.root / "machines.json"
        machines.write_text(json.dumps(nodes))
        self.cli("init", "--dir", self.dep, "--topology", machines)
        worker = self.dep / "nodes/w"
        if self.opts.unix_gpu:
            # Only the temporary fixture's own directories change mode.
            for path in (self.root, self.dep, self.dep / "nodes", worker, code, code / "train.py"):
                os.chown(path, -1, READ_GID)
                path.chmod(0o640 if path.is_file() else 0o750 if path == code else 0o710)
            # The fixture reserves its own IDs. A normal node can use the defaults.
            config = worker / "config.json"
            local = json.loads(config.read_text())
            local.update(unix_first=45101, unix_last=45116, unix_read_gid=READ_GID)
            config.write_text(json.dumps(local))
            self.cli("node", "allow-unsandboxed", "on", "--dir", worker)
            self.check_idle_gpu()
        self.check_runtime()

    def check_runtime(self):
        check = self.query("runtime", "check", "native", "--dir", self.dep / "nodes/w")
        native = check["runtimes"]["native"]
        assert native["status"] == "available", native
        assert native["backend"] == ("bubblewrap" if self.opts.cpu else "unix"), native
        print("Checked", native["backend"], flush=True)

    def check_idle_gpu(self):
        # This opt-in test has stricter requirements than the Runtime.
        listing = subprocess.check_output(
            ["nvidia-smi", "--query-gpu=uuid,memory.used,mig.mode.current",
             "--format=csv,noheader,nounits"], env=self.env, timeout=10, text=True)
        rows = listing.strip().splitlines()
        assert len(rows) == 1, rows
        device, used, mode = [field.strip() for field in rows[0].split(",")]
        assert device == self.opts.unix_gpu and mode in ("Disabled", "[N/A]", "N/A"), rows
        self.idle = int(used)
        assert 0 <= self.idle <= 64 and not self.gpu_processes(), self.idle

    def fleet(self):
        return self.query("status")["fleet"]["w"]

    def check_preparation(self, job_id):
        fleet = self.fleet()
        prepared = fleet.get("prepared", {}).get(job_id, {})
        if prepared.get("failed"):
            raise RuntimeError(f"{job_id}: {prepared.get('problem', 'preparation failed')}")
        return fleet

    def start(self, stack):
        daemons = {}
        for name in ("v", "w"):
            log = stack.enter_context((self.root / f"{name}.log").open("w"))
            proc = subprocess.Popen([self.opts.bin / "gdacd", "--dir", self.dep / "nodes" / name],
                                    env=self.env, cwd=self.root, stdout=log, stderr=log)
            stack.callback(stop, proc)
            daemons[name] = proc

        def ready():
            for name, daemon in daemons.items():
                if daemon.poll() is not None:
                    raise RuntimeError(f"{name} exited, see {name}.log")
            try:
                status = self.query("status")
            except RuntimeError:
                return False
            return (status["health"].get("w", {}).get("readiness") == "ready"
                    and status["fleet"].get("w", {}).get("storage_ops"))

        wait("Worker readiness", ready, timeout=45)
        self.check_runtime()
        if self.opts.unix_gpu:
            hardware = self.fleet()["hardware"]
            assert [g["uuid"] for g in hardware["gpus"]] == [self.opts.unix_gpu]
        for alias, src in self.inputs.items():
            ref = f"test/{alias}@1.0.0"
            # The local voter reads the same trusted fixture first. The
            # Worker can only register a link matching that exact digest.
            for name in ("v", "w"):
                self.cli("package", "link", src, ref, "--node", name, timeout=180)

    def released(self, job_id, state):
        job = self.query("job", job_id)
        if not job.get("attempts"):
            self.check_preparation(job_id)
        if job["state"] in ("unknown", "failed"):
            raise RuntimeError(f"{job_id}: {job['state']}")
        if job["state"] == state and not job.get("allocation") and job.get("attempts"):
            last = job["attempts"][-1]
            if last.get("released") and not last.get("uncertain"):
                return job

    def settled(self, job_id, state, check_idle=True):
        job = wait(state, lambda: self.released(job_id, state))
        for attempt in job["attempts"]:
            assert attempt["node"] == "w" and attempt["released"] and not attempt.get("uncertain")
            assert attempt["gpus"] == [self.opts.unix_gpu or "virtual-0"]
        if self.opts.unix_gpu and check_idle:
            # Observe GPU cleanup independently. The driver can retire a
            # context shortly after the owning process exits.
            wait("GPU idle after release", lambda: not self.gpu_processes() and
                 int(self.gpu_query("--query-gpu=memory.used")) <= self.idle, timeout=15)
        return job["attempts"]

    def gpu_query(self, field):
        return subprocess.check_output(["nvidia-smi", "-i", self.opts.unix_gpu, field,
                                        "--format=csv,noheader,nounits"], env=self.env,
                                       timeout=10, text=True).strip()

    def gpu_processes(self):
        return self.gpu_query("--query-compute-apps=pid").splitlines()

    def submit(self, action):
        spec = self.root / (action + ".toml")
        write_job(spec, self.opts, "reference" if action in ("reference", "urgent") else "start")
        count = len(self.query("jobs", "-a") or [])
        self.cli("check", spec)
        assert len(self.query("jobs", "-a") or []) == count
        job_id = self.query("submit", spec)["id"]
        self.active.add(job_id)
        print(action, job_id, flush=True)
        return job_id

    def result(self, dest):
        assert (dest / "final").read_text() == "done\n"
        result = json.loads((dest / "result.json").read_text())
        assert result["gpu"] == self.opts.unix_gpu and result["seen"] == list(range(32))
        assert result["device"] == ("cpu" if self.opts.cpu else "cuda")
        return result

    def run(self, action, reference=None):
        job_id = self.submit(action)
        if action != "reference":
            def waiting():
                job = self.query("job", job_id)
                if job["state"] in ("failed", "unknown", "succeeded", "cancelled"):
                    raise RuntimeError(f"unexpected job state {job['state']}")
                progress = self.check_preparation(job_id).get("progress", {})
                return (job["state"] == "running" and
                        progress.get(job["attempts"][-1]["id"]) == "halfway")

            wait("midpoint", waiting)
            if self.opts.unix_gpu:
                processes = self.gpu_processes()
                assert len(processes) == 1 and processes[0].isdigit(), processes
            if action == "preempt":
                urgent = self.submit("urgent")
                finished = self.settled(urgent, "succeeded", check_idle=False)
                assert len(finished) == 1 and finished[0]["finalize"]["phase"] == "exited"
                dest = self.root / "export-urgent"
                self.cli("job", "export", urgent, dest)
                assert self.result(dest) == reference
                self.active.remove(urgent)
            else:
                self.cli(action, job_id)
            if action == "pause":
                self.settled(job_id, "paused")
                self.cli("resume", job_id)
        cancelled = action in ("cancel", "kill")
        attempts = self.settled(job_id, "cancelled" if cancelled else "succeeded")
        dest = self.root / ("export-" + action)
        self.cli("job", "export", job_id, dest)
        self.active.remove(job_id)
        resumed = action in ("pause", "preempt")
        assert len(attempts) == (2 if resumed else 1)
        if resumed or action == "cancel":
            assert attempts[0]["stops"][0]["reason"] == action
            assert (dest / "reason").read_text() == action
        if cancelled:
            assert not attempts[0].get("finalize")
            assert {p.name for p in dest.iterdir()} == ({"reason"} if action == "cancel" else set())
            return
        if resumed:
            assert attempts[1]["main"]["kind"] == "resume" and not attempts[0].get("finalize")
            assert (dest / "checkpoint.pt").stat().st_size > 0
        assert attempts[-1]["finalize"]["phase"] == "exited"
        result = self.result(dest)
        if resumed:
            assert result == reference
        return result


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bin", type=Path, required=True, help="directory with gdac and gdacd")
    modes = parser.add_mutually_exclusive_group(required=True)
    modes.add_argument("--cpu", action="store_true", help="Bubblewrap, no physical device")
    modes.add_argument("--unix-gpu", metavar="UUID", help="dedicated disposable NVIDIA Worker only")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--python", default="python3")
    parser.add_argument("--pythonpath")
    source.add_argument("--python-tree", type=Path, help="trusted, linkable Python tree with bin/python3")
    opts = parser.parse_args()
    if opts.unix_gpu is not None and not re.fullmatch(
            r"GPU-[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}", opts.unix_gpu):
        parser.error("pass a full NVIDIA GPU UUID")
    opts.bin = opts.bin.resolve(strict=True)
    if opts.python_tree:
        opts.python_tree = opts.python_tree.resolve(strict=True)
        if (opts.python_tree in (Path("/"), Path("/usr"), Path("/usr/local"), Path.home()) or
                not (opts.python_tree / "bin/python3").is_file() or
                (opts.python_tree / "bin/python3").is_symlink()):
            parser.error("use a dedicated tree with a regular bin/python3")
    if not __debug__ or (opts.unix_gpu and os.geteuid() != 0):
        parser.error("enable assertions and run the Unix test as the disposable host's root")
    root = Path(tempfile.mkdtemp(prefix="gdac-trial-", dir="/tmp"))
    network = Network(root, opts)
    print("Disposable deployment", root, flush=True)
    network.configure()
    with contextlib.ExitStack() as stack:
        network.start(stack)
        try:
            reference = network.run("reference")
            network.run("pause", reference)
            network.run("preempt", reference)
            network.run("cancel")
            network.run("kill")
        except BaseException:
            for job_id in network.active:
                with contextlib.suppress(Exception):
                    print(network.cli("job", job_id)[-1500:], flush=True)
                    print(str(network.fleet().get("prepared", {}))[-1000:], flush=True)
                with contextlib.suppress(Exception):
                    print(network.cli("logs", job_id)[-1500:], flush=True)
                with contextlib.suppress(Exception):
                    if network.query("job", job_id)["state"] == "running":
                        network.cli("kill", job_id)
                        network.settled(job_id, "cancelled")
            raise
    shutil.rmtree(root)
    print("PASS", "CPU rehearsal" if opts.cpu else "single GPU", flush=True)


if __name__ == "__main__":
    main()
