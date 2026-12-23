FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-X main.version=e2e" -o /ssh2 .

FROM debian:12-slim
RUN echo 'Acquire::Retries "5";' >/etc/apt/apt.conf.d/retry && apt-get update && apt-get install -y --no-install-recommends \
    dbus expect fish git gnome-keyring libsecret-tools openssh-client rsync zsh \
    && rm -rf /var/lib/apt/lists/* && useradd -m -s /bin/bash me
COPY --from=build /ssh2 /usr/local/bin/ssh2
COPY test/e2e/test.sh test/e2e/session.exp /test/
USER me
WORKDIR /home/me
ENV LC_ALL=C.UTF-8 SSH2_LANG=en
CMD ["dbus-run-session", "--", "bash", "/test/test.sh"]
