# 更新记录

[English](CHANGELOG.md) · 简体中文

格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循[语义化版本](https://semver.org/lang/zh-CN/)。1.0 之前，次版本号变化时文件格式可能会变。

## [未发布]

## [0.1.0] - 2026-12-23

第一个公开版本。

### 新增

- 机器列表，支持分组、标签、备注和搜索，保存为 OpenSSH 配置文件。
- 密码存在 macOS 钥匙串或 Linux 的 Secret Service 里，由 ssh2 自动填写；启用 shell 集成后，`ssh`、`scp`、`sftp`、`rsync` 也会自动填写。
- `import` 导入 shell alias 和已有的 SSH 配置。
- `doctor` 说明登录失败的原因，并可以只给单台机器开启旧算法。
- `run` 在多台机器上执行脚本和命令，支持 sudo、附带文件、日志和重跑。
- `setup` 安装公钥，可以关闭密码登录，出问题时自动恢复。
- `tunnel` 端口转发，断线自动重连。
- `sync` 通过私有 Git 仓库同步。远程改动如果可能运行程序或降低安全性，需要你同意。
- 主题和插件。
- 命令行和界面都有简体中文和英文，用 `lang` 切换，默认跟随系统。

[未发布]: https://github.com/imdake/ssh2/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/imdake/ssh2/releases/tag/v0.1.0
