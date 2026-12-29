LAB = "deeplinux/deepssh"

RELOAD = "sshd -t && pkill -HUP -o -x sshd && sleep 1"
SERVERS = ("bastion", "app-1")


def test_1_legacy_access(lab):
    with lab.task(1):
        # Answers "yes" to the host key question for the rest of the lab.
        lab["workstation"].type("echo 'StrictHostKeyChecking accept-new' > /etc/ssh/ssh_config.d/test.conf")
        lab["workstation"].type("ssh root@bastion echo OK")


def test_2_host_ca(lab):
    with lab.task(2):
        lab["ca-host"].type("""
ssh-keygen -t ed25519 -f /etc/ssh-ca/host_ca -C "host CA" -N ""

ssh-keyscan -t ed25519 bastion 2>/dev/null | cut -d' ' -f2- > /tmp/bastion_host_key.pub
ssh-keyscan -t ed25519 app-1 2>/dev/null | cut -d' ' -f2- > /tmp/app-1_host_key.pub

ssh-keygen -s /etc/ssh-ca/host_ca -I bastion-host-2026 -h -n bastion,bastion.lab -V +52w /tmp/bastion_host_key.pub

ssh-keygen -s /etc/ssh-ca/host_ca -I app-1-host-2026 -h -n app-1,app-1.lab -V +52w /tmp/app-1_host_key.pub

ssh-keygen -L -f /tmp/bastion_host_key-cert.pub
""")


def test_3_host_certificates(lab):
    with lab.task(3):
        lab["workstation"].type("""
scp root@ca-host:/tmp/bastion_host_key-cert.pub root@ca-host:/tmp/app-1_host_key-cert.pub /tmp/

scp /tmp/bastion_host_key-cert.pub root@bastion:/etc/ssh/ssh_host_ed25519_key-cert.pub

scp /tmp/app-1_host_key-cert.pub root@app-1:/etc/ssh/ssh_host_ed25519_key-cert.pub
""")
        for name in SERVERS:
            lab[name].type("echo 'HostCertificate /etc/ssh/ssh_host_ed25519_key-cert.pub' >> /etc/ssh/sshd_config")
            lab[name].type(RELOAD)
        lab["workstation"].type("""
CA=$(ssh root@ca-host cat /etc/ssh-ca/host_ca.pub)
ssh-keygen -R bastion
ssh-keygen -R app-1
echo "@cert-authority bastion,app-1,*.lab $CA" >> ~/.ssh/known_hosts

rm /etc/ssh/ssh_config.d/test.conf

ssh -v root@bastion true 2>&1 | grep 'Server host certificate'

ssh -v root@app-1 true 2>&1 | grep 'Server host certificate'
""")
    for name in SERVERS:
        assert lab["workstation"].host.run(f"ssh -o BatchMode=yes root@{name} true").rc == 0


def test_4_user_ca(lab):
    with lab.task(4):
        lab["ca-host"].type("""
cd /etc/ssh-ca
ssh-keygen -t ed25519 -f user_ca -C "user CA" -N ""
ssh-keygen -l -f user_ca.pub
""")


def test_5_user_certificate(lab):
    with lab.task(5):
        lab["workstation"].type("scp ~/.ssh/id_ed25519.pub root@ca-host:/tmp/engineer_key.pub")
        lab["ca-host"].type(
            "ssh-keygen -s /etc/ssh-ca/user_ca -I engineer@workstation -n engineer -V +8h -z 1001 /tmp/engineer_key.pub")
        lab["workstation"].type("""
scp root@ca-host:/tmp/engineer_key-cert.pub ~/.ssh/id_ed25519-cert.pub

scp root@ca-host:/etc/ssh-ca/user_ca.pub /tmp/

scp /tmp/user_ca.pub root@bastion:/etc/ssh/user_ca.pub

scp /tmp/user_ca.pub root@app-1:/etc/ssh/user_ca.pub
""")
        for name in SERVERS:
            lab[name].type("""
cat >> /etc/ssh/sshd_config <<'EOF'
TrustedUserCAKeys /etc/ssh/user_ca.pub
AuthorizedPrincipalsFile /etc/ssh/auth_principals/%u
EOF

mkdir -p /etc/ssh/auth_principals
""")
        lab["bastion"].type("""
echo "engineer" > /etc/ssh/auth_principals/engineer
echo "admin" > /etc/ssh/auth_principals/root
""")
        lab["app-1"].type(r"""
printf "engineer\nadmin\n" > /etc/ssh/auth_principals/appuser
echo "admin" > /etc/ssh/auth_principals/root
""")
        for name in SERVERS:
            lab[name].type("""
sed -i 's/^#*PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config
sed -i 's/^#*PermitRootLogin.*/PermitRootLogin prohibit-password/' /etc/ssh/sshd_config
rm -f /home/*/.ssh/authorized_keys /root/.ssh/authorized_keys
""")
            lab[name].type(RELOAD)
        lab["workstation"].type("""
ssh engineer@bastion echo OK

ssh -o BatchMode=yes root@bastion echo SHOULD_FAIL
""")
        lab["bastion"].type("tail -n 5 /var/log/auth.log")


