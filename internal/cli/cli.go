// Package cli implements the ssh2 commands.
package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/imdake/ssh2/internal/askpass"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/settings"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

// EnvTUI is set when the terminal interface runs a command in the foreground.
const EnvTUI = "SSH2_FROM_TUI"

// App holds what the commands share. TUI is a field, so that cli does not import
// the ui package, which itself runs commands.
type App struct {
	Client   *sshx.Client
	Settings settings.Settings
	Assets   fs.FS
	Version  string
	TUI      func(*App) error
	in       *bufio.Reader
}

// exitError ends the program with a code and prints nothing.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit %d", int(e)) }

var t = i18n.T

// command is one subcommand with its help text in both languages.
type command struct {
	name           string
	argsZh, argsEn string
	zh, en         string
	run            func(*App, []string) error
}

var commands []command

// The table is filled here because help refers to it. Command names are reserved,
// or a host with such a name could not be opened with "ssh2 <name>".
func init() {
	commands = []command{
		{"connect", "<名称> [-- 命令]", "<name> [-- cmd]", "连接机器，等同于 ssh2 <名称>", "Open a session, same as ssh2 <name>", (*App).connect},
		{"add", "<名称> <用户@主机:端口>", "<name> <user@host:port>", "新增机器", "Add a host", (*App).add},
		{"edit", "<名称>", "<name>", "修改机器", "Change a host", (*App).edit},
		{"rm", "<名称>...", "<name>...", "删除机器和保存的密码", "Delete hosts and their passwords", (*App).rm},
		{"list", "[-g 分组] [-t 标签]", "[-g group] [-t tag]", "列出机器", "List hosts", (*App).list},
		{"passwd", "<名称>", "<name>", "保存或更新密码", "Save or update a password", (*App).passwd},
		{"group", "list|edit|rename|rm", "list|edit|rename|rm", "管理分组", "Manage groups", (*App).group},
		{"import", "[-g 分组]", "[-g group]", "从 shell alias 和 ~/.ssh/config 导入", "Import shell aliases and ~/.ssh/config", (*App).importHosts},
		{"doctor", "<名称>", "<name>", "诊断为什么连不上", "Explain why a host cannot be reached", (*App).doctor},
		{"setup", "<名称>...", "<name>...", "安装公钥，可选关闭密码登录", "Install your key, optionally disable passwords", (*App).setup},
		{"run", "-g 分组 脚本.sh", "-g group script.sh", "在多台机器上执行脚本或命令", "Run a script or command on many hosts", (*App).run},
		{"tunnel", "list|add|start|stop|rm", "list|add|start|stop|rm", "管理端口转发", "Manage port forwards", (*App).tunnel},
		{"sync", "[init <仓库>]", "[init <repo>]", "通过私有 Git 仓库同步机器列表", "Sync the host list through a private git repository", (*App).sync},
		{"init", "", "", "首次设置：在 ~/.ssh/config 加一行引用", "First setup: add one line to ~/.ssh/config", (*App).initialize},
		{"shell-init", "zsh|bash|fish", "zsh|bash|fish", "输出 shell 集成，让 ssh、scp、rsync 自动填密码", "Print shell integration for ssh, scp and rsync", (*App).shellInit},
		{"lang", "[zh|en|auto]", "[zh|en|auto]", "查看或切换界面语言", "Show or change the language", (*App).lang},
		{"version", "", "", "显示版本", "Show the version", (*App).version},
		{"help", "", "", "显示帮助", "Show help", (*App).help},
	}
	for _, c := range commands {
		store.Reserved = append(store.Reserved, c.name)
	}
}

// Main returns the exit code.
func (a *App) Main(args []string) int {
	a.in = bufio.NewReader(os.Stdin)
	err := a.dispatch(args)
	if os.Getenv(EnvTUI) != "" && len(args) > 0 && args[0] != "connect" {
		defer func() { _, _ = a.readLine(t("\n按 Enter 返回列表", "\nPress Enter to go back")) }()
	}
	var code exitError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &code):
		return int(code)
	case errors.Is(err, store.ErrNotInstalled):
		fmt.Fprintln(os.Stderr, err)
	default:
		fmt.Fprintln(os.Stderr, "ssh2:", err)
	}
	return 1
}

