LAB = "ex200/rhcsa1"


def test_2_change_owner(lab):
    lab["server-0"].type("touch /tmp/labfile")
    with lab.task(2):
        lab["server-0"].type("chown bob:wheel /tmp/labfile")


def test_3_set_permissions(lab):
    with lab.task(3):
        lab["server-0"].type("chmod u=rwx,g=rx,o= /tmp/labfile")


def test_4_sticky_directory(lab):
    lab["server-0"].type("mkdir /tmp/shared")
    with lab.task(4):
        lab["server-0"].type("chmod 1775 /tmp/shared")


def test_5_umask(lab):
    with lab.task(5):
        lab["server-0"].type("""
umask 027
touch /tmp/umasktest
""")


def test_final_check(lab):
    assert lab.final_check() == []
    lab["server-0"].type("chmod 755 /tmp/labfile")
    assert lab.final_check() == ["/tmp/labfile belongs to bob:wheel and has mode 750"]
