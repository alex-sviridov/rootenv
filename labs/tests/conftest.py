"""Runs a lab in Docker the way labenv-operator runs it in Kubernetes."""

import re
import subprocess
import time
from contextlib import contextmanager
from pathlib import Path

import pytest
import testinfra
import yaml

from labs_sync_exercises import extract_exercises

LABS = Path(__file__).parent.parent
GRADER_LINES = 10  # relay-grader matches the last 10 lines of a terminal


def docker(*args):
    done = subprocess.run(["docker", *args], capture_output=True, text=True)
    assert done.returncode == 0, f"docker {args[0]} failed:\n{done.stdout}{done.stderr}"
    return done.stdout.strip()


def resolve_image(name):
    """Images from labs/images are built, others are used as they are."""
    source = LABS / "images" / name
    if source.is_dir():
        docker("build", "--quiet", "--tag", f"lab-test/{name}", str(source))
        return f"lab-test/{name}"
    return name


class Server:
    """A lab server. `host` is a testinfra host: https://testinfra.readthedocs.io"""

    def __init__(self, lab, name, container):
        self.lab, self.name, self.container = lab, name, container
        self.host = testinfra.get_host(f"docker://{container}")

    def type(self, commands):
        """Runs commands as a student would type them, and grades the output.

        Commands are separated by blank lines; each runs in its own shell.
        """
        for command in commands.strip().split("\n\n"):
            result = self.host.run(command)
            output = f"# {command}\n{result.stdout}{result.stderr}"
            print(f"[{self.name}]", output)  # pytest shows it when the test fails
            self.lab.grade(self.name, output)
        self.lab.check()

    def running(self):
        return docker("inspect", "--format", "{{.State.Running}}", self.container) == "true"


class Lab:
    def __init__(self, path, project):
        definition = yaml.safe_load(path.read_text())
        self.assets = definition["environment"]["assets"]
        self.exercises = extract_exercises(definition["content"])
        self.final_checks = definition.get("finalCheck", {}).get("checks", [])
        self.passed = set()
        self.stamps = {}
        self.servers = {}
        self.project = project

    def __getitem__(self, name):
        return self.servers[name]

    def start(self):
        docker("network", "create", "--internal", self.project)
        for asset in self.assets:
            name = asset["name"]
            container = f"{self.project}-{name}"
            docker("run", "--detach", "--interactive", "--name", container, "--hostname", name,
                   "--network", self.project, "--network-alias", name, resolve_image(asset["image"]))
            self.servers[name] = Server(self, name, container)
        for asset in self.assets:
            if asset.get("setup"):
                docker("exec", self.servers[asset["name"]].container, "/bin/sh", "-ec", asset["setup"])
        time.sleep(2)  # lets a crashing server crash and sshd start

    def stop(self):
        for server in self.servers.values():
            docker("rm", "--force", server.container)
        docker("network", "rm", self.project)

    def grade(self, asset, output):
        recent = "\n".join(output.splitlines()[-GRADER_LINES:])
        for exercise in self.exercises:
            if exercise["type"] == "term" and exercise["asset"] in (None, asset) and re.search(exercise["template"], recent):
                self.passed.add(exercise["id"])

    def check(self):
        """Runs the scripts of "check" exercises, like relay-exec does: with a path only after a change."""
        for exercise in self.exercises:
            if exercise["type"] != "check" or exercise["id"] in self.passed:
                continue
            host = self.servers[exercise["asset"]].host
            if exercise["path"]:
                stamp = host.run("stat -L -c '%%i %%z' %s", exercise["path"]).stdout
                if self.stamps.get(exercise["id"]) == stamp:
                    continue
                self.stamps[exercise["id"]] = stamp
            done = host.run("timeout 10 sh -c %s", exercise["template"])
            print(f"[check {exercise['id']}] exit {done.rc}", done.stdout, done.stderr)
            if done.rc == 0:
                self.passed.add(exercise["id"])

    def final_check(self):
        """Runs the final check like relay-grader does. Returns the descriptions of the checks that failed."""
        return [check["description"] for check in self.final_checks if not all(
            self.servers[s["asset"]].host.run("timeout 30 sh -c %s", s["script"]).rc == 0
            for s in check["scripts"])]

    @contextmanager
    def task(self, number):
        """Checks that the task's exercises pass because of the commands in the block."""
        ids = {e["id"] for e in self.exercises if e["id"].startswith(f"{number}.")}
        self.check()
        assert not ids & self.passed, "exercises passed before the task was done"
        yield
        assert ids <= self.passed, f"exercises not passed: {ids - self.passed}"


@pytest.fixture(scope="module")
def lab(request):
    """The lab named in the module's LAB variable, e.g. "ex200/rhcsa1"."""
    path = getattr(request, "param", None) or request.module.LAB
    lab = Lab(LABS / "definitions" / f"{path}.yaml", "labtest-" + path.replace("/", "-"))
    if any(asset.get("type") == "vm" for asset in lab.assets):
        pytest.skip("virtual machines cannot run in Docker")
    try:
        lab.start()
        yield lab
    finally:
        lab.stop()
