"""Checks what users may do with attempts, against a real PocketBase in Docker."""

import itertools
import subprocess
import time
import urllib.request
from pathlib import Path

import pytest

from pocketbase import api, authenticate

BACKEND = Path(__file__).parent.parent
IMAGE = "rootenv-backend-test"
ADMIN, PASSWORD = "admin@test.local", "password123"
DATA = "/app/pb_data:uid=10001"  # the user of the image
ATTEMPTS = "/api/collections/attempts/records"
CHECKS = [{"id": "1", "description": "a hint", "scripts": [{"asset": "server-0", "script": "a secret"}]}]

emails = (f"user{n}@test.local" for n in itertools.count())


def docker(*args):
    return subprocess.run(["docker", *args], check=True, capture_output=True, text=True).stdout.strip()


@pytest.fixture(scope="module", autouse=True)
def container():
    docker("build", "--quiet", "--tag", IMAGE, str(BACKEND))
    name = docker("run", "--detach", "--tmpfs", DATA, "--publish", "127.0.0.1::8090", IMAGE)
    try:
        with pytest.MonkeyPatch.context() as env:
            env.setenv("POCKETBASE_URL", f"http://{docker('port', name, '8090')}/api")
            env.setenv("POCKETBASE_ADMIN_EMAIL", ADMIN)
            env.setenv("POCKETBASE_ADMIN_PASSWORD", PASSWORD)
            wait_until_healthy(f"http://{docker('port', name, '8090')}/api/health")
            docker("exec", name, "/app/pocketbase", "superuser", "upsert", ADMIN, PASSWORD)
            yield name
    finally:
        docker("rm", "--force", name)


def wait_until_healthy(url):
    for _ in range(60):
        try:
            return urllib.request.urlopen(url, timeout=1)
        except OSError:
            time.sleep(0.5)
    raise TimeoutError("PocketBase does not start")


@pytest.fixture(scope="module")
def admin(container):
    token = authenticate()
    for lab, fields in {
        "plain": {"final_page": None, "final_check": None},
        "final": {"final_page": {"content": ""}, "final_check": CHECKS},
    }.items():
        status, resp = api(token, "POST", "/api/collections/labs/records", {"id": lab, "title": lab, "type": "lab", **fields})
        assert status == 200, resp
    return token


class User:
    def __init__(self, admin):
        email = next(emails)
        account = {"email": email, "password": PASSWORD, "passwordConfirm": PASSWORD}
        status, resp = api(None, "POST", "/api/collections/users/records", account)
        assert status == 200, resp
        _, auth = api(None, "POST", "/api/collections/users/auth-with-password", {"identity": email, "password": PASSWORD})
        self.admin, self.token, self.id = admin, auth["token"], auth["record"]["id"]

    def start(self, lab, state="provisioned", **fields):
        status, attempt = api(self.token, "POST", ATTEMPTS, {"user": self.id, "lab": lab, "lab_name": lab, **fields})
        assert status == 200, attempt
        self.attempt = attempt
        if state != "new":
            assert api(self.admin, "PATCH", f"{ATTEMPTS}/{attempt['id']}", {"current_state": state})[0] == 200
        return attempt

    def change(self, **fields):
        return api(self.token, "PATCH", f"{ATTEMPTS}/{self.attempt['id']}", fields)[0]


@pytest.fixture
def user(admin):
    return User(admin)


def test_finish_then_decommission(user):
    assert user.start("final")["final_check"] == {"state": "open"}
    assert user.change(desired_state="finished") == 200
    assert user.change(desired_state="finished") == 403
    assert user.change(desired_state="provisioned") == 403
    assert user.change(desired_state="decommissioned") == 200
    assert user.change(desired_state="finished") == 403


@pytest.mark.parametrize("state", ["new", "provisioning", "failed", "decommissioned"])
def test_only_a_running_attempt_can_be_finished(user, state):
    user.start("final", state)
    assert user.change(desired_state="finished") == 403


def test_a_lab_without_final_check_cannot_be_finished(user):
    assert user.start("plain")["final_check"] is None
    assert user.change(desired_state="finished") == 403


@pytest.mark.parametrize("lab, stored", [("plain", None), ("final", {"state": "open"})])
def test_a_user_cannot_create_a_passed_result(user, lab, stored):
    assert user.start(lab, final_check={"state": "finished"})["final_check"] == stored


def test_a_user_cannot_change_the_result(user):
    user.start("final")
    assert user.change(final_check={"state": "finished"}) == 403
    assert user.change(desired_state="finished", final_check={"state": "finished"}) == 403


def test_another_user_cannot_finish(user, admin):
    user.start("final")
    assert api(User(admin).token, "PATCH", f"{ATTEMPTS}/{user.attempt['id']}", {"desired_state": "finished"})[0] == 404


def test_scripts_and_descriptions_are_not_public(user):
    _, lab = api(None, "GET", "/api/collections/labs_userview/records/final")
    assert lab["final_page"] == {"content": ""}
    assert "final_check" not in lab
    user.start("final")
    _, attempt = api(user.token, "GET", f"{ATTEMPTS}/{user.attempt['id']}?expand=lab")
    assert "a hint" not in str(attempt) and "a secret" not in str(attempt)


def test_migration_can_be_reverted():
    commands = "./pocketbase migrate up && echo y | ./pocketbase migrate down 1 && ./pocketbase migrate up"
    docker("run", "--rm", "--tmpfs", DATA, IMAGE, "sh", "-ec", commands)
