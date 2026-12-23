package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/imdake/ssh2/internal/gitsync"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/importer"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

// importHosts shows what it found and lets the user choose. The files it reads
// are never changed.
func (a *App) importHosts(args []string) error {
	fs := newFlags("import", t("[-g 分组] [文件...]", "[-g group] [file...]"))
	group := fs.String("g", "", t("导入到这个分组", "put the hosts in this group"))
	yes := fs.Bool("yes", false, t("不询问，全部导入", "import everything without asking"))
	files, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	st := a.Client.Store
	if !st.Installed() {
		return store.ErrNotInstalled
	}
	if *group != "" {
		if err := store.CheckGroup(*group); err != nil {
			return err
		}
	}
	db, err := st.Load()
	if err != nil {
		return err
	}
	var all []importer.Candidate
	if len(files) == 0 {
		home := filepath.Dir(st.Paths.SSHDir)
		files = importer.ShellFiles(home)
		cs, err := importer.SSHConfig(st.Paths.MainConfig())
		if err != nil {
			return err
		}
		all = cs
	}
	for _, f := range files {
		cs, err := importer.Aliases(f)
		if err != nil {
			return err
		}
		all = append(all, cs...)
	}
	importer.Dedupe(all, db)
	var ready []importer.Candidate
	plain := map[string]bool{}
	for _, c := range all {
		if c.Skip != "" {
			fmt.Println("   -  " + pad(c.Host.Name, 20) + t("跳过：", "skipped: ") + c.Skip)
			continue
		}
		ready = append(ready, c)
	}
	if len(ready) == 0 {
		fmt.Println(t("没有可以导入的机器", "Nothing to import"))
		return nil
	}
	fmt.Println()
	for i, c := range ready {
		h := c.Host
		addr := store.FormatAddr(h.User, h.Addr, h.Port)
		extra := []string{}
		if h.Jump != "" {
			extra = append(extra, t("跳板 ", "jump ")+h.Jump)
		}
		if c.Password != "" {
			extra = append(extra, t("含明文密码", "has a plain text password"))
			plain[c.Source] = true
		}
		if h.Note != "" {
			extra = append(extra, h.Note)
		}
		fmt.Println(strings.TrimRight(fmt.Sprintf(" %3d  ", i+1)+pad(h.Name, 20)+pad(addr, 30)+strings.Join(extra, " · "), " "))
		for _, n := range c.Notes {
			fmt.Println("      " + n)
		}
	}
	fmt.Println()
	if !*yes {
		s, err := a.readLine(t("导入哪些？回车全部，或输入编号如 1,3-5，n 取消：", "Which ones? Enter for all, numbers like 1,3-5, or n to cancel: "))
		if err != nil || strings.HasPrefix(strings.ToLower(s), "n") {
			return err
		}
		if s != "" {
			idx, err := parseRanges(s, len(ready))
			if err != nil {
				return err
			}
			var some []importer.Candidate
			for _, i := range idx {
				some = append(some, ready[i-1])
			}
			ready = some
		}
		if *group == "" {
			if *group, err = a.readLine(t("放进哪个分组？回车表示不分组：", "Group name, or Enter for none: ")); err != nil {
				return err
			}
			if *group != "" {
				if err := store.CheckGroup(*group); err != nil {
					return err
				}
			}
		}
	}
	err = st.Update(func(db *store.DB) error {
		for i := range ready {
			ready[i].Host.Group = *group
			if err := db.Add(&ready[i].Host); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if db, err = st.Load(); err != nil {
		return err
	}
	for _, c := range ready {
		if c.Password != "" {
			if err := a.Client.Secrets.Set(c.Host.ID, c.Password); err != nil {
				return err
			}
		}
		if h := db.Host(c.Host.Name); h != nil {
			if err := a.Client.CopyKnownKey(db, h); err != nil {
				return err
			}
		}
	}
	fmt.Printf(t("已导入 %d 台。原来的文件没有改动\n", "Imported %d hosts. The original files were not changed\n"), len(ready))
	for f := range plain {
		fmt.Println(t("密码已存进钥匙串，请自己删掉这个文件里的明文密码：", "Passwords are in the keychain now. Remove the plain text ones from: ") + f)
	}
	return nil
}

// parseRanges reads a selection like "1,3-5" from a list with n entries.
func parseRanges(s string, n int) ([]int, error) {
	bad := errors.New(t("编号不对：", "Bad number: ") + s)
	var out []int
	for _, part := range store.SplitTags(s) {
		from, to, isRange := strings.Cut(part, "-")
		x, err := strconv.Atoi(from)
		y := x
		if err == nil && isRange {
			y, err = strconv.Atoi(to)
		}
		if err != nil || x < 1 || y > n || y < x {
			return nil, bad
		}
		for i := x; i <= y; i++ {
			if !slices.Contains(out, i) {
				out = append(out, i)
			}
		}
	}
	return out, nil
}

// doctor explains a failed login and offers a fix for this host only.
func (a *App) doctor(args []string) error {
	fs := newFlags("doctor", t("<名称>", "<name>"))
	fix := fs.Bool("fix", false, t("直接应用兼容设置，不询问", "apply compatibility options without asking"))
	rest, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		fs.Usage()
		return exitError(2)
	}
	_, h, err := a.find(rest[0])
	if err != nil {
		return err
	}
	fmt.Println(t("正在诊断 ", "Checking ") + h.Name + " …")
	r := a.Client.Diagnose(context.Background(), h.Name)
	for _, c := range r.Checks {
		mark := "✗ "
		if c.OK {
			mark = "✓ "
		}
		fmt.Println(mark + c.Text)
	}
	for _, s := range r.Advice {
		fmt.Println("  " + s)
	}
	if r.Fix == nil {
		if !r.Healthy {
			return exitError(1)
		}
		return nil
	}
	fmt.Println()
	if r.Fix.ForgetKey {
		// Never automatic, not even with --fix.
		ok, err := a.confirm(t("已经核对过，删除旧指纹？下次连接会显示新指纹请你确认", "Verified? Remove the old key? The next login shows the new one for confirmation"), false)
		if err != nil || !ok {
			return err
		}
	} else {
		fmt.Printf(t("建议只给 %s 加上：\n", "Suggested for %s only:\n"), r.Fix.Host)
		for _, o := range r.Fix.Options {
			fmt.Println("  " + o[0] + " " + o[1])
		}
		if !*fix {
			ok, err := a.confirm(t("应用？", "Apply?"), true)
			if err != nil || !ok {
				return err
			}
		}
	}
	if err := a.Client.Apply(r.Fix); err != nil {
		return err
	}
	fmt.Println(t("已修改，其他机器不受影响", "Done, other hosts are not affected"))
	return nil
}

// setup goes on after a failure, so one host does not hold up the others.
func (a *App) setup(args []string) error {
	fs := newFlags("setup", t("<名称>... | -g 分组 [-t 标签]", "<name>... | -g group [-t tag]"))
	group := fs.String("g", "", t("分组", "group"))
	var tags listFlag
	fs.Var(&tags, "t", t("标签", "tag"))
	key := fs.String("key", "", t("要安装的密钥，默认用 ~/.ssh 里的", "key to install, default: the one in ~/.ssh"))
	disable := fs.Bool("disable-password", false, t("验证密钥可用后，关闭服务器的密码登录", "turn off password login once the key works"))
	yes := fs.Bool("yes", false, t("不询问", "do not ask"))
	names, err := flags(fs, args, false)
	if err != nil {
		return err
	}
	hosts, _, err := a.selectHosts(names, *group, tags)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		fs.Usage()
		return exitError(2)
	}
	if *disable && !*yes {
		for _, h := range hosts {
			fmt.Println("  " + pad(h.Name, 24) + h.Addr)
		}
		ok, err := a.confirm(t("这些机器之后只能用密钥登录，包括其他使用密码的人。继续？", "Afterwards these hosts accept keys only, for everyone. Continue?"), false)
		if err != nil || !ok {
			return err
		}
	}
	failed := 0
	for _, h := range hosts {
		fmt.Println("\n" + h.Name)
		if err := a.setupOne(h, *key, *disable, *yes); err != nil {
			fmt.Println("  ✗ " + err.Error())
			failed++
		}
	}
	if failed > 0 {
		return exitError(1)
	}
	return nil
}

// setupOne turns passwords off only after a new connection proved the key.
func (a *App) setupOne(h *store.Host, key string, disable, yes bool) error {
	c := a.Client
	if key == "" {
		key = c.FindKey(h)
	}
	if key == "" {
		if yes {
			return errors.New(t("没有找到密钥，请先运行 ssh-keygen", "No key found, run ssh-keygen first"))
		}
		ok, err := a.confirm(t("没有找到 SSH 密钥，现在生成一个？", "No SSH key found. Create one now?"), true)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New(t("已取消", "cancelled"))
		}
		if key, err = c.CreateKey(); err != nil {
			return err
		}
	}
	key = sshx.KeyPath(sshx.ExpandHome(strings.TrimSuffix(key, ".pub")))
	if err := c.InstallKey(h.Name, key); err != nil {
		return err
	}
	fmt.Println("  ✓ " + t("公钥已安装 ", "Key installed ") + key + ".pub")
	if err := c.VerifyKey(h.Name, key); err != nil {
		return err
	}
	fmt.Println("  ✓ " + t("新开连接验证，密钥可以登录", "A new connection works with the key"))
	if err := c.UseKey(h.Name, key); err != nil {
		return err
	}
	if disable {
		if err := c.DisablePassword(h.Name, key); err != nil {
			return err
		}
		fmt.Println("  ✓ " + t("已关闭密码登录，并再次验证密钥可用", "Password login is off, and the key still works"))
	}
	return nil
}

