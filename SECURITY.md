# Security

English · [简体中文](SECURITY.zh-CN.md)

## Report a problem

Please report security problems [privately on GitHub](https://github.com/imdake/ssh2/security/advisories/new), not in a public issue. English and Chinese are both fine.

Fixes go into the latest release. Older versions are not maintained.

## How passwords are handled

- They are stored only in the macOS Keychain or the Linux Secret Service, never in config files, logs, or the sync repository.
- They move between programs through pipes, never through command arguments, where other users of the computer could see them.
- `ssh` asks ssh2 for a password through its askpass mechanism. ssh2 answers only if the user and host in the question belong to a host in your list. That part of the question is written by `ssh`, not by the server. This is reliable from OpenSSH 8.5 on, so ssh2 does not fill in passwords for older versions.
- A saved password is sent once per login.
- With `run --sudo`, the sudo password goes over the encrypted connection. Your script cannot read it.

## Other protections

- A changed host key is never accepted automatically. New ones are shown for confirmation, unless you use `run --accept-new`.
- Outdated algorithms are enabled only for the host that needs them, and only after you agree.
- Changes from sync are checked before `ssh` reads them. Only options that are known to be harmless pass; all others, tunnels, and settings for patterns such as `Host *` need your approval. Links, submodules and `.gitattributes` are refused.
- Names, tags and notes cannot run commands in shell completion or control the terminal.
- Plugins need your approval, and need it again after any change to their files. Programs outside the plugin folder that a plugin starts are not covered.

## What is not protected

- **Programs that run as you.** They can ask the keychain for passwords, just as ssh2 does. On macOS, ssh2 uses the `security` tool, and every program that can start this tool can read the entries. Where a server allows it, a key with a passphrase is the safer choice.
- **The servers you connect to.** A server learns the password you log in with.
- **The host list.** Addresses, user names and notes are plain text in `~/.ssh/ssh2.d` and in the sync repository. Keep that repository private: whoever can write to it can change where a name leads. ssh then shows an unknown or changed host key, so read that message. There is no message if the name now leads to another server whose key you already accepted.
- **New hosts with `run --accept-new`.** The key of a host seen for the first time is trusted without a question, and the login and sudo passwords go there. Use it only in a network you trust.
- **Output of `run`.** Logs in `~/.local/state/ssh2/runs` contain whatever your scripts print.
