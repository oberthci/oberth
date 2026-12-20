"""Load pinned gate tools and select their trusted Go module closure."""
import atexit
from functools import cache
import os
import hashlib
import json
import platform
import re
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile


def args(root, action, *arguments):
    modfile = os.environ.get("OBERTH_TOOLS_MODFILE", str(root / "go.mod"))
    return ["go", action, "-modfile=" + modfile, *arguments]


def environment():
    return {**os.environ, "GOWORK": "off", "GOFLAGS": "-mod=readonly -p=2 -buildvcs=false", "GOTOOLCHAIN": "local"}


def run(argv, *, capture_output=False, check=False, **options):
    if capture_output:
        options.update(stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    with subprocess.Popen(argv, start_new_session=True, **options) as child:
        try:
            stdout, stderr = child.communicate()
        except BaseException:
            try:
                os.killpg(child.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            try:
                child.wait(timeout=5)
            except subprocess.TimeoutExpired:
                pass
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            child.wait()
            raise
    result = subprocess.CompletedProcess(argv, child.returncode, stdout, stderr)
    if check:
        result.check_returncode()
    return result


@cache
def binary(modfile, package):
    scratch = Path(os.environ.get("GOTMPDIR", Path.home() / ".cache/go-tmp"))
    scratch.mkdir(parents=True, exist_ok=True)
    directory = tempfile.TemporaryDirectory(prefix="oberth-tool-", dir=scratch)
    root = Path(directory.name)
    program = root / "tool"
    try:
        shutil.copyfile(modfile, root / "go.mod")
        shutil.copyfile(modfile.with_suffix(".sum"), root / "go.sum")
        # go tool -n builds the declared tool and prints its cached executable.
        # Keep a private copy for the lifetime of this launcher.
        built = run(["go", "tool", "-n", package], cwd=root, env=environment(),
                    text=True, capture_output=True, check=True)
        shutil.copyfile(built.stdout.removesuffix("\n"), program)
        program.chmod(0o555)
    except BaseException:
        directory.cleanup()
        raise
    atexit.register(directory.cleanup)
    return str(program)


def tool(modfile, package, execute, *arguments):
    try:
        program = binary(Path(modfile).resolve(), package)
    except subprocess.CalledProcessError as error:
        return subprocess.CompletedProcess(error.cmd, error.returncode,
                                           stdout=(error.stdout or "") + (error.stderr or ""))
    return execute([program, *arguments], env=environment())

def reachability(root, execute, module, report):
    """Prove both root sets and link the product, or defer to the diagnostic analyzer."""
    product = Path(report["Product"])
    roots = report["Roots"] or []
    product_import = module+"/"+str(product)
    if product_import not in roots or any(p.is_symlink() for p in (product, *product.glob("*.go"))):
        return None
    source = root/"hack/tools/guard_reachability.go"
    pin = root/"hack/tools/deadcode.mod"
    result = execute(["go", "run", "-modfile="+str(pin), str(source), module,
                      " ".join(roots), *(report["Packages"] or [])], env=dict(environment(), GOGC="50"))
    if result.returncode:
        return None
    return execute(["go", "build", "-p=2", "-buildvcs=false", "-buildmode=exe", "-o", os.devnull, product_import])


def checksum(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(64 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def pin_previous_client(root, version, sums):
    pattern = (root / "internal/workflowpolicy/release-version.pattern").read_text().strip()
    if not re.fullmatch(pattern, version):
        raise ValueError("Previous client release version is invalid.")
    entries = dict((name, digest) for digest, name in (line.split() for line in sums.read_text().splitlines()))
    targets = ("darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64")
    pins = {target: entries.get("oberth-" + target, "") for target in targets}
    if any(not re.fullmatch("[0-9a-f]{64}", digest) for digest in pins.values()):
        raise ValueError("Previous client checksums are incomplete.")
    (root / ".oberth/pins/previous-client.json").write_text(json.dumps({"version": version, "sha256": pins}, indent=2) + "\n")


def previous_client(root, cache):
    pin = json.loads((root / ".oberth/pins/previous-client.json").read_text())
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine(), platform.machine())
    target = platform.system().lower() + "-" + arch
    expected = pin["sha256"][target]
    if not re.fullmatch("[0-9a-f]{64}", expected):
        raise ValueError("Previous client checksum is invalid.")
    program = cache / expected / "oberth"
    if not program.exists():
        cache.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(prefix="previous-client-", dir=cache) as scratch:
            downloaded = Path(scratch) / "download"
            origin = re.search(r'^const Origin = "(.*)"$', (root / "internal/releaseverify/origin.go").read_text(), re.M)[1]
            url = origin + "/" + pin["version"] + "/oberth-" + target
            try:
                run(["curl", "--disable", "--fail", "--silent", "--show-error", "--location",
                     "--proto", "=https", "--proto-redir", "=https", "--max-redirs", "3",
                     "--max-time", "120", "--max-filesize", "268435456", "--output", str(downloaded), url],
                    capture_output=True, check=True)
            except subprocess.CalledProcessError as error:
                detail = (error.stderr or b"").decode(errors="replace").strip()
                raise RuntimeError(f"Previous client download failed (curl {error.returncode}): {detail}") from None
            if checksum(downloaded) != expected:
                raise ValueError("Previous client checksum differs.")
            downloaded.chmod(0o555)
            program.parent.mkdir(exist_ok=True)
            downloaded.replace(program)
            return program
    if checksum(program) != expected:
        raise ValueError("Previous client cache checksum differs.")
    return program


if __name__ == "__main__":
    for received in (signal.SIGINT, signal.SIGTERM):
        signal.signal(received, lambda received, frame: sys.exit(128 + received))
    root = Path(__file__).resolve().parents[2]
    if sys.argv[1] == "previous-client":
        cache = Path(subprocess.check_output(["go", "env", "GOCACHE"], text=True).strip()) / "oberth-tools/previous-client"
        print(previous_client(root, cache))
        sys.exit(0)
    if sys.argv[1] == "pin-previous-client":
        pin_previous_client(root, sys.argv[2], Path(sys.argv[3]))
        sys.exit(0)
    modules = {"lint": ("go.mod", "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"),
               "deadcode": ("deadcode.mod", "golang.org/x/tools/cmd/deadcode")}
    manifest, package = modules[sys.argv[1]]
    result = tool(Path(__file__).with_name(manifest), package, run, *sys.argv[2:])
    if result.stdout:
        print(result.stdout, end="", file=sys.stderr if result.returncode else sys.stdout)
    sys.exit(result.returncode if result.returncode >= 0 else 128 - result.returncode)
