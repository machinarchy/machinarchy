# Local-only systemd host for test/e2e/privileged_test.go: sshd, sudo, and what
# the agent's install-systemd.sh and executor.prepare need. The test builds it, runs it with
# --privileged (systemd as PID 1) and removes it. Never use it as a
# production image.
FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends systemd systemd-sysv openssh-server sudo iptables \
    && rm -rf /var/lib/apt/lists/* \
    && systemctl enable ssh
# Two empty packages in a local repository, the only source left, so that
# package items need no network.
RUN set -eu; mkdir -p /opt/repo; cd /opt/repo; : >Packages; \
    for name in machinarchy-e2e-allowed machinarchy-e2e-other; do \
      mkdir -p "/tmp/$name/DEBIAN"; \
      printf 'Package: %s\nVersion: 1.0\nArchitecture: all\nMaintainer: e2e <e2e@example.invalid>\nDescription: test\n' "$name" >"/tmp/$name/DEBIAN/control"; \
      dpkg-deb --build --root-owner-group "/tmp/$name" "$name.deb"; \
      { cat "/tmp/$name/DEBIAN/control"; \
        printf 'Filename: ./%s.deb\nSize: %s\nSHA256: %s\n\n' "$name" "$(stat -c %s "$name.deb")" "$(sha256sum "$name.deb" | cut -d' ' -f1)"; \
      } >>Packages; \
    done; \
    rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/* /tmp/machinarchy-e2e-*; \
    echo 'deb [trusted=yes] file:/opt/repo ./' >/etc/apt/sources.list; \
    apt-get update
# Two idle units, neither running nor enabled, for service items.
RUN for name in e2e-allowed e2e-other; do \
      printf '[Service]\nExecStart=/bin/sleep infinity\n[Install]\nWantedBy=multi-user.target\n' >"/etc/systemd/system/$name.service"; \
    done
# The build context holds the agent binary, its installer and its units.
COPY . /opt/agent/
CMD ["/sbin/init"]
