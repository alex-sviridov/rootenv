LAB = "ex200/rhcsa1"


def test_2_change_owner(lab):
    lab["server-0"].type("touch /tmp/labfile")
    with lab.task(2):
        lab["server-0"].type("chown bob:wheel /tmp/labfile")