// dispatch runs a subcommand. Any other word is taken as a host to connect to.
func (a *App) dispatch(args []string) error {
	if len(args) == 0 {
		if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
			return a.help(nil)
		}
		return a.TUI(a)
	}
	switch args[0] {
	case "__tunnel":
		if len(args) == 2 {
			return a.Client.SuperviseTunnel(args[1])
		}
	case "-h", "--help":
		return a.help(nil)
	case "-v", "--version":
		return a.version(nil)
	case "ls":
		args[0] = "list"
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(a, args[1:])
		}
	}
	if strings.HasPrefix(args[0], "-") {
		return errors.New(t("不认识的参数：", "Unknown option: ") + args[0])
	}
	return a.connect(args)
}

func (a *App) help([]string) error {
	fmt.Println(t("ssh2 — 终端 SSH 管理器", "ssh2 — SSH manager for the terminal"))
	fmt.Println()
	fmt.Println("  " + pad("ssh2", 40) + t("打开界面", "Open the interface"))
	fmt.Println("  " + pad(t("ssh2 <名称>", "ssh2 <name>"), 40) + t("直接连接", "Connect"))
	for _, c := range commands[1:] {
		fmt.Println("  " + pad(strings.TrimSpace("ssh2 "+c.name+" "+t(c.argsZh, c.argsEn)), 40) + t(c.zh, c.en))
	}
	fmt.Println()
	fmt.Println(t("查看某个命令的参数：ssh2 <命令> -h", "Options of a command: ssh2 <command> -h"))
	return nil
}

func (a *App) version([]string) error { fmt.Println("ssh2", a.Version); return nil }

// lang shows or saves the language of the commands and the interface.
func (a *App) lang(args []string) error {
	fs := newFlags("lang", "[zh|en|auto]")
	rest, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	names := map[string]string{"zh": "简体中文", "en": "English", "auto": t("跟随系统", "same as the system")}
	if len(rest) == 0 {
		fmt.Println(t("当前语言：简体中文", "Language: English"))
		fmt.Println(t("切换：ssh2 lang zh|en|auto，auto 表示跟随系统", "Change it: ssh2 lang zh|en|auto, auto follows the system"))
		return nil
	}
	if len(rest) != 1 || names[rest[0]] == "" {
		fs.Usage()
		return exitError(2)
	}
	choice := rest[0]
	if choice == "auto" {
		choice = ""
	}
	p := a.Client.Store.Paths
	if err := settings.Prepare(p, a.Assets); err != nil {
		return err
	}
	if err := settings.SetLanguage(p, choice); err != nil {
		return err
	}
	i18n.Chinese = i18n.Detect(choice)
	names["auto"] = t("跟随系统", "same as the system")
	fmt.Println(t("语言已保存：", "Language saved: ") + names[rest[0]])
	if os.Getenv("SSH2_LANG") != "" {
		fmt.Println(t("注意：设置了环境变量 SSH2_LANG，它优先于这个设置", "Note: the variable SSH2_LANG is set and wins over this setting"))
	}
	return nil
}

// flags parses options placed before or after the names. With stopAtFirst the
// first name ends the options, so a script keeps its own.
func flags(fs *flag.FlagSet, args []string, stopAtFirst bool) ([]string, error) {
	// The flag package writes English only, so its output is replaced.
	usage := fs.Usage
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	defer func() { fs.Usage = usage }()
	var names []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				usage()
				return nil, err
			}
			fmt.Fprintln(os.Stderr, "ssh2:", flagError(err))
			usage()
			return nil, exitError(2)
		}
		args = fs.Args()
		if len(args) == 0 {
			return names, nil
		}
		if stopAtFirst {
			return append(names, args...), nil
		}
		names = append(names, args[0])
		args = args[1:]
	}
}

