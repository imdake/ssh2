# Themes and plugins

English · [简体中文](extending.zh-CN.md)

Both live in `~/.config/ssh2/`, which is created when you first open the interface.

## Themes

Press `t` to choose a theme with a live preview, `b` for the border and `s` for the density. The choice is saved in `theme.toml`, which you can also edit; changes show up when you save.

```toml
theme   = "nord"      # default, or a file in themes/ without .toml
mode    = "auto"      # auto, dark, light
border  = "rounded"   # line, rounded, none
density = "compact"   # compact, comfortable
columns = ["name", "tags", "address", "last", "status"]

[dark]
accent = "#7aa2f7"    # overrides one color of every theme

[tags]
prod  = "danger"      # a color name, or "#rrggbb"
mysql = "#4db6ac"
```

To make a theme, save a file like this as `~/.config/ssh2/themes/mine.toml`:

```toml
[dark]
text     = "#cdd6f4"
muted    = "#7f849c"   # less important text
accent   = "#89b4fa"   # keys, cursor, focus
border   = "#45475a"
selected = "#313244"   # background of the selected row
danger   = "#f38ba8"
warn     = "#f9e2af"
ok       = "#a6e3a1"

[light]
# the same names, for terminals with a light background
```

Missing colors come from the default theme. The background is always the one of your terminal. The themes that come with ssh2 are in [`themes/`](../themes).

## Plugins

A plugin is a folder in `~/.config/ssh2/plugins/` with a `plugin.toml` and a program in any language. It appears in the menu that `p` opens for the selected host or group. ssh2 runs the program and shows what it prints.

```toml
name = "whois"

[[actions]]
key      = "w"
title    = "查询 IP 归属"
title_en = "Look up the address"      # optional
scope    = "host"                     # host: one host, any: hosts and groups
run      = ["./run.sh"]               # ./ is the plugin folder
```

```sh
#!/bin/sh
whois "$SSH2_ADDR"
```

Make the script executable with `chmod +x run.sh`. One plugin can have several `[[actions]]`.

### What a plugin receives

Environment variables: `SSH2_LANG` (`en` or `zh`) and `SSH2_GROUP`. If one host is selected, also `SSH2_HOST`, `SSH2_ADDR`, `SSH2_PORT`, `SSH2_USER`, `SSH2_JUMP` and `SSH2_TAGS` (comma separated).

JSON on standard input, with every host of the group if a group is selected:

```json
{
  "version": 1,
  "lang": "en",
  "group": "acme",
  "hosts": [
    {
      "name": "acme-web", "addr": "10.0.0.11", "port": 22, "user": "root",
      "jump": "acme-bastion", "tags": ["prod"], "note": "connect the VPN first"
    }
  ]
}
```

New fields may be added to version 1, so ignore the ones you do not know.

### Limits

- Plugins never receive passwords.
- A plugin has no terminal and cannot ask questions. It ends after 10 seconds, and output beyond 256 KB is cut off.
- ssh2 asks before it runs a plugin for the first time, and again whenever a file in its folder has changed. A plugin can do everything you can do, so run only those you trust.

Examples: [`ssh-config`](../plugins/ssh-config) is a small shell script, [`ansible-inventory`](../plugins/ansible-inventory) reads the JSON with Python.
