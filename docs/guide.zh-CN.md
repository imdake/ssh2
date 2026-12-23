# 使用指南

[English](guide.md) · 简体中文

`ssh2 help` 列出全部命令，`ssh2 <命令> -h` 查看参数。

## 界面

运行 `ssh2` 打开列表，光标在搜索框里。输入名称、地址或标签的一部分，按回车就能连接。按 `Tab` 进入列表后，下面这些键才生效。

| 键 | 作用 |
| --- | --- |
| `/` `Tab` | 在搜索和列表之间切换 |
| 方向键、`h` `j` `k` `l` | 移动，收起或展开分组 |
| `回车` | 连接，或展开分组 |
| `a` `e` `x` | 新增、编辑、删除，其中 `e` 和 `x` 对分组也有效 |
| `i` | 导入 |
| `d` | 诊断 |
| `r` | 在一台或一组机器上执行脚本、命令 |
| `S` | 安装公钥 |
| `T` | 隧道 |
| `p` | 插件 |
| `R` | 重新检查在线状态 |
| `t` `b` `s` | 主题、边框、疏密 |
| `L` | 切换中英文，下次打开仍然有效 |
| `?` `q` | 帮助、退出 |

实心圆点表示有 SSH 服务应答，空心表示没有。跳板机后面的机器不检查，因为那需要先登录。

## 机器和分组

```bash
ssh2 add web root@192.0.2.10:2222 -g acme -t prod,nginx
ssh2 add db root@10.0.0.12 -g acme --jump bastion
ssh2 edit web --name web1 --note "重启前先打电话"
ssh2 rm web1
ssh2 list -g acme -t prod
ssh2 list --json
```

一台机器属于一个分组，可以有多个标签。机器没有单独设置时，会使用分组的用户名、端口、跳板机和备注：

```bash
ssh2 group edit acme --user root --jump bastion --note "先连 VPN"
```

`--jump none` 让某一台不走跳板。`ssh2 group rm acme` 会保留机器，把它们移到「未分组」；加 `--delete-hosts` 才会连机器一起删除。

## 导入

`ssh2 import` 读取 zsh、bash 启动文件里的 alias 和 `~/.ssh/config` 里的机器，列出来让你选择。也可以指定文件：`ssh2 import ./my-aliases`。

如果 alias 里用 `sshpass` 写了明文密码，密码会存进钥匙串。ssh2 不会改你的文件，请自己删掉里面的明文密码。

## 密码

```bash
ssh2 passwd web             # 登录密码
ssh2 passwd web --sudo      # sudo 密码与登录密码不同时才需要
ssh2 passwd web --delete
```

脚本里可以用 `--password-stdin`。保存的密码每次登录只试一次，不对就请你手动输入，不会因为反复重试锁住账号。动态码始终手动输入。

### Shell 集成

让 `ssh`、`scp`、`sftp`、`rsync` 自动填写已保存的密码，并补全机器名。

| Shell | 文件 | 加入这一行 |
| --- | --- | --- |
| zsh | `~/.zshrc` | `eval "$(ssh2 shell-init zsh)"` |
| bash | `~/.bashrc` | `eval "$(ssh2 shell-init bash)"` |
| fish | `~/.config/fish/config.fish` | `ssh2 shell-init fish \| source` |

## 诊断

`ssh2 doctor web` 会尝试登录一次，并说明是网络、算法、主机指纹、密码还是密钥的问题。如果原因是算法太旧，它会提议只给这台机器开启旧算法；加 `--fix` 则不询问直接应用。

如果主机指纹变了，它会显示新旧指纹，但绝不会自动接受，加了 `--fix` 也不会。

## 批量执行

```bash
ssh2 run -g acme -c 'df -h /'
ssh2 run -t test --sudo --with ./packages install.sh --verbose
ssh2 run -n web,db -p 2 check.sh
ssh2 run --retry
```

- 用 `-g`（分组）、`-t`（标签）、`-n`（名称）选择机器。ssh2 的参数写在脚本前面，脚本后面的内容都传给脚本。
- 脚本和 `--with` 指定的文件会上传到远程的临时目录，在那里运行，结束后删除。
- `--sudo` 以 root 执行，使用 sudo 密码；没有单独保存时用登录密码。脚本读不到这个密码。
- 默认同时执行 5 台，用 `-p` 修改。
- 从没连接过的机器会被拒绝。`--accept-new` 可以信任它们的指纹，但指纹变化的仍会拒绝。
- 目标里有带 `prod` 标签的机器时，需要输入分组名确认，没有指定分组时输入标签。标签可以用 `alert_tags` 设置，`--yes` 跳过确认。
- 完整输出在 `~/.local/state/ssh2/runs/`。

## 安装公钥