// newFlags prepares the options of a subcommand and its usage line.
func newFlags(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, t("用法：", "Usage: ")+"ssh2 "+name+" "+usage)
		fs.VisitAll(func(f *flag.Flag) {
			kind, text := flag.UnquoteUsage(f)
			switch kind {
			case "string":
				kind = t("文字", "text")
			case "int":
				kind = t("数字", "number")
			case "value":
				kind = t("值", "value")
			}
			if f.DefValue != "" && f.DefValue != "false" {
				text += t("（默认 ", " (default ") + f.DefValue + t("）", ")")
			}
			fmt.Fprintln(os.Stderr, "  "+pad(strings.TrimSpace("-"+f.Name+" "+kind), 20)+text)
		})
	}
	return fs
}

var (
	unknownFlag = regexp.MustCompile(`^flag provided but not defined: (.*)$`)
	missingFlag = regexp.MustCompile(`^flag needs an argument: (.*)$`)
	badSyntax   = regexp.MustCompile(`^bad flag syntax: (.*)$`)
	badValue    = regexp.MustCompile(`(?s)^invalid (?:boolean )?value (".*") for (?:flag )?(-\S+): `)
)

// flagError rewords an error of the flag package, which has no error types.
func flagError(err error) string {
	s := err.Error()
	if m := unknownFlag.FindStringSubmatch(s); m != nil {
		return t("不认识的参数：", "Unknown option: ") + m[1]
	}
	if m := missingFlag.FindStringSubmatch(s); m != nil {
		return t("参数后面缺少内容：", "Option needs a value: ") + m[1]
	}
	if m := badSyntax.FindStringSubmatch(s); m != nil {
		return t("参数写法不对：", "Bad option: ") + m[1]
	}
	if m := badValue.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf(t("参数 %s 的值不对：%s", "Bad value for %s: %s"), m[2], m[1])
	}
	return s
}

// listFlag collects comma separated values from repeated options.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(s string) error {
	*l = append(*l, store.SplitTags(s)...)
	return nil
}

// pathFlag is repeatable too, but keeps commas and spaces, which paths may have.
type pathFlag []string

func (l *pathFlag) String() string     { return strings.Join(*l, " ") }
func (l *pathFlag) Set(s string) error { *l = append(*l, s); return nil }

// pad fills up to a column by display width: Chinese characters take two cells.
func pad(s string, w int) string { return s + strings.Repeat(" ", max(1, w-ansi.StringWidth(s))) }

func isTTY() bool { return term.IsTerminal(os.Stdin.Fd()) }

// readLine asks a question. Without a terminal it fails instead of guessing.
func (a *App) readLine(q string) (string, error) {
	if !isTTY() {
		return "", errors.New(t("需要在终端里确认，或加 --yes", "Confirmation needs a terminal, or use --yes"))
	}
	fmt.Print(q)
	s, err := a.in.ReadString('\n')
	if err == io.EOF {
		fmt.Println()
	}
	return strings.TrimSpace(s), err
}

// confirm asks a yes or no question. def is the answer for Enter.
func (a *App) confirm(q string, def bool) (bool, error) {
	hint := " [y/N] "
	if def {
		hint = " [Y/n] "
	}
	s, err := a.readLine(q + hint)
	if err != nil {
		return false, err
	}
	if s == "" {
		return def, nil
	}
	return strings.HasPrefix(strings.ToLower(s), "y"), nil
}

// readPassword reads without echo, or from a pipe with --password-stdin.
func (a *App) readPassword(label string, fromStdin bool) (string, error) {
	if fromStdin {
		s, err := a.in.ReadString('\n')
		if err == io.EOF {
			err = nil
		}
		return strings.TrimRight(s, "\r\n"), err
	}
	if !isTTY() {
		return "", errors.New(t("请在终端里运行，或用 --password-stdin", "Run it in a terminal or use --password-stdin"))
	}
	fmt.Print(label)
	return askpass.ReadHidden(os.Stdin)
}