// lastRun is what --retry needs to repeat a job on the hosts that failed.
type lastRun struct {
	Job    sshx.Job
	Failed []string
}

const lastRunFile = "last-run.json"

// run executes a script or command on the selected hosts, after a confirmation.
func (a *App) run(args []string) error {
	fs := newFlags("run", t("(-g 分组 | -t 标签 | -n 名称) (脚本.sh [参数] | -c '命令')", "(-g group | -t tag | -n names) (script.sh [args] | -c 'command')"))
	group := fs.String("g", "", t("分组", "group"))
	var tags, names listFlag
	var with pathFlag
	fs.Var(&tags, "t", t("标签，可多次使用", "tag, repeatable"))
	fs.Var(&names, "n", t("机器名，用逗号隔开", "host names, comma separated"))
	fs.Var(&with, "with", t("一起上传的文件或目录，可多次使用", "file or folder to upload too, repeatable"))
	command := fs.String("c", "", t("执行一条命令，不用脚本", "run a command instead of a script"))
	sudo := fs.Bool("sudo", false, t("用 root 权限执行", "run as root"))
	parallel := fs.Int("p", 5, t("同时执行的台数", "hosts at the same time"))
	acceptNew := fs.Bool("accept-new", false, t("自动信任第一次见到的主机指纹（指纹变化仍会拒绝）", "trust host keys seen for the first time (changed keys are still refused)"))
	retry := fs.Bool("retry", false, t("只重跑上次失败的机器", "run again on the hosts that failed last time"))
	yes := fs.Bool("yes", false, t("不询问", "do not ask"))
	rest, err := flags(fs, args, true)
	if err != nil {
		return err
	}
	job := sshx.Job{Command: *command, With: with, Sudo: *sudo, AcceptNew: *acceptNew, Parallel: *parallel}
	if *retry {
		var last lastRun
		a.Client.Store.Paths.ReadState(lastRunFile, &last)
		if len(last.Failed) == 0 {
			fmt.Println(t("上次没有失败的机器", "No failed hosts from the last run"))
			return nil
		}
		job, names = last.Job, last.Failed
		job.AcceptNew = job.AcceptNew || *acceptNew
	} else if job.Command == "" {
		if len(rest) == 0 {
			fs.Usage()
			return exitError(2)
		}
		if job.Script, err = filepath.Abs(rest[0]); err != nil {
			return err
		}
		job.Args = rest[1:]
	} else if len(rest) > 0 {
		return errors.New(t("-c 和脚本不能同时使用", "Use either -c or a script"))
	}
	for i := range job.With {
		if job.With[i], err = filepath.Abs(job.With[i]); err != nil {
			return err
		}
	}
	hosts, _, err := a.selectHosts(names, *group, tags)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errors.New(t("没有选中机器，请用 -g、-t 或 -n 指定", "No hosts selected, use -g, -t or -n"))
	}

	what := job.Command
	if what == "" {
		what = strings.Join(append([]string{job.Script}, job.Args...), " ")
	}
	if job.Sudo {
		what = "sudo " + what
	}
	fmt.Println(t("将执行：", "Run: ") + what)
	important := false
	for _, h := range hosts {
		important = important || a.alert(h)
		fmt.Println(strings.TrimRight("  "+pad(h.Name, 24)+pad(h.Addr, 20)+strings.Join(h.Tags, " "), " "))
	}
	if !*yes {
		if important {
			word := *group
			if word == "" {
				word = strings.Join(a.Settings.AlertTags, ",")
			}
			s, err := a.readLine(fmt.Sprintf(t("包含重要机器。输入 %s 确认：", "Important hosts are included. Type %s to confirm: "), word))
			if err != nil {
				return err
			}
			if s != word {
				return errors.New(t("输入不一致，已取消", "Text differs, cancelled"))
			}
		} else {
			ok, err := a.confirm(fmt.Sprintf(t("在这 %d 台上执行？", "Run on these %d hosts?"), len(hosts)), true)
			if err != nil || !ok {
				return err
			}
		}
	}

	paths := a.Client.Store.Paths
	job.LogDir = filepath.Join(paths.StateDir, "runs", time.Now().Format("20060102-150405"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	start := time.Now()
	n := 0
	var results []sshx.Result
	err = a.Client.Run(ctx, hosts, job, func(r sshx.Result) {
		n++
		results = append(results, r)
		mark := "✓"
		if !r.OK() {
			mark = "✗"
		}
		fmt.Printf("\n[%d/%d] %s %s  %s\n", n, len(hosts), mark, r.Host, r.Took.Round(100*time.Millisecond))
		if r.Err != "" {
			fmt.Println("  " + r.Err)
		} else {
			printTail(r.Log, 40)
			if r.Code != 0 {
				fmt.Printf(t("  退出码 %d\n", "  exit code %d\n"), r.Code)
			}
		}
	})
	if err != nil {
		return err
	}
	var failed []string
	for _, r := range results {
		if !r.OK() {
			failed = append(failed, r.Host)
		}
	}
	if err := paths.WriteState(lastRunFile, lastRun{job, failed}); err != nil {
		return err
	}
	fmt.Printf(t("\n成功 %d 台，失败 %d 台，用时 %s。日志：%s\n", "\n%d succeeded, %d failed in %s. Logs: %s\n"), len(results)-len(failed), len(failed), time.Since(start).Round(100*time.Millisecond), job.LogDir)
	if len(failed) > 0 {
		fmt.Println(t("失败：", "Failed: ") + strings.Join(failed, ", "))
		fmt.Println(t("只重跑失败的：ssh2 run --retry", "Run them again: ssh2 run --retry"))
		return exitError(1)
	}
	return nil
}

// printTail shows the end of a log. The full output stays in the file.
func printTail(path string, n int) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	var tail []string
	total := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		total++
		tail = append(tail, sc.Text())
		if len(tail) > n {
			tail = tail[1:]
		}
	}
	if total > n {
		fmt.Printf(t("  （前 %d 行见日志）\n", "  (%d earlier lines are in the log)\n"), total-n)
	}
	for _, l := range tail {
		fmt.Println("  " + l)
	}
}

