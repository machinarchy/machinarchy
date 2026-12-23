# A stock OpenSSH server for test/sshreliability: Debian's sshd_config is left
# as it is, so MaxStartups and the other limits have their defaults. Not a
# production image.
FROM debian:trixie-slim
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-server \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -m -s /bin/sh deploy \
 && mkdir -p /run/sshd
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
