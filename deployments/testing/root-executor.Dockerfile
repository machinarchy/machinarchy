# Local-only systemd host for test/e2e/privileged_test.go: sshd, sudo, and what
# the agent's install-systemd.sh and executor.prepare need. The test builds it, runs it with
# --privileged (systemd as PID 1) and removes it. Never use it as a
# production image.
FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends systemd systemd-sysv openssh-server sudo \
    && rm -rf /var/lib/apt/lists/* \
    && systemctl enable ssh
# The build context holds the agent binary, its installer and its units.
COPY . /opt/agent/
CMD ["/sbin/init"]
