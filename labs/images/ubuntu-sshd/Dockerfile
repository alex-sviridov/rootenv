FROM ubuntu:26.04
LABEL org.opencontainers.image.source=https://github.com/alex-sviridov/rootenv

RUN apt-get update -y && \
    DEBIAN_FRONTEND=noninteractive apt-get upgrade -y && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        openssh-server \
        openssh-client \
        busybox-static \
        ca-certificates \
        sudo \
        vim \
        less \
        curl \
        wget \
        iputils-ping \
        iproute2 \
        net-tools \
        dnsutils \
        tcpdump \
        netcat-openbsd \
        rsync \
        procps \
        psmisc \
        lsof \
    && rm -rf /var/lib/apt/lists/* && \
    `# The package creates host keys; every server must generate its own.` \
    rm -f /etc/ssh/ssh_host_* && \
    `# Part of the base image, not used here.` \
    rm -f /usr/bin/pebble && \
    mkdir -p /run/sshd && \
    chmod u+s /usr/bin/ping

COPY sshd_config /etc/ssh/sshd_config
COPY inittab /etc/inittab

EXPOSE 22

ENTRYPOINT ["/bin/busybox", "init"]
