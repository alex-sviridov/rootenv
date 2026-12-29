"""The ubuntu-sshd image must survive what students do to sshd."""

import time

LAB = "deeplinux/deepssh"


def wait_for(check):
    for _ in range(20):
        if check():
            return True
        time.sleep(0.5)
    return False


def sshd_answers(server):
    return server.host.run("ssh-keyscan -t ed25519 127.0.0.1").stdout != ""


def test_every_server_has_its_own_host_key(lab):
    keys = {s.host.file("/etc/ssh/ssh_host_ed25519_key.pub").content_string for s in lab.servers.values()}
    assert len(keys) == len(lab.servers)


def test_sshd_comes_back_after_a_broken_config(lab):
    server = lab["bastion"]
    assert wait_for(lambda: sshd_answers(server))
    server.type("cp /etc/ssh/sshd_config /tmp/backup; echo Bogus >> /etc/ssh/sshd_config; pkill -HUP -o -x sshd")
    assert wait_for(lambda: not sshd_answers(server))
    assert server.running()
    server.type("cp /tmp/backup /etc/ssh/sshd_config")
    assert wait_for(lambda: sshd_answers(server))


def test_passwords_are_not_accepted(lab):
    result = lab["workstation"].host.run(
        "ssh -v -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PubkeyAuthentication=no root@app-1 true")
    assert result.rc != 0
    assert "Authentications that can continue: publickey\n" in result.stderr.replace("\r", "")
