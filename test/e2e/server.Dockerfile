FROM debian:12-slim
RUN echo 'Acquire::Retries "5";' >/etc/apt/apt.conf.d/retry && apt-get update && apt-get install -y --no-install-recommends openssh-server rsync sudo \
    && rm -rf /var/lib/apt/lists/* && mkdir -p /run/sshd
COPY server.sh /server.sh
CMD ["bash", "/server.sh"]
