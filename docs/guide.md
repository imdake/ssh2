# Guide

English · [简体中文](guide.zh-CN.md)

`ssh2 help` lists the commands and `ssh2 <command> -h` their options.

## The interface

`ssh2` opens the list with the cursor in the search. Type part of a name, address or tag and press Enter to connect. Press `Tab` to move to the list, where the letters below work.

| Key | Action |
| --- | --- |
| `/` `Tab` | switch between search and list |
| arrows, `h` `j` `k` `l` | move, collapse or expand a group |
| `Enter` | connect, or toggle a group |
| `a` `e` `x` | add, edit, delete; `e` and `x` work on groups too |
| `i` | import |
| `d` | doctor |
| `r` | run a script or command on a host or group |
| `S` | install your key |
| `T` | tunnels |
| `p` | plugins |
| `R` | check again which hosts are online |
| `t` `b` `s` | theme, border, density |
| `L` | English or Chinese, remembered for next time |
| `?` `q` | help, quit |

A filled dot means that an SSH server answered, a hollow one that it did not. Hosts behind a jump host are not checked, since that would need a login.

## Hosts and groups

```bash
ssh2 add web root@192.0.2.10:2222 -g acme -t prod,nginx
ssh2 add db root@10.0.0.12 -g acme --jump bastion
ssh2 edit web --name web1 --note "call Ann before a restart"
ssh2 rm web1
ssh2 list -g acme -t prod
ssh2 list --json
```

A host belongs to one group and can have many tags. Hosts take the user, port, jump host and note of their group unless they have their own:

```bash
ssh2 group edit acme --user root --jump bastion --note "connect the VPN first"
```

`--jump none` connects a single host directly. `ssh2 group rm acme` keeps the hosts and moves them to "ungrouped"; `--delete-hosts` removes them.

## Import

`ssh2 import` reads aliases from the startup files of zsh and bash, and hosts from `~/.ssh/config`. It shows what it found and lets you choose. To read another file: `ssh2 import ./my-aliases`.

If an alias contains a password for `sshpass`, the password moves to the keychain. ssh2 does not edit the file, so remove the password from it yourself.

## Passwords

```bash
ssh2 passwd web             # login password
ssh2 passwd web --sudo      # only if sudo wants a different one
ssh2 passwd web --delete
```

Scripts can use `--password-stdin`. A saved password is tried once per login. If it is wrong, ssh2 asks you, so it cannot lock the account by repeating it. One-time codes are always typed by hand.

### Shell integration

This makes `ssh`, `scp`, `sftp` and `rsync` fill in saved passwords, and completes host names.

| Shell | File | Line |
| --- | --- | --- |
| zsh | `~/.zshrc` | `eval "$(ssh2 shell-init zsh)"` |
| bash | `~/.bashrc` | `eval "$(ssh2 shell-init bash)"` |
| fish | `~/.config/fish/config.fish` | `ssh2 shell-init fish \| source` |

## Doctor

`ssh2 doctor web` tries one login and explains the result: network, algorithms, host key, password or key. If outdated algorithms are the reason, it offers to enable them for this host. `--fix` applies that without a question.

If the host key has changed, doctor shows the old and the new one. It never accepts a changed key on its own, not even with `--fix`.

## Run

```bash
ssh2 run -g acme -c 'df -h /'
ssh2 run -t test --sudo --with ./packages install.sh --verbose
ssh2 run -n web,db -p 2 check.sh
ssh2 run --retry
```

- Choose hosts with `-g` (group), `-t` (tag) and `-n` (names). Options for ssh2 go before the script, everything after it goes to the script.
- The script and the `--with` files are copied to a temporary folder on the host. The script runs there, and the folder is removed afterwards.
- `--sudo` runs it as root with the sudo password, or the login password if there is none. The script cannot read it.
- Five hosts run at the same time. `-p` changes that.
- Hosts you have never connected to are refused. `--accept-new` trusts their keys; changed keys are still refused.
- If a host has the tag `prod`, you must type the group name to confirm, or the tag if you did not choose a group. The setting `alert_tags` changes the tags, `--yes` skips the question.
- The full output is in `~/.local/state/ssh2/runs/`.

## Setup