func (a *App) tunnel(args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	c := a.Client
	usage := errors.New(t(`用法：
  ssh2 tunnel add <名称> <机器> 5433:localhost:5432   访问本机 5433 等于访问远端的 5432
  ssh2 tunnel add <名称> <机器> 5432                  两边端口相同时的简写
  ssh2 tunnel add <名称> <机器> -R 8080:localhost:3000 反向，把本机端口开放给远端
  ssh2 tunnel add <名称> <机器> -D 1080                SOCKS 代理
  ssh2 tunnel list | start <名称> | stop <名称> | rm <名称>`, `Usage:
  ssh2 tunnel add <name> <host> 5433:localhost:5432    local port 5433 reaches port 5432 there
  ssh2 tunnel add <name> <host> 5432                   same port on both sides
  ssh2 tunnel add <name> <host> -R 8080:localhost:3000 reverse, offer a local port to the host
  ssh2 tunnel add <name> <host> -D 1080                SOCKS proxy
  ssh2 tunnel list | start <name> | stop <name> | rm <name>`))
	switch sub {
	case "list":
		ts, err := c.Tunnels()
		if err != nil {
			return err
		}
		db, err := c.Store.Load()
		if err != nil {
			return err
		}
		for _, x := range ts {
			host := x.Host
			if h := db.HostByID(x.Host); h != nil {
				host = h.Name
			}
			st := c.TunnelState(x.Name)
			line := pad(x.Name, 16) + pad(TunnelStateText(st.State), 10) + pad(host, 20) + "-" + x.Kind + " " + x.Spec
			if st.Error != "" {
				line += "\n  " + strings.ReplaceAll(st.Error, "\n", "\n  ")
			}
			fmt.Println(line)
		}
		if len(ts) == 0 {
			fmt.Println(usage)
		}
		return nil
	case "add":
		x := sshx.Tunnel{Kind: sshx.Local}
		var words []string
		for _, w := range args {
			switch w {
			case "-L", "-R", "-D":
				x.Kind = w[1:]
			default:
				words = append(words, w)
			}
		}
		if len(words) != 3 {
			return usage
		}
		_, h, err := a.host(words[1])
		if err != nil {
			return err
		}
		x.Name, x.Host, x.Spec = words[0], h.ID, words[2]
		if err := c.AddTunnel(x); err != nil {
			return err
		}
		fmt.Println(t("已保存。启动：ssh2 tunnel start ", "Saved. Start it: ssh2 tunnel start ") + x.Name)
		return nil
	case "start", "stop", "rm":
		if len(args) != 1 {
			return usage
		}
		switch sub {
		case "stop":
			return c.StopTunnel(args[0])
		case "rm":
			return c.RemoveTunnel(args[0])
		}
		st, err := c.StartTunnel(args[0])
		if err != nil {
			return err
		}
		fmt.Println(args[0] + "  " + TunnelStateText(st.State))
		if st.State == sshx.TunnelFailed {
			return errors.New(st.Error)
		}
		return nil
	}
	return usage
}

