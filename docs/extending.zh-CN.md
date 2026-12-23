# 主题和插件

[English](extending.md) · 简体中文

两者都放在 `~/.config/ssh2/`，这个目录在第一次打开界面时生成。

## 主题

按 `t` 选择主题并实时预览，`b` 切换边框，`s` 切换疏密。选择会保存到 `theme.toml`，也可以直接编辑这个文件，保存后立即生效。

```toml
theme   = "nord"      # default，或 themes/ 里的文件名，不带 .toml
mode    = "auto"      # auto、dark、light
border  = "rounded"   # line、rounded、none
density = "compact"   # compact、comfortable
columns = ["name", "tags", "address", "last", "status"]

[dark]
accent = "#7aa2f7"    # 覆盖所有主题的某个颜色

[tags]
prod  = "danger"      # 颜色名，或 "#rrggbb"
mysql = "#4db6ac"
```

自制主题：把下面这样的文件存为 `~/.config/ssh2/themes/mine.toml`。

```toml
[dark]
text     = "#cdd6f4"
muted    = "#7f849c"   # 次要文字
accent   = "#89b4fa"   # 快捷键、光标、焦点
border   = "#45475a"
selected = "#313244"   # 选中行的背景
danger   = "#f38ba8"
warn     = "#f9e2af"
ok       = "#a6e3a1"

[light]
# 颜色名相同，用于浅色背景的终端
```

没写的颜色使用默认主题的值，背景色始终由终端决定。自带主题在 [`themes/`](../themes)。

## 插件

插件是 `~/.config/ssh2/plugins/` 下的一个文件夹，里面有一个 `plugin.toml` 和一个用任意语言写的程序。选中机器或分组后按 `p`，就能在菜单里看到它。ssh2 运行这个程序，并显示它输出的内容。

```toml
name = "whois"

[[actions]]
key      = "w"
title    = "查询 IP 归属"
title_en = "Look up the address"      # 可选
scope    = "host"                     # host：单台机器，any：机器和分组
run      = ["./run.sh"]               # ./ 表示插件目录
```

```sh
#!/bin/sh
whois "$SSH2_ADDR"
```

记得用 `chmod +x run.sh` 加上执行权限。一个插件可以有多个 `[[actions]]`。

### 插件会收到什么

环境变量：`SSH2_LANG`（`zh` 或 `en`）和 `SSH2_GROUP`。选中单台机器时还有 `SSH2_HOST`、`SSH2_ADDR`、`SSH2_PORT`、`SSH2_USER`、`SSH2_JUMP`、`SSH2_TAGS`（逗号分隔）。

标准输入是 JSON，选中分组时包含组内所有机器：

```json
{
  "version": 1,
  "lang": "zh",
  "group": "acme",
  "hosts": [
    {
      "name": "acme-web", "addr": "10.0.0.11", "port": 22, "user": "root",
      "jump": "acme-bastion", "tags": ["prod"], "note": "先连 VPN"
    }
  ]
}
```

版本 1 以后可能增加字段，请忽略不认识的字段。

### 限制

- 密码不会传给插件。
- 插件没有终端，不能向用户提问。运行超过 10 秒会被终止，超过 256 KB 的输出会被截断。
- 插件第一次运行前会询问你，文件夹里任何文件有改动后会再次询问。插件能做你能做的任何事，只运行你信任的。

示例：[`ssh-config`](../plugins/ssh-config) 是一个小 shell 脚本，[`ansible-inventory`](../plugins/ansible-inventory) 用 Python 读取 JSON。
