import importlib.util
from pathlib import Path

import pytest
import yaml

from labs_sync_final_check import final_check_errors, final_check_fields

SCRIPT = {"asset": "server-0", "script": "true"}
CHECK = {"description": "d", "scripts": [SCRIPT]}


@pytest.mark.parametrize("final_check, error", [
    ({"checks": [CHECK]}, None),
    ({"content": "Reboot first.", "checks": [CHECK, CHECK]}, None),
    (None, "must be a mapping"),
    ({"checks": []}, "non-empty list"),
    ({"content": 5, "checks": [CHECK]}, "content must be text"),
    ({"text": "x", "checks": [CHECK]}, "unknown key 'text'"),
    ({"checks": ["true"]}, "checks[0] must be a mapping"),
    ({"checks": [{"scripts": [SCRIPT]}]}, "description is required"),
    ({"checks": [{"description": "d"}]}, "scripts must be a non-empty list"),
    ({"checks": [{**CHECK, "script": "true"}]}, "unknown key 'script'"),
    ({"checks": [{"description": "d", "scripts": ["true"]}]}, "scripts[0] must be a mapping"),
    ({"checks": [{"description": "d", "scripts": [{"asset": "server-0"}]}]}, "script is required"),
    # An unquoted true is a boolean in YAML.
    ({"checks": [{"description": "d", "scripts": [{**SCRIPT, "script": True}]}]}, "script is required"),
    ({"checks": [{"description": "d", "scripts": [{"script": "true"}]}]}, "asset is required"),
    ({"checks": [{"description": "d", "scripts": [{**SCRIPT, "asset": "server-9"}]}]}, "'server-9' not found"),
    ({"checks": [{"description": "d", "scripts": [{**SCRIPT, "asset": "vm-0"}]}]}, "needs the protocol ssh"),
])
def test_final_check_errors(final_check, error):
    errors = final_check_errors(final_check, {"server-0", "vm-0"}, {"vm-0"})
    assert (errors == []) if error is None else (len(errors) == 1 and error in errors[0])


def test_fields_keep_scripts_and_descriptions_private():
    fields = final_check_fields({"content": "Reboot first.", "checks": [CHECK, CHECK]})
    assert fields["final_page"] == {"content": "Reboot first."}
    assert fields["final_check"] == [{"id": "1", **CHECK}, {"id": "2", **CHECK}]


def test_page_exists_without_content():
    assert final_check_fields({"checks": [CHECK]})["final_page"] == {"content": ""}


def test_fields_are_cleared_without_final_check():
    assert final_check_fields(None) == {"final_page": None, "final_check": None}


def _load_labs_sync(labs_dir):
    spec = importlib.util.spec_from_file_location("labs_sync", Path(__file__).parent / "labs-sync.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.LABS_DIR = labs_dir
    return module


@pytest.fixture
def write_lab(tmp_path):
    def write(**sections):
        path = tmp_path / "mylab.yaml"
        path.write_text(yaml.dump({
            "meta": {"title": "My Lab"},
            "content": [{"title": "Task 1", "content": "text"}],
            "environment": {"assets": [{"name": "server-0"}]},
            **sections,
        }))
        return path
    return write


@pytest.mark.parametrize("sections, valid", [
    ({}, True),
    ({"finalCheck": {"checks": [CHECK]}}, True),
    ({"finalCheck": {"checks": []}}, False),
    ({"finalCheck": None}, False),  # the key without anything below it
])
def test_validate_lab(tmp_path, write_lab, sections, valid):
    assert _load_labs_sync(tmp_path).validate_lab(write_lab(**sections)) is valid


def test_upload(tmp_path, write_lab, monkeypatch):
    labs_sync = _load_labs_sync(tmp_path)
    saved = {}
    monkeypatch.setattr(labs_sync, "upsert_record", lambda token, collection, record_id, record: saved.update(record))
    labs_sync.upsert_lab("token", write_lab(finalCheck={"checks": [CHECK]}))
    assert saved["final_page"] == {"content": ""}
    assert saved["final_check"] == [{"id": "1", **CHECK}]