// TunnelStateText translates a state for the user.
func TunnelStateText(s string) string {
	switch s {
	case sshx.TunnelUp:
		return i18n.T("已连通", "up")
	case sshx.TunnelConnecting:
		return i18n.T("连接中", "connecting")
	case sshx.TunnelFailed:
		return i18n.T("失败", "failed")
	}
	return i18n.T("未启动", "off")
}

// sync shows remote changes that need agreement. The default answer is no.
func (a *App) sync(args []string) error {
	r := gitsync.Repo{Store: a.Client.Store}
	if !a.Client.Store.Installed() {
		return store.ErrNotInstalled
	}
	if len(args) > 0 {
		if args[0] != "init" || len(args) != 2 {
			return errors.New(t("用法：ssh2 sync init <仓库地址>，之后运行 ssh2 sync", "Usage: ssh2 sync init <repository>, then ssh2 sync"))
		}
		if err := r.Init(args[1]); err != nil {
			return err
		}
		fmt.Println(t("同步的内容包括机器地址、用户名、备注和隧道，不含密码。请确认这是私有仓库", "Addresses, users, notes and tunnels are synced, never passwords. Make sure the repository is private"))
	}
	s, err := r.Sync(func(lines []string) bool {
		fmt.Println(t("远程的修改包含需要你确认的内容。它们可能在本机运行程序、跳过指纹检查或转发流量：", "The remote changes need your agreement. They may run programs here, skip host key checks or forward traffic:"))
		for _, l := range lines {
			fmt.Println("  " + l)
		}
		ok, err := a.confirm(t("确定是你自己改的？", "Did you make these changes?"), false)
		return err == nil && ok
	})
	if err != nil {
		return err
	}
	fmt.Println(s)
	return nil
}