// host accepts only an exact name, for commands that change something.
func (a *App) host(name string) (*store.DB, *store.Host, error) {
	db, err := a.Client.Store.Load()
	if err != nil {
		return nil, nil, err
	}
	h := db.Host(name)
	if h == nil {
		return db, nil, errors.New(t("没有这台机器：", "No such host: ") + name)
	}
	return db, h, nil
}

// initialize adds the Include line after the user agrees.
func (a *App) initialize(args []string) error {
	fs := newFlags("init", "[--yes]")
	yes := fs.Bool("yes", false, t("不询问", "do not ask"))
	if _, err := flags(fs, args, false); err != nil {
		return err
	}
	s := a.Client.Store
	if s.Installed() {
		fmt.Println(t("已经设置好了", "Already set up"))
		return s.Install()
	}
	fmt.Println(t("将在 ", "This line goes to the top of ") + s.Paths.MainConfig() + t(" 的最前面加入一行，原文件会先备份：", ". The file is backed up first:"))
	fmt.Println("\n  " + s.IncludeLine() + "\n")
	if !*yes {
		ok, err := a.confirm(t("继续？", "Continue?"), true)
		if err != nil || !ok {
			return err
		}
	}
	if err := s.Install(); err != nil {
		return err
	}
	fmt.Println(t("完成。运行 ssh2 打开界面，或 ssh2 import 导入现有机器", "Done. Run ssh2, or ssh2 import to bring in your hosts"))
	if !sshx.AutofillSupported() {
		fmt.Println(t("注意：自动填密码需要 OpenSSH 8.5 或更新版本", "Note: password autofill needs OpenSSH 8.5 or newer"))
	}
	return nil
}

// find accepts an exact name, or a search that matches a single host.
func (a *App) find(query string) (*store.DB, *store.Host, error) {
	db, err := a.Client.Store.Load()
	if err != nil {
		return nil, nil, err
	}
	if h := db.Host(query); h != nil {
		return db, h, nil
	}
	var hits []*store.Host
	for _, h := range db.Hosts {
		if h.Matches(query) {
			hits = append(hits, h)
		}
	}
	if len(hits) == 1 {
		return db, hits[0], nil
	}
	if len(hits) == 0 {
		return nil, nil, errors.New(t("没有这台机器或命令：", "No such host or command: ") + query)
	}
	fmt.Fprintf(os.Stderr, t("%d 台机器匹配 %q：\n", "%d hosts match %q:\n"), len(hits), query)
	for _, h := range hits {
		fmt.Fprintln(os.Stderr, "  "+pad(h.Name, 24)+h.Addr)
	}
	return nil, nil, exitError(1)
}

// alert tells whether a host has one of the tags for important hosts.
func (a *App) alert(h *store.Host) bool {
	return slices.ContainsFunc(a.Settings.AlertTags, func(tag string) bool { return slices.Contains(h.Tags, tag) })
}

// tabColor marks the iTerm tab red while an important host is open.
func (a *App) tabColor(on bool) {
	if !a.Settings.TabColor || os.Getenv("TERM_PROGRAM") != "iTerm.app" || !term.IsTerminal(os.Stdout.Fd()) {
		return
	}
	if on {
		fmt.Print("\x1b]6;1;bg;red;brightness;200\a\x1b]6;1;bg;green;brightness;50\a\x1b]6;1;bg;blue;brightness;60\a")
	} else {
		fmt.Print("\x1b]6;1;bg;*;default\a")
	}
}

