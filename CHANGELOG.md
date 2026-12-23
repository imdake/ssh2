# Changelog

English · [简体中文](CHANGELOG.zh-CN.md)

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org). Before 1.0, a minor version may change file formats.

## [Unreleased]

## [0.1.0] - 2026-12-23

First public version.

### Added

- Host list with groups, tags, notes and search, saved as OpenSSH config files.
- Passwords in the macOS Keychain or the Linux Secret Service, filled in for ssh2 and, with shell integration, for `ssh`, `scp`, `sftp` and `rsync`.
- `import` for shell aliases and existing SSH configs.
- `doctor` explains failed logins and enables outdated algorithms for single hosts.
- `run` for scripts and commands on many hosts, with sudo, extra files, logs and retry.
- `setup` installs a key and can turn off password login, with automatic rollback.
- `tunnel` for port forwards that reconnect.
- `sync` through a private Git repository. Remote changes that could run programs or weaken security need your approval.
- Themes and plugins.
- Commands and interface in English and Chinese. `lang` chooses one, by default they follow the system.

[Unreleased]: https://github.com/imdake/ssh2/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/imdake/ssh2/releases/tag/v0.1.0