def test_6_proxy_jump(lab):
    with lab.task(6):
        lab["workstation"].type("""
cat > ~/.ssh/config <<'EOF'
Host bastion
    HostName bastion
    User engineer
    IdentityFile ~/.ssh/id_ed25519
    CertificateFile ~/.ssh/id_ed25519-cert.pub
Host app-1
    HostName app-1
    User appuser
    ProxyJump bastion
    IdentityFile ~/.ssh/id_ed25519
    CertificateFile ~/.ssh/id_ed25519-cert.pub
EOF
chmod 600 ~/.ssh/config

ssh app-1 whoami
""")
    bastion_ip = lab["bastion"].host.check_output("hostname -i")
    log = lab["app-1"].host.file("/var/log/auth.log").content_string
    assert f"Accepted publickey for appuser from {bastion_ip}" in log


def test_7_match(lab):
    with lab.task(7):
        lab["ca-host"].type("""
cp /tmp/engineer_key.pub /tmp/admin_key.pub

ssh-keygen -s /etc/ssh-ca/user_ca -I admin@workstation -n admin -V +8h -z 1002 /tmp/admin_key.pub
""")
        lab["workstation"].type("""
scp root@ca-host:/tmp/admin_key-cert.pub ~/.ssh/id_ed25519-admin-cert.pub

cat >> ~/.ssh/config <<'EOF'
Host bastion-root
    HostName bastion
    User root
    IdentityFile ~/.ssh/id_ed25519
    CertificateFile ~/.ssh/id_ed25519-admin-cert.pub
Host app-1-root
    HostName app-1
    User root
    ProxyJump bastion-root
    IdentityFile ~/.ssh/id_ed25519
    CertificateFile ~/.ssh/id_ed25519-admin-cert.pub
EOF
""")
        lab["bastion"].type("""
cat >> /etc/ssh/sshd_config <<'EOF'
Match User engineer
    AllowTcpForwarding local
    PermitOpen app-1:22
    X11Forwarding no
    PermitTunnel no
EOF
""")
        lab["bastion"].type(RELOAD)
        lab["workstation"].type("""
ssh -W localhost:22 bastion < /dev/null

ssh -W localhost:22 bastion-root < /dev/null

ssh app-1-root whoami
""")
    host = lab["workstation"].host
    assert host.check_output("ssh app-1 whoami") == "appuser"
    assert host.run("ssh -o BatchMode=yes root@app-1 whoami").rc != 0


def test_8_revocation(lab):
    with lab.task(8):
        lab["ca-host"].type("""
echo 'serial: 1001' > /tmp/krl_spec.txt
ssh-keygen -k -f /etc/ssh-ca/krl -s /etc/ssh-ca/user_ca.pub /tmp/krl_spec.txt

ssh-keygen -Q -f /etc/ssh-ca/krl /tmp/engineer_key-cert.pub
""")
        lab["workstation"].type("""
scp root@ca-host:/etc/ssh-ca/krl /tmp/

scp /tmp/krl bastion-root:/etc/ssh/user_krl

scp /tmp/krl app-1-root:/etc/ssh/user_krl
""")
        for name in SERVERS:
            lab[name].type("sed -i '1i RevokedKeys /etc/ssh/user_krl' /etc/ssh/sshd_config")
            lab[name].type(RELOAD)
        lab["workstation"].type("ssh -o BatchMode=yes bastion echo FAIL")
        lab["bastion"].type("tail -n 5 /var/log/auth.log")

    # Updating the list must keep earlier revocations and need no reload.
    lab["ca-host"].type("""
echo 'serial: 1000' > /tmp/krl_update.txt
ssh-keygen -k -u -f /etc/ssh-ca/krl -s /etc/ssh-ca/user_ca.pub /tmp/krl_update.txt
""")
    lab["workstation"].type("""
scp root@ca-host:/etc/ssh-ca/krl /tmp/

scp /tmp/krl bastion-root:/etc/ssh/user_krl.new

ssh bastion-root mv /etc/ssh/user_krl.new /etc/ssh/user_krl
""")
    host = lab["workstation"].host
    assert host.run("ssh -o BatchMode=yes bastion true").rc != 0
    assert host.check_output("ssh bastion-root echo OK") == "OK"
    assert "revoked" in lab["bastion"].host.file("/var/log/auth.log").content_string


def test_9_new_hire(lab):
    with lab.task(9):
        lab["workstation"].type("scp /tmp/newhire_id_ed25519.pub root@ca-host:/tmp/newhire_key.pub")
        lab["ca-host"].type(
            "ssh-keygen -s /etc/ssh-ca/user_ca -I newhire@workstation -n engineer -V +8h -z 1003 /tmp/newhire_key.pub")
        lab["workstation"].type("""
scp root@ca-host:/tmp/newhire_key-cert.pub /tmp/newhire_id_ed25519-cert.pub

cat >> ~/.ssh/config <<'EOF'
Host bastion-newhire
    HostName bastion
    User engineer
    IdentityFile /tmp/newhire_id_ed25519
    CertificateFile /tmp/newhire_id_ed25519-cert.pub
Host app-1-newhire
    HostName app-1
    User appuser
    ProxyJump bastion-newhire
    IdentityFile /tmp/newhire_id_ed25519
    CertificateFile /tmp/newhire_id_ed25519-cert.pub
EOF

ssh app-1-newhire 'echo "hello from newhire" > /home/appuser/hello-from-newhire.txt'

ssh app-1-newhire cat /home/appuser/hello-from-newhire.txt
""")
        lab["bastion"].type("grep 'serial 1003' /var/log/auth.log")
    assert lab["workstation"].host.run("ssh -o BatchMode=yes root@app-1-newhire whoami").rc != 0