// connect opens a session, or runs a command when one is given. Afterwards it
// offers to save passwords that were typed and worked.
func (a *App) connect(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		return errors.New(t("用法：ssh2 connect <名称> [-- 命令]", "Usage: ssh2 connect <name> [-- command]"))
	}
	db, h, err := a.find(args[0])
	if err != nil {
		return err
	}
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	isSession := len(rest) == 0
	if isSession && isTTY() {
		path := []string{}
		for _, hop := range db.Hops(h) {
			path = append(path, hop.Name)
		}
		fmt.Println("→ " + strings.Join(append(path, h.Name), " → ") + "  " + strings.Join(h.Tags, " "))
		if n := db.Note(h); n != "" {
			fmt.Println("  " + n)
		}
	}
	if a.alert(h) && isSession {
		a.tabColor(true)
		defer a.tabColor(false)
	}
	code, typed, err := a.Client.Connect(h.Name, rest)
	if err != nil {
		return err
	}
	for _, hop := range typed {
		keep := false
		if isTTY() {
			keep, _ = a.confirm(fmt.Sprintf(t("把 %s 的密码存进系统钥匙串？", "Save the password of %s in the keychain?"), hop.Name), true)
		}
		if err := a.Client.KeepTyped(hop, keep); err != nil {
			fmt.Fprintln(os.Stderr, "ssh2:", err)
		}
	}
	if code == 255 && isSession {
		fmt.Fprintln(os.Stderr, t("连接失败或已断开。诊断：ssh2 doctor ", "Connection failed or dropped. Diagnose: ssh2 doctor ")+h.Name)
		if os.Getenv(EnvTUI) != "" {
			_, _ = a.readLine(t("按 Enter 返回列表", "Press Enter to go back"))
		}
	}
	if code != 0 {
		return exitError(code)
	}
	return nil
}

// selectHosts returns the named hosts, or those in a group and with all tags.
func (a *App) selectHosts(names []string, group string, tags []string) ([]*store.Host, *store.DB, error) {
	db, err := a.Client.Store.Load()
	if err != nil {
		return nil, nil, err
	}
	if group != "" && !db.HasGroup(group) {
		return nil, nil, errors.New(t("没有这个分组：", "No such group: ") + group)
	}
	var hosts []*store.Host
	for _, n := range names {
		h := db.Host(n)
		if h == nil {
			return nil, nil, errors.New(t("没有这台机器：", "No such host: ") + n)
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	if len(names) == 0 && (group != "" || len(tags) > 0) {
		for _, h := range db.Hosts {
			if (group == "" || h.Group == group) && h.HasTags(tags) {
				hosts = append(hosts, h)
			}
		}
	}
	return hosts, db, nil
}

// list prints hosts by group. --names and --json are for scripts and completion.
func (a *App) list(args []string) error {
	fs := newFlags("list", t("[-g 分组] [-t 标签] [关键词]", "[-g group] [-t tag] [text]"))
	group := fs.String("g", "", t("分组", "group"))
	var tags listFlag
	fs.Var(&tags, "t", t("标签，可多次使用", "tag, repeatable"))
	names := fs.Bool("names", false, t("只输出名称", "names only"))
	asJSON := fs.Bool("json", false, t("输出 JSON", "JSON output"))
	query, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	db, err := a.Client.Store.Load()
	if err != nil {
		return err
	}
	type item struct {
		Name  string   `json:"name"`
		Group string   `json:"group"`
		User  string   `json:"user"`
		Addr  string   `json:"addr"`
		Port  int      `json:"port"`
		Jump  string   `json:"jump"`
		Auth  string   `json:"auth"`
		Tags  []string `json:"tags"`
		Note  string   `json:"note"`
	}
	items := []item{}
	for _, h := range db.Hosts {
		if (*group == "" || h.Group == *group) && h.HasTags(tags) && h.Matches(strings.Join(query, " ")) {
			items = append(items, item{h.Name, h.Group, db.User(h), h.Addr, db.Port(h), db.Jump(h), h.Auth, append([]string{}, h.Tags...), db.Note(h)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if (items[i].Group == "") != (items[j].Group == "") {
			return items[j].Group == ""
		}
		return items[i].Group < items[j].Group
	})
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(items)
	}
	width := 12
	for _, i := range items {
		width = max(width, ansi.StringWidth(i.Name)+2)
	}
	last := "\x00"
	for _, i := range items {
		if *names {
			fmt.Println(i.Name)
			continue
		}
		if i.Group != last {
			if last != "\x00" {
				fmt.Println()
			}
			last = i.Group
			fmt.Println(groupLabel(i.Group))
		}
		port := i.Port
		if port == 22 {
			port = 0 // not worth showing
		}
		addr := store.FormatAddr(i.User, i.Addr, port)
		fmt.Println(strings.TrimRight("  "+pad(i.Name, width)+pad(addr, 30)+strings.Join(i.Tags, " "), " "))
	}
	if len(items) == 0 && !*names {
		fmt.Println(t("没有机器。用 ssh2 add 新增，或 ssh2 import 导入", "No hosts. Use ssh2 add or ssh2 import"))
	}
	return nil
}

func groupLabel(g string) string {
	if g == store.Ungrouped {
		return t("未分组", "Ungrouped")
	}
	return store.Clean(g)
}

// hostFlags are the options that add and edit have in common.
type hostFlags struct {
	fs                           *flag.FlagSet
	group, jump, note, auth, key *string
	tags                         *string
	passwordStdin                *bool
}

func newHostFlags(fs *flag.FlagSet) *hostFlags {
	return &hostFlags{
		fs:            fs,
		group:         fs.String("g", "", t("分组", "group")),
		tags:          fs.String("t", "", t("标签，用逗号隔开", "tags, comma separated")),
		jump:          fs.String("jump", "", t("跳板机名称，none 表示不用跳板", "jump host, none for a direct connection")),
		note:          fs.String("note", "", t("备注", "note")),
		auth:          fs.String("auth", "", t("登录方式：key 或 password", "login: key or password")),
		key:           fs.String("key", "", t("密钥文件", "key file")),
		passwordStdin: fs.Bool("password-stdin", false, t("从标准输入读取密码", "read the password from stdin")),
	}
}

// apply copies the options that were really given.
func (f *hostFlags) apply(h *store.Host) error {
	var err error
	f.fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "g":
			h.Group = *f.group
		case "t":
			h.Tags = store.SplitTags(*f.tags)
		case "jump":
			h.Jump = *f.jump
		case "note":
			h.Note = *f.note
		case "key":
			h.Key, h.Auth = sshx.KeyPath(*f.key), store.AuthKey
		case "password-stdin":
			h.Auth = store.AuthPassword
		}
	})
	if *f.auth != "" {
		if *f.auth != store.AuthKey && *f.auth != store.AuthPassword {
			err = errors.New(t("--auth 只能是 key 或 password", "--auth must be key or password"))
		}
		h.Auth = *f.auth
	}
	return err
}

