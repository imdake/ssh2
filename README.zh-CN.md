# ssh2

[![CI](https://github.com/imdake/ssh2/actions/workflows/ci.yml/badge.svg)](https://github.com/imdake/ssh2/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

[English](README.md) · 简体中文

给喜欢终端的人用的 SSH 管理器。搜到机器，按回车，就连上了：还在你当前的标签页里，用的还是系统自带的 `ssh`。

![机器列表](docs/images/list.zh.png)

不用部署服务端，不用注册账号，也不收集任何数据。

[功能](#功能) · [安装](#安装) · [快速开始](#快速开始) · [示例](#示例) · [工作原理](#工作原理) · [常见问题](#常见问题) · [文档](#文档)

## 适合谁用

ssh2 为一个人管很多服务器的场景设计，这些服务器往往比较老，或者是别人的。如果你有下面的情况，它会比较顺手：

- 机器记在 shell alias 里，或者堆在很长的 `~/.ssh/config` 里
- 有些服务器只能用密码登录，或者要经过跳板机
- 遇到过 `no matching host key type found` 这类报错
- 经常要在好几台服务器上装同样的环境

如果你需要的是团队共用账号、权限管理、会话审计，或者图形化的文件管理、Windows 支持，它不合适。

## 功能

**连接**

- 按名称、地址、标签搜索。同一分组可以共用用户名、端口、跳板机和备注。
- 看得到哪些机器在线。连着生产机器时，iTerm 标签页会变红。
- 机器保存为标准的 OpenSSH 配置，`ssh`、`scp`、`rsync`、Git 和编辑器都能直接用。

**登录**

- 密码存在系统钥匙串，连接时自动填写，经过跳板机也一样。
- `ssh2 doctor` 告诉你为什么连不上，需要旧算法时只给这一台开启。
- `ssh2 setup` 把服务器从密码登录换成密钥登录。万一密钥失效，服务器会自动恢复原来的设置。

**批量操作**

- `ssh2 run` 在一组机器上跑脚本或命令，支持 sudo、附带文件、日志，失败的可以单独重跑。
- 隧道在后台运行，断线自动重连。
- `ssh2 sync` 通过私有 Git 仓库让几台电脑保持一致，密码不会同步。

![在一个分组上执行脚本](docs/images/run.zh.png)

**定制**

- 五套主题，各有深色和浅色，选择时实时预览。颜色、边框、疏密、显示哪些列都能改。
- 插件就是一个小程序，用什么语言写都行。
- 命令行和界面都有简体中文和英文，默认跟随系统，也可以用 `ssh2 lang zh`、`ssh2 lang en` 指定。

![选择主题](docs/images/themes.zh.png)

## 安装

| 需要 | 用途 |
| --- | --- |
| macOS 或 Linux，装有 OpenSSH | 全部功能 |
| 你的电脑上 OpenSSH 8.5 或更新版本（用 `ssh -V` 查看） | 自动填密码；服务器的版本可以更旧 |
| Linux：`secret-tool` 和一个密码库，如 GNOME Keyring 或 KWallet | 保存密码 |

`secret-tool` 在软件包 `libsecret-tools`（Debian、Ubuntu）或 `libsecret`（Fedora、Arch）里。

### 下载

从 [Releases](https://github.com/imdake/ssh2/releases) 下载对应系统的文件，可以用同一页的 `checksums.txt` 校验。

```bash
# macOS 和 Linux
tar xzf ssh2_*.tar.gz ssh2
sudo install -m 755 ssh2 /usr/local/bin/ssh2

# 或者用软件包
sudo apt install ./ssh2_*.deb       # Debian、Ubuntu
sudo dnf install ./ssh2_*.rpm       # Fedora、RHEL
```

这些文件没有 Apple 签名。如果是用浏览器下载的，macOS 可能拒绝打开，这时运行 `xattr -d com.apple.quarantine /usr/local/bin/ssh2`，没有权限就在前面加 `sudo`。

### 用 Go 安装

需要 Go 1.24 或更新版本。程序会装到 `$(go env GOPATH)/bin`，这个目录要在 `PATH` 里。

```bash
go install github.com/imdake/ssh2@latest
```

### 从源码编译

```bash
git clone https://github.com/imdake/ssh2.git
cd ssh2
make build                          # 生成 bin/ssh2
sudo make install                   # 可选，复制到 /usr/local/bin
```

## 快速开始

```bash
ssh2
```

第一次启动时，它会先征得你同意，再往 `~/.ssh/config` 里加一行 `Include`。加之前会备份，除此之外不会改动这个文件。

然后按 `Tab` 从搜索框进入列表：

| 键 | 作用 |
| --- | --- |
| `i` | 导入机器，来源是 `alias web='ssh root@192.0.2.10'` 这样的 alias 和已有的 SSH 配置，原文件不会改动 |
| `a` | 新增机器 |
| `回车` | 连接；手动输入过的密码，退出后会问你要不要保存 |
| `d` | 诊断为什么连不上 |
| `r` | 在一台或一组机器上执行脚本、命令 |
| `t` | 选择主题 |
| `?` | 查看全部快捷键 |

不打开界面也可以：

```bash
ssh2 add web root@192.0.2.10 -g acme -t prod
ssh2 web
```

### 让 ssh、scp、rsync 也自动填密码

在 `~/.zshrc` 里加一行，同时还会有机器名补全。bash 和 fish 见[使用指南](docs/guide.zh-CN.md#shell-集成)。

```bash
eval "$(ssh2 shell-init zsh)"
```

## 示例

**查一台机器为什么连不上**

```console
$ ssh2 doctor erp
正在诊断 erp …
✓ 端口可以连通
✗ 主机密钥算法太旧：ssh-rsa

建议只给 erp 加上：
  HostKeyAlgorithms +ssh-rsa
应用？ [Y/n]
```

**给整个分组设置跳板机和用户名**

```bash
ssh2 group edit acme --user root --jump bastion --note "先连 VPN"
```

**给一个分组里的所有测试机装环境**

```bash
ssh2 run -g acme -t test --sudo --with ./packages install.sh
ssh2 run --retry                    # 只重跑失败的
```

**把一台机器从密码登录换成密钥登录**

```bash
ssh2 setup web --disable-password
```

**访问跳板机后面的数据库**

```bash
ssh2 tunnel add pg db 5433:localhost:5432
ssh2 tunnel start pg                # 然后连接 localhost:5433
```

**在另一台电脑上用同一份列表**

```bash
ssh2 sync init git@github.com:you/hosts.git    # 请用私有仓库
ssh2 sync
```

**先试用，不动自己的配置**

```bash
mkdir -p /tmp/try/.ssh
SSH2_HOME=/tmp/try ssh2
```

注意：在 macOS 上这样试用时，保存的密码仍会进入你平时用的钥匙串。

## 命令一览

| 命令 | 作用 |
| --- | --- |
| `ssh2`、`ssh2 <名称>` | 打开列表、连接某台机器 |
| `add` `edit` `rm` `list` | 管理机器 |
| `group` | 管理分组和分组共用的设置 |
| `import` | 从 shell alias 和 SSH 配置导入 |
| `passwd` | 保存、更新或删除密码 |
| `doctor` | 诊断为什么连不上 |
| `setup` | 安装公钥，关闭密码登录 |
| `run` | 在多台机器上执行脚本或命令 |
| `tunnel` | 端口转发和 SOCKS 代理 |
| `sync` | 在你的几台电脑之间同步列表 |
| `init` `shell-init` | 首次设置、shell 集成 |
| `lang` | 切换中英文 |

`ssh2 <命令> -h` 查看参数，完整说明见[使用指南](docs/guide.zh-CN.md)。

## 工作原理

ssh2 自己不实现 SSH 协议。它只负责写配置文件、启动系统里的 `ssh`，所以你的密钥、agent 和原有设置都照常有效。

- **机器**保存在 `~/.ssh/ssh2.d/<分组>.conf`，大致是这样：

  ```sshconfig
  # ssh2:tags prod
  Host web
    HostName 192.0.2.10
    User root
    HostKeyAlias web
  ```

  `HostKeyAlias` 是固定的 ID：机器改名后，保存的密码和主机指纹仍然跟着它。这些文件可以手动编辑。
- **密码**保存在 macOS 钥匙串或 Linux 的 Secret Service。`ssh` 通过 askpass 机制向 ssh2 要密码，所以密码不会出现在文件、日志或命令参数里。
- **主机指纹**仍由 `ssh` 检查。指纹变了，ssh2 绝不会自动接受。

哪些受到保护、哪些没有，见[安全说明](SECURITY.zh-CN.md)。

## 常见问题

**以后不用 ssh2 了怎么办？**
删掉程序，留下配置文件就行。`ssh web` 照样能用，只是不再自动填密码。想清理干净，见[卸载](docs/guide.zh-CN.md#卸载)。

**会改我的 `~/.ssh/config` 吗？**
只在最前面加一行 `Include`，加之前会询问并备份。导入机器是复制，不会动原来的内容。

**支持动态码（OTP）吗？**
支持。保存的密码自动填，动态码由你手动输入。

**服务器上要装什么吗？**
不用。任何 SSH 服务器都能连接。`run` 和 `setup` 需要服务器上有普通的 Unix shell。

**为什么没有自动填密码？**
先在自己电脑上运行 `ssh -V`，版本要在 8.5 以上。直接用 `ssh`、`scp`、`rsync` 时，还要启用 [shell 集成](docs/guide.zh-CN.md#shell-集成)。如果保存的密码不对，ssh2 只试一次，然后请你手动输入。`ssh2 doctor <名称>` 能给出更多信息。

**和 Node.js、PHP 的 `ssh2` 库有关系吗？**
没有，只是重名。那些是给程序员用的库，这个是在终端里用的程序。

## 文档

- [使用指南](docs/guide.zh-CN.md)：全部命令、设置和文件位置
- [主题和插件](docs/extending.zh-CN.md)
- [安全说明](SECURITY.zh-CN.md)：保护了什么、没保护什么、如何报告漏洞
- [参与开发](CONTRIBUTING.zh-CN.md)
- [更新记录](CHANGELOG.zh-CN.md)
- [行为准则](CODE_OF_CONDUCT.zh-CN.md)

## 当前状态

ssh2 还很新，1.0 之前文件格式可能会变。自动测试会连接真实的 OpenSSH 服务器，覆盖密码登录、跳板机、批量执行、装公钥、隧道和同步；CentOS 6、Ubuntu 14.04 和动态码登录也手动测试过。

已知的限制：电脑重启后隧道不会自动启动，不支持 Windows。

发现问题或缺少功能，欢迎[提 issue](https://github.com/imdake/ssh2/issues)，中英文都可以。如果是连不上，附上 `ssh2 doctor` 的输出会很有帮助，记得去掉不想公开的地址和用户名。

## 许可证

[MIT](LICENSE) © likexin · [likexin.cn](https://likexin.cn)
