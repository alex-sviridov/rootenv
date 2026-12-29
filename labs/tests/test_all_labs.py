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