func (a *App) add(args []string) error {
	fs := newFlags("add", t("<名称> <用户@主机:端口> [-g 分组] [-t 标签]", "<name> <user@host:port> [-g group] [-t tags]"))
	hf := newHostFlags(fs)
	rest, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		fs.Usage()
		return exitError(2)
	}
	h := &store.Host{Name: rest[0], Auth: store.AuthKey}
	if h.User, h.Addr, h.Port, err = store.ParseAddr(rest[1]); err != nil {
		return err
	}
	if err := hf.apply(h); err != nil {
		return err
	}
	if !a.Client.Store.Installed() {
		return store.ErrNotInstalled
	}
	password := ""
	if h.Auth == store.AuthPassword {
		if password, err = a.readPassword(t("密码（留空则首次连接时再输入）：", "Password (empty: type it when connecting): "), *hf.passwordStdin); err != nil {
			return err
		}
	}
	if err := a.Client.Store.Update(func(db *store.DB) error { return db.Add(h) }); err != nil {
		return err
	}
	if password != "" {
		if err := a.Client.Secrets.Set(h.ID, password); err != nil {
			return err
		}
	}
	fmt.Println(t("已新增 ", "Added ") + h.Name)
	return nil
}

// edit changes only what was given. The host keeps its ID, and with it the
// password and the known host key.
func (a *App) edit(args []string) error {
	fs := newFlags("edit", t("<名称> [参数]", "<name> [options]"))
	hf := newHostFlags(fs)
	addr := fs.String("addr", "", t("新地址：用户@主机:端口", "new address: user@host:port"))
	name := fs.String("name", "", t("新名称", "new name"))
	rest, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	if len(rest) != 1 || fs.NFlag() == 0 {
		fs.Usage()
		return exitError(2)
	}
	_, cur, err := a.host(rest[0])
	if err != nil {
		return err
	}
	if *hf.passwordStdin {
		pw, err := a.readPassword("", true)
		if err != nil {
			return err
		}
		if err := a.Client.Secrets.Set(cur.ID, pw); err != nil {
			return err
		}
	}
	err = a.Client.Store.Update(func(db *store.DB) error {
		h := db.HostByID(cur.ID)
		if h == nil {
			return errors.New(t("没有这台机器：", "No such host: ") + cur.Name)
		}
		if *addr != "" {
			u, host, port, err := store.ParseAddr(*addr)
			if err != nil {
				return err
			}
			h.User, h.Addr, h.Port = u, host, port
		}
		if err := hf.apply(h); err != nil {
			return err
		}
		db.EnsureGroup(h.Group)
		if *name != "" {
			return db.Rename(h, *name)
		}
		return nil
	})
	if err == nil {
		fmt.Println(t("已更新", "Updated"))
	}
	return err
}

