# ssh2

[![CI](https://github.com/imdake/ssh2/actions/workflows/ci.yml/badge.svg)](https://github.com/imdake/ssh2/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

English · [简体中文](README.zh-CN.md)

An SSH manager for people who like their terminal. Find a host, press Enter, and you are in: in the tab you already have, with the `ssh` you already use.

![The host list](docs/images/list.en.png)

There is no server to run, no account, and no telemetry.

[Features](#features) · [Install](#install) · [Quick start](#quick-start) · [Examples](#examples) · [How it works](#how-it-works) · [FAQ](#faq) · [Documentation](#documentation)

## Is it for you?

ssh2 was made for one person who looks after many servers, often old ones or ones that belong to somebody else. It fits if you:

- keep hosts in shell aliases or in a long `~/.ssh/config`
- have servers that only accept a password, or are reached through a jump host
- meet errors like `no matching host key type found`
- install the same software on several servers

It is not the right tool if you need shared accounts, permissions or session recording for a team, a graphical file browser, or Windows.

## Features

**Connect**

- Search by name, address or tag. Groups share a user, port, jump host and note.
- See which hosts are online. The iTerm tab turns red while you are on a production host.
- Hosts are normal OpenSSH config, so `ssh`, `scp`, `rsync`, Git and your editor know them too.

**Log in**

- Passwords are kept in the system keychain and filled in for you, through jump hosts as well.
- `ssh2 doctor` tells you why a login fails, and can enable outdated algorithms for that one host only.
- `ssh2 setup` moves a server from password to key. If the key stops working, the server undoes the change by itself.

**Work on many hosts**

- `ssh2 run` runs a script or command on a group, with sudo, extra files, logs, and a retry for the hosts that failed.
- Tunnels keep running in the background and reconnect.
- `ssh2 sync` keeps several computers equal through a private Git repository, without the passwords.

![Run a script on a group](docs/images/run.en.png)

**Make it yours**

- Five themes, each dark and light, with a live preview. Colors, borders, density and columns can be changed.
- Plugins are small programs in any language.
- The commands and the interface speak English and Chinese. They follow your system, or `ssh2 lang en` and `ssh2 lang zh` choose one.

![The theme picker](docs/images/themes.en.png)

## Install

| You need | For |
| --- | --- |
| macOS or Linux with OpenSSH | everything |
| OpenSSH 8.5 or newer on your computer (`ssh -V`) | filling in passwords; the servers may be older |
| Linux: `secret-tool` and a keyring such as GNOME Keyring or KWallet | saving passwords |

`secret-tool` is in the package `libsecret-tools` (Debian, Ubuntu) or `libsecret` (Fedora, Arch).

### Download

Get the file for your system from [Releases](https://github.com/imdake/ssh2/releases). `checksums.txt` there lets you check it.

```bash
# macOS and Linux
tar xzf ssh2_*.tar.gz ssh2
sudo install -m 755 ssh2 /usr/local/bin/ssh2

# or a package
sudo apt install ./ssh2_*.deb       # Debian, Ubuntu
sudo dnf install ./ssh2_*.rpm       # Fedora, RHEL
```

The files are not signed by Apple. If macOS refuses to open a file you downloaded with a browser, run `xattr -d com.apple.quarantine /usr/local/bin/ssh2`, with `sudo` if needed.

### With Go

Needs Go 1.24 or newer. The program goes to `$(go env GOPATH)/bin`, which must be in your `PATH`.

```bash
go install github.com/imdake/ssh2@latest
```

### From source

```bash
git clone https://github.com/imdake/ssh2.git
cd ssh2
make build                          # creates bin/ssh2
sudo make install                   # optional, copies it to /usr/local/bin
```

## Quick start

```bash
ssh2
```

The first start asks before it adds one `Include` line to `~/.ssh/config`. The file is backed up first, and it is the only change ssh2 makes there.

Then press `Tab` to move from the search to the list, and:

| Key | Action |
| --- | --- |
| `i` | import hosts from aliases like `alias web='ssh root@192.0.2.10'` and from your SSH config; the original files stay as they are |
| `a` | add a host |
| `Enter` | connect; if you type a password, ssh2 offers to save it afterwards |
| `d` | find out why a host does not connect |
| `r` | run a script or command on a host or group |
| `t` | choose a theme |
| `?` | show all keys |

The same works without the interface:

```bash
ssh2 add web root@192.0.2.10 -g acme -t prod
ssh2 web
```

### Passwords for plain ssh, scp and rsync

Add one line to `~/.zshrc`. It also completes host names. For bash and fish, see [the guide](docs/guide.md#shell-integration).

```bash
eval "$(ssh2 shell-init zsh)"
```

## Examples

**Find out why a server refuses you**

```console
$ ssh2 doctor erp
Checking erp …
✓ Port is reachable
✗ host key algorithm is outdated: ssh-rsa

Suggested for erp only:
  HostKeyAlgorithms +ssh-rsa
Apply? [Y/n]
```

**Give a whole group the same jump host and user**

```bash
ssh2 group edit acme --user root --jump bastion --note "connect the VPN first"
```

**Install software on every test server of a group**

```bash
ssh2 run -g acme -t test --sudo --with ./packages install.sh
ssh2 run --retry                    # only the hosts that failed
```

**Switch a server from password to key**

```bash
ssh2 setup web --disable-password
```

**Reach a database behind a jump host**

```bash
ssh2 tunnel add pg db 5433:localhost:5432
ssh2 tunnel start pg                # now connect to localhost:5433
```

**Use the same list on another computer**

```bash
ssh2 sync init git@github.com:you/hosts.git    # a private repository
ssh2 sync
```

**Try it without touching your own setup**

```bash
mkdir -p /tmp/try/.ssh
SSH2_HOME=/tmp/try ssh2
```

On macOS, a password you save this way still goes to your normal keychain.

## Commands

| Command | Task |
| --- | --- |
| `ssh2`, `ssh2 <name>` | open the list, connect to a host |
| `add` `edit` `rm` `list` | manage hosts |
| `group` | manage groups and their shared settings |
| `import` | read shell aliases and SSH configs |
| `passwd` | save, change or delete a password |
| `doctor` | explain a failed login |
| `setup` | install your key, turn off password login |
| `run` | scripts and commands on many hosts |
| `tunnel` | port forwards and SOCKS proxies |
| `sync` | share the list between your computers |
| `init` `shell-init` | first setup, shell integration |
| `lang` | English or Chinese |

`ssh2 <command> -h` shows the options. The [guide](docs/guide.md) explains them all.

## How it works

ssh2 does not speak the SSH protocol itself. It writes config files and starts the `ssh` of your system, so your keys, agent and existing settings keep working.

- **Hosts** are in `~/.ssh/ssh2.d/<group>.conf`. This is what one looks like:

  ```sshconfig
  # ssh2:tags prod
  Host web
    HostName 192.0.2.10
    User root
    HostKeyAlias web
  ```

  `HostKeyAlias` is a permanent ID: the saved password and the host key stay with the host when you rename it. You can edit the files by hand.
- **Passwords** are in the macOS Keychain or the Linux Secret Service. `ssh` asks ssh2 for them through its askpass mechanism, so they never appear in files, logs or command arguments.
- **Host keys** are still checked by `ssh`. ssh2 never accepts a changed key on its own.

What this protects, and what it does not, is described in [Security](SECURITY.md).

## FAQ

**What happens if I stop using ssh2?**
Delete the program and keep the files. `ssh web` still works, only the passwords are no longer filled in. The guide shows how to [remove everything](docs/guide.md#uninstall).

**Does it change my `~/.ssh/config`?**
It adds one `Include` line at the top, after asking and making a backup. Hosts you import are copied.

**Does it work with one-time codes?**
Yes. The saved password is filled in, and you type the code yourself.

**Does it need anything on the servers?**
No. Connecting works with any SSH server. `run` and `setup` need a normal Unix shell there.

**Why is a password not filled in?**
Check `ssh -V` on your computer first: it must be 8.5 or newer. For plain `ssh`, `scp` and `rsync`, the [shell integration](docs/guide.md#shell-integration) must be active. If the saved password is wrong, ssh2 tries it once and then asks you. `ssh2 doctor <name>` tells you more.

**Is it related to the `ssh2` libraries for Node.js or PHP?**
No, they only share the name. Those are libraries for programmers, this is a program for the terminal.

## Documentation

- [Guide](docs/guide.md): every command, the settings, and where things are stored
- [Themes and plugins](docs/extending.md)
- [Security](SECURITY.md): what is protected, what is not, and how to report a problem
- [Contributing](CONTRIBUTING.md)
- [Changelog](CHANGELOG.md)
- [Code of conduct](CODE_OF_CONDUCT.md)

## Status

ssh2 is young, and the file formats may still change before 1.0. Automated tests run it against real OpenSSH servers, including password logins, jump hosts, `run`, `setup`, tunnels and sync. It has also been tried by hand with CentOS 6 and Ubuntu 14.04 servers and with one-time codes.

Known limits: tunnels do not start again after a reboot, and Windows is not supported.

Found a bug or missing something? [Open an issue](https://github.com/imdake/ssh2/issues), in English or Chinese. For a failed login, the output of `ssh2 doctor` helps a lot. Remove addresses and user names you do not want to share.

## License

[MIT](LICENSE) © likexin · [likexin.cn](https://likexin.cn)
