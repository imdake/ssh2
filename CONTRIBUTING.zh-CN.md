# 参与开发

[English](CONTRIBUTING.md) · 简体中文

欢迎报告问题、提建议、提交 PR，中英文都可以。

较大的改动请先开一个 issue 商量方向，免得白花时间。

## 准备环境

需要 Go 1.24 或更新版本，以及 OpenSSH。

```bash
make build    # 生成 bin/ssh2
make test     # 单元测试，几秒钟
make lint     # gofmt、vet、staticcheck
make e2e      # 真实的 OpenSSH 服务器和客户端，需要 Docker
```

所有测试都不会碰你的 `~/.ssh` 和钥匙串。想试用编译出的程序，又不想动自己的配置：

```bash
mkdir -p /tmp/try/.ssh
SSH2_HOME=/tmp/try bin/ssh2
```

在 macOS 上，这样保存的密码仍会进入登录钥匙串，除非用 `SSH2_KEYCHAIN` 指定另一个钥匙串文件。

## 代码结构

ssh2 自己不实现 SSH 协议，它写 OpenSSH 配置文件，然后启动系统的 `ssh`。

| 包 | 作用 |
| --- | --- |
| `internal/store` | 读写机器配置文件，添加 `Include` 行 |
| `internal/secret` | 系统钥匙串里的密码 |
| `internal/askpass` | 作为单独的进程，回答 `ssh` 的密码提问 |
| `internal/sshx` | 所有启动 `ssh` 的功能：连接、诊断、批量执行、装公钥、隧道 |
| `internal/importer` | 读取 shell alias 和 SSH 配置 |
| `internal/gitsync` | 通过 Git 同步 |
| `internal/cli` | 各个命令 |
| `internal/ui` | 界面、主题和插件 |
| `test/e2e` | 连接真实服务器的测试 |

以下几点必须始终成立：

- 机器配置文件是有效的 OpenSSH 配置。ssh2 无法安全写回的内容，就不去改动。
- 密码不会出现在命令参数、文件或日志里。
- 不会因为一台机器的需要，降低所有机器的安全性；变化的主机指纹绝不自动接受。
- 同步来的任何内容都不可信。

## 提交 PR

- 一个 PR 只做一件事，并为改动加上测试。
- 所有界面文字都要有中文和英文：`i18n.T("中文", "English")`。
- 文档的中英文版本要一起更新，并在两份更新记录（[中文](CHANGELOG.zh-CN.md)、[英文](CHANGELOG.md)）的「未发布」下各加一行。
- 添加依赖前请三思。

提交贡献即表示你同意以 [MIT 许可证](LICENSE)发布你的代码，并遵守[行为准则](CODE_OF_CONDUCT.zh-CN.md)。

## 发布版本

维护者操作：把两份更新记录里「未发布」的内容移到新版本下，然后推送 `v0.1.0` 这样的 tag。发布流程会编译文件，并在 GitHub 上生成草稿，检查后再发布。