`ssh2 setup web` 安装公钥，并新开一个连接验证。`--key` 可以指定密钥。2014 年以前的系统可能不支持 ed25519，请用 RSA 密钥。

加上 `--disable-password` 会关闭这台服务器的密码登录，对所有人生效。步骤是：

1. 先确认密钥可用。
2. 在服务器上启动定时器，60 秒后恢复原来的 `sshd_config`。
3. 修改设置，再用密钥重新登录一次。
4. 登录成功才取消定时器。

原文件会保留在服务器上：`/etc/ssh/sshd_config.ssh2-backup`。建议先在一台有其他登录途径的机器上试。

## 隧道

```bash
ssh2 tunnel add pg db 5433:localhost:5432      # 本机 5433 访问远端的 5432
ssh2 tunnel add web app 8080                   # 两边端口相同
ssh2 tunnel add hook app -R 8080:localhost:3000 # 远端访问本机的 3000
ssh2 tunnel add proxy app -D 1080              # SOCKS 代理
ssh2 tunnel start pg
ssh2 tunnel list
ssh2 tunnel stop pg
```

隧道启动后，关掉终端也会继续运行，断线会自动重连。电脑重启后需要重新启动。

## 同步

通过 Git 仓库让几台电脑的机器列表保持一致。**请使用私有仓库**，里面有地址、用户名、备注和隧道，但不会有密码。

```bash
ssh2 sync init git@github.com:you/hosts.git    # 每台电脑执行一次
ssh2 sync
```

新增机器和普通修改会直接同步。其他内容 ssh2 都会先列出来问你，例如：

- 能运行程序的配置，如 `ProxyCommand`
- 降低安全性的配置，如 `StrictHostKeyChecking no`、`ForwardAgent yes`
- 对 `Host *` 或其他通配生效的配置
- 新增或改过的隧道，以及机器配置以外的文件

确定是你自己改的才回答 y。新电脑第一次同步时，会把这类配置一次列全。含有符号链接、子模块或 `.gitattributes` 的仓库会被拒绝。

两边改了同一处时不会合并，你可以在 `~/.ssh/ssh2.d` 里用 Git 处理。

## 设置

`~/.config/ssh2/config.toml` 在第一次打开界面时生成：

| 设置 | 默认值 | 含义 |
| --- | --- | --- |
| `language` | `""` | `zh`、`en`，留空跟随系统 |
| `check_status` | `true` | 启动时检查在线状态，5 分钟内不重复 |
| `after_session` | `"list"` | 退出会话后：`list` 回到列表，`exit` 直接退出 |
| `alert_tags` | `["prod"]` | 重要机器的标签 |
| `tab_color` | `true` | 连接重要机器时 iTerm 标签页变红 |

语言设置对命令行和界面都有效：

```bash
ssh2 lang zh                # 简体中文
ssh2 lang en                # 英文
ssh2 lang auto              # 跟随系统
```

「跟随系统」指环境变量 `LC_ALL`、`LC_MESSAGES`、`LANG`；如果它们没有指定语言，macOS 上会看系统设置。`ssh`、`git` 和操作系统自己给出的提示会原样显示。

颜色和布局在 `theme.toml`，见[主题和插件](extending.zh-CN.md)。

| 环境变量 | 含义 |
| --- | --- |
| `SSH2_LANG` | 界面语言，优先于设置文件 |
| `SSH2_HOME` | 用这个目录代替用户主目录，适合试用 |
| `SSH2_KEYCHAIN` | macOS：使用指定的钥匙串文件 |

## 文件位置

| 路径 | 内容 |
| --- | --- |
| `~/.ssh/config` | 你自己的配置，最前面多一行 `Include` |
| `~/.ssh/ssh2.d/<分组>.conf` | 机器，每个分组一个文件 |
| `~/.ssh/ssh2.d/tunnels.toml` | 隧道 |
| `~/.config/ssh2/` | 设置、主题、插件 |
| `~/.local/state/ssh2/` | 日志、备份、连接历史 |
| 系统钥匙串，服务名 `ssh2` | 密码 |

`ssh2.d` 里的文件可以手动编辑，ssh2 会保留它不认识的 SSH 选项和注释。如果文件里有它无法安全写回的内容，比如 `Match`，ssh2 就只读取、不修改这个文件。

## 卸载

1. 删除保存的密码：运行 `ssh2 passwd <名称> --delete`，或在「钥匙串访问」等密码库里删除名为 `ssh2` 的条目。
2. 删掉 shell 启动文件里的 `eval` 那一行。
3. 想保留机器列表，到这里删掉程序就行，普通的 `ssh` 仍然认识这些机器。想全部清除，再删掉 `~/.ssh/config` 里的 `# ssh2` 和 `Include` 两行，以及 `~/.ssh/ssh2.d`、`~/.config/ssh2`、`~/.local/state/ssh2`。
