# Contributing

English · [简体中文](CONTRIBUTING.zh-CN.md)

Bug reports, ideas and pull requests are welcome, in English or Chinese.

For a larger change, please open an issue first, so we can agree on the direction before you spend time on it.

## Set up

You need Go 1.24 or newer and OpenSSH.

```bash
make build    # bin/ssh2
make test     # unit tests, a few seconds
make lint     # gofmt, vet, staticcheck
make e2e      # real OpenSSH servers and a client, needs Docker
```

No test touches your `~/.ssh` or keychain. To try a build without touching them either:

```bash
mkdir -p /tmp/try/.ssh
SSH2_HOME=/tmp/try bin/ssh2
```

On macOS, passwords you save this way still go to your login keychain, unless `SSH2_KEYCHAIN` names another keychain file.

## How it is built

ssh2 does not speak the SSH protocol. It writes OpenSSH config files and starts the `ssh` program of the system.

| Package | Task |
| --- | --- |
| `internal/store` | reads and writes the host files, adds the `Include` line |
| `internal/secret` | passwords in the system keychain |
| `internal/askpass` | answers password questions from `ssh`, as a separate process |
| `internal/sshx` | everything that starts `ssh`: connect, doctor, run, setup, tunnels |
| `internal/importer` | reads shell aliases and SSH configs |
| `internal/gitsync` | sync through Git |
| `internal/cli` | the commands |
| `internal/ui` | the interface, themes and plugins |
| `test/e2e` | tests against real servers |

Things that must stay true:

- The host files are valid OpenSSH config. Whatever ssh2 cannot write back safely, it leaves alone.
- Passwords never appear in arguments, files or logs.
- Nothing weakens security for all hosts because one host needs it, and changed host keys are never accepted automatically.
- Anything that arrives through sync is untrusted.

## Pull requests

- Keep one topic per pull request, and add a test for what you change.
- Every text has a Chinese and an English version: `i18n.T("中文", "English")`.
- Update the docs in both languages and add a line under "Unreleased" in both changelogs ([English](CHANGELOG.md), [Chinese](CHANGELOG.zh-CN.md)).
- Think twice before you add a dependency.

By contributing, you agree that your work is published under the [MIT license](LICENSE), and to follow the [code of conduct](CODE_OF_CONDUCT.md).

## Releases

For maintainers: move the "Unreleased" entries in both changelogs to the new version, then push a tag such as `v0.1.0`. The release workflow builds the files and creates a draft on GitHub to check and publish.