`ssh2 setup web` installs your public key and checks it with a new connection. `--key` chooses another key. Servers from before 2014 may not know ed25519 keys; use an RSA key for them.

`--disable-password` also turns off password login for everyone on that server. It works in this order:

1. The key must work.
2. The server gets a timer that restores the old `sshd_config` after 60 seconds.
3. The setting changes, and ssh2 logs in again with the key.
4. Only if that works, the timer is cancelled.

The original file stays on the server as `/etc/ssh/sshd_config.ssh2-backup`. Try it on a server you can also reach in another way first.

## Tunnels

```bash
ssh2 tunnel add pg db 5433:localhost:5432      # local 5433 reaches 5432 there
ssh2 tunnel add web app 8080                   # same port on both sides
ssh2 tunnel add hook app -R 8080:localhost:3000 # the host reaches your port 3000
ssh2 tunnel add proxy app -D 1080              # SOCKS proxy
ssh2 tunnel start pg
ssh2 tunnel list
ssh2 tunnel stop pg
```

A started tunnel keeps running after you close the terminal, and reconnects when the connection drops. It does not start again after a reboot.

## Sync

Sync keeps the host list of several computers equal through a Git repository. **Use a private one**: it contains addresses, users, notes and tunnels. Passwords are never included.

```bash
ssh2 sync init git@github.com:you/hosts.git    # once per computer
ssh2 sync
```

New hosts and ordinary changes arrive without a question. ssh2 shows everything else and asks first, for example:

- options that run programs, such as `ProxyCommand`
- options that weaken security, such as `StrictHostKeyChecking no` or `ForwardAgent yes`
- settings for `Host *` or other patterns
- new or changed tunnels, and files other than host files

Answer yes only if you made these changes yourself. On a new computer, the first sync shows all such settings once. Repositories with links, submodules or a `.gitattributes` file are refused.

If both sides changed the same lines, nothing is merged and you can resolve it with Git in `~/.ssh/ssh2.d`.

## Settings

`~/.config/ssh2/config.toml` is created when you first open the interface:

| Setting | Default | Meaning |
| --- | --- | --- |
| `language` | `""` | `en`, `zh`, or empty for the system language |
| `check_status` | `true` | check which hosts are online at start, at most every 5 minutes |
| `after_session` | `"list"` | `list` goes back to the list, `exit` quits |
| `alert_tags` | `["prod"]` | tags of important hosts |
| `tab_color` | `true` | red iTerm tab while connected to an important host |

The language applies to the commands and the interface:

```bash
ssh2 lang zh                # Chinese
ssh2 lang en                # English
ssh2 lang auto              # follow the system
```

"System" means `LC_ALL`, `LC_MESSAGES` or `LANG`, and on macOS the system settings if these name no language. Messages that come from `ssh`, `git` or the operating system itself are shown as they are.

Colors and layout are in `theme.toml`, see [Themes and plugins](extending.md).

| Variable | Meaning |
| --- | --- |
| `SSH2_LANG` | language, wins over the setting |
| `SSH2_HOME` | use this folder instead of your home folder, for trying things out |
| `SSH2_KEYCHAIN` | macOS: use this keychain file |

## Files

| Path | Content |
| --- | --- |
| `~/.ssh/config` | yours, plus one `Include` line at the top |
| `~/.ssh/ssh2.d/<group>.conf` | hosts, one file per group |
| `~/.ssh/ssh2.d/tunnels.toml` | tunnels |
| `~/.config/ssh2/` | settings, themes, plugins |
| `~/.local/state/ssh2/` | logs, backups, history |
| system keychain, service `ssh2` | passwords |

You can edit the files in `ssh2.d` by hand. ssh2 keeps SSH options and comments it does not know. A file with something it cannot write back safely, such as a `Match` block, becomes read-only for ssh2.

## Uninstall

1. Delete saved passwords: `ssh2 passwd <name> --delete`, or remove the entries named `ssh2` in Keychain Access or your keyring.
2. Remove the `eval` line from your shell's startup file.
3. To keep the hosts, stop here and delete the program: plain `ssh` still knows them. Otherwise remove the `# ssh2` and `Include` lines from `~/.ssh/config`, and delete `~/.ssh/ssh2.d`, `~/.config/ssh2` and `~/.local/state/ssh2`.