func (a *App) rm(args []string) error {
	fs := newFlags("rm", t("<名称>...", "<name>..."))
	yes := fs.Bool("yes", false, t("不询问", "do not ask"))
	names, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		fs.Usage()
		return exitError(2)
	}
	hosts, db, err := a.selectHosts(names, "", nil)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		fmt.Println("  " + pad(h.Name, 24) + h.Addr)
		if by := db.UsedAsJump(h.Name); len(by) > 0 {
			fmt.Println("    " + t("正被用作跳板：", "used as a jump host by: ") + strings.Join(by, ", "))
		}
	}
	if !*yes {
		ok, err := a.confirm(t("删除这些机器和保存的密码？", "Delete these hosts and their passwords?"), false)
		if err != nil || !ok {
			return err
		}
	}
	return a.removeHosts(hosts)
}

// removeHosts deletes the hosts first. If that fails, no password is lost.
func (a *App) removeHosts(hosts []*store.Host) error {
	err := a.Client.Store.Update(func(db *store.DB) error {
		for _, h := range hosts {
			if cur := db.HostByID(h.ID); cur != nil {
				db.Remove(cur)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if err := a.Client.Forget(h.ID); err != nil {
			return err
		}
	}
	fmt.Printf(t("已删除 %d 台\n", "Deleted %d\n"), len(hosts))
	return nil
}

// passwd saves, replaces or deletes a password in the keychain.
func (a *App) passwd(args []string) error {
	fs := newFlags("passwd", t("<名称> [--sudo] [--delete]", "<name> [--sudo] [--delete]"))
	sudo := fs.Bool("sudo", false, t("单独的 sudo 密码", "a separate sudo password"))
	del := fs.Bool("delete", false, t("删除保存的密码", "delete the saved password"))
	stdin := fs.Bool("password-stdin", false, t("从标准输入读取密码", "read the password from stdin"))
	rest, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		fs.Usage()
		return exitError(2)
	}
	_, h, err := a.host(rest[0])
	if err != nil {
		return err
	}
	account := h.ID
	if *sudo {
		account = secret.Sudo(h.ID)
	}
	if *del {
		if err := a.Client.Secrets.Delete(account); err != nil {
			return err
		}
		fmt.Println(t("已删除", "Deleted"))
		return nil
	}
	pw, err := a.readPassword(h.Name+t(" 的密码：", " password: "), *stdin)
	if err != nil {
		return err
	}
	if err := a.Client.Secrets.Set(account, pw); err != nil {
		return err
	}
	if !*sudo && h.Auth != store.AuthPassword {
		err := a.Client.Store.Update(func(db *store.DB) error {
			if cur := db.HostByID(h.ID); cur != nil {
				cur.Auth = store.AuthPassword
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	fmt.Println(t("已存进系统钥匙串", "Saved in the keychain"))
	return nil
}

func (a *App) group(args []string) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	st := a.Client.Store
	switch sub {
	case "list":
		db, err := st.Load()
		if err != nil {
			return err
		}
		for _, g := range db.Groups {
			info := []string{}
			if g.User != "" {
				info = append(info, t("用户 ", "user ")+g.User)
			}
			if g.Port != 0 {
				info = append(info, fmt.Sprintf(t("端口 %d", "port %d"), g.Port))
			}
			if g.Jump != "" {
				info = append(info, t("跳板 ", "jump ")+g.Jump)
			}
			if g.Note != "" {
				info = append(info, g.Note)
			}
			fmt.Println(strings.TrimRight(pad(groupLabel(g.Name), 20)+pad(fmt.Sprint(len(db.Members(g.Name))), 5)+strings.Join(info, " · "), " "))
		}
		return nil
	case "edit":
		fs := newFlags("group edit", t("<分组> [参数]", "<group> [options]"))
		user := fs.String("user", "", t("共用的用户名", "shared user"))
		port := fs.String("port", "", t("共用的端口", "shared port"))
		jump := fs.String("jump", "", t("共用的跳板机", "shared jump host"))
		note := fs.String("note", "", t("备注", "note"))
		rest, err := flags(fs, args, false)
		if err != nil {
			return err
		}
		if len(rest) != 1 || fs.NFlag() == 0 {
			fs.Usage()
			return exitError(2)
		}
		if err := store.CheckGroup(rest[0]); err != nil {
			return err
		}
		return st.Update(func(db *store.DB) error {
			g := db.EnsureGroup(rest[0])
			var err error
			fs.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "user":
					g.User = *user
				case "port":
					g.Port = 0
					if *port != "" {
						g.Port, err = store.ParsePort(*port)
					}
				case "jump":
					g.Jump = *jump
				case "note":
					g.Note = *note
				}
			})
			return err
		})
	case "rename":
		if len(args) != 2 {
			return errors.New(t("用法：ssh2 group rename <原名> <新名>", "Usage: ssh2 group rename <old> <new>"))
		}
		return st.Update(func(db *store.DB) error { return db.RenameGroup(args[0], args[1]) })
	case "rm":
		fs := newFlags("group rm", t("<分组> [--delete-hosts]", "<group> [--delete-hosts]"))
		all := fs.Bool("delete-hosts", false, t("连同机器和密码一起删除（默认移到未分组）", "delete the hosts and passwords too (default: move them to ungrouped)"))
		yes := fs.Bool("yes", false, t("不询问", "do not ask"))
		rest, err := flags(fs, args, false)
		if err != nil {
			return err
		}
		if len(rest) != 1 {
			fs.Usage()
			return exitError(2)
		}
		return a.removeGroup(rest[0], *all, *yes)
	}
	return errors.New(t("用法：ssh2 group list|edit|rename|rm", "Usage: ssh2 group list|edit|rename|rm"))
}

// removeGroup asks for the group name before it deletes hosts as well.
func (a *App) removeGroup(name string, deleteHosts, yes bool) error {
	hosts, _, err := a.selectHosts(nil, name, nil)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		fmt.Println("  " + pad(h.Name, 24) + h.Addr)
	}
	if !yes {
		q := fmt.Sprintf(t("把这 %d 台移到未分组，并删除分组 %s？", "Move these %d hosts to ungrouped and delete group %s?"), len(hosts), name)
		if deleteHosts {
			q = fmt.Sprintf(t("将删除这 %d 台机器和密码。输入分组名 %s 确认：", "This deletes %d hosts and their passwords. Type the group name %s to confirm: "), len(hosts), name)
			s, err := a.readLine(q)
			if err != nil {
				return err
			}
			if s != name {
				return errors.New(t("名称不一致，已取消", "Names differ, cancelled"))
			}
		} else if ok, err := a.confirm(q, false); err != nil || !ok {
			return err
		}
	}
	err = a.Client.Store.Update(func(db *store.DB) error {
		if deleteHosts {
			db.DeleteGroup(name)
		} else {
			db.DissolveGroup(name)
		}
		return nil
	})
	if err != nil || !deleteHosts {
		return err
	}
	for _, h := range hosts {
		if err := a.Client.Forget(h.ID); err != nil {
			return err
		}
	}
	return nil
}