// shellInit prints functions that let plain ssh, scp, sftp and rsync ask ssh2
// for passwords, and completes host names.
func (a *App) shellInit(args []string) error {
	if len(args) != 1 {
		return errors.New(t(`用法：在 ~/.zshrc 里加一行  eval "$(ssh2 shell-init zsh)"`, `Usage: add this line to ~/.zshrc:  eval "$(ssh2 shell-init zsh)"`))
	}
	link, err := a.Client.AskpassPath()
	if err != nil {
		return err
	}
	quoted := "'" + strings.ReplaceAll(link, "'", `'\''`) + "'"
	var names []string
	for _, c := range commands {
		names = append(names, c.name)
	}
	cmds := strings.Join(names, " ")
	switch args[0] {
	case "zsh", "bash":
		for _, p := range []string{"ssh", "scp", "sftp", "rsync"} {
			fmt.Printf("function %s { SSH_ASKPASS=%s SSH_ASKPASS_REQUIRE=force command %s \"$@\"; }\n", p, quoted, p)
		}
		if args[0] == "zsh" {
			fmt.Printf("_ssh2() { if (( CURRENT == 2 )); then compadd -- %s; fi; compadd -- ${(f)\"$(command ssh2 list --names 2>/dev/null)\"}; }\n", cmds)
			fmt.Println("(( $+functions[compdef] )) && compdef _ssh2 ssh2")
		} else {
			// Not compgen -W: it expands its word list, so a name could run a command.
			fmt.Printf(`_ssh2() {
  local word
  COMPREPLY=()
  while IFS= read -r word; do
    [[ "$word" == "${COMP_WORDS[COMP_CWORD]}"* ]] && COMPREPLY+=("$word")
  done < <(printf '%%s\n' %s; command ssh2 list --names 2>/dev/null)
}
`, cmds)
			fmt.Println("complete -F _ssh2 ssh2")
		}
	case "fish":
		for _, p := range []string{"ssh", "scp", "sftp", "rsync"} {
			fmt.Printf("function %s --wraps %s; SSH_ASKPASS=%s SSH_ASKPASS_REQUIRE=force command %s $argv; end\n", p, p, quoted, p)
		}
		fmt.Printf("complete -c ssh2 -f -a '%s (command ssh2 list --names 2>/dev/null)'\n", cmds)
	default:
		return errors.New(t("支持 zsh、bash、fish", "Supported: zsh, bash, fish"))
	}
	return nil
}
