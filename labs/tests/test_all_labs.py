"""Every lab must start, including its setup scripts."""

import pytest

from conftest import LABS

DEFINITIONS = LABS / "definitions"
ALL = sorted(str(p.relative_to(DEFINITIONS).with_suffix(""))
             for p in DEFINITIONS.rglob("*.yaml") if p.name != "index.yaml")


@pytest.mark.parametrize("lab", ALL, indirect=True)
def test_lab_starts(lab):
    stopped = [name for name, server in lab.servers.items() if not server.running()]
    assert not stopped


@pytest.mark.parametrize("lab", ALL, indirect=True)
def test_final_check_needs_work(lab):
    if not lab.final_checks:
        pytest.skip("no final check")
    assert lab.final_check()
