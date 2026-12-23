package sshx

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/store"
)

// Check is one line of a report.
type Check struct {
	OK   bool
	Text string
}

// Fix is only applied after the user agrees.
type Fix struct {
	Host    string
	Options [][2]string
	// ForgetKey removes the old host key; the next login shows the new one.
	ForgetKey bool
}

// Report is what Diagnose found out about a host.
type Report struct {
	Host   string
	Checks []Check
	Advice []string
	Fix    *Fix
	// Reachable means an SSH server answered.
	Reachable bool
	Healthy   bool
}

func (r *Report) good(zh, en string) { r.Checks = append(r.Checks, Check{true, i18n.T(zh, en)}) }
func (r *Report) bad(zh, en string)  { r.Checks = append(r.Checks, Check{false, i18n.T(zh, en)}) }
func (r *Report) advise(zh, en string) {
	r.Advice = append(r.Advice, i18n.T(zh, en))
}

// algorithm mismatches that a per-host option can solve
var mismatches = []struct {
	re           *regexp.Regexp
	option       string
	query        string
	nameZh, name string
}{
	{regexp.MustCompile(`no matching host key type found\. Their offer: (\S+)`), "HostKeyAlgorithms", "key-sig", "主机密钥算法", "host key algorithm"},
	{regexp.MustCompile(`no matching key exchange method found\. Their offer: (\S+)`), "KexAlgorithms", "kex", "密钥交换算法", "key exchange algorithm"},
	{regexp.MustCompile(`no matching cipher found\. Their offer: (\S+)`), "Ciphers", "cipher", "加密算法", "cipher"},
	{regexp.MustCompile(`no matching MAC found\. Their offer: (\S+)`), "MACs", "mac", "校验算法", "MAC"},
}

var (
	denied     = regexp.MustCompile(`Permission denied \(([^)]*)\)`)
	serverKey  = regexp.MustCompile(`Server host key: (\S+ \S+)`)
	connClosed = regexp.MustCompile(`(?i)(kex_exchange_identification|Connection closed by|Connection reset by)`)
)

// oldAlgorithms goes from the least bad to the worst.
var oldAlgorithms = []string{
	"ssh-rsa", "ssh-dss",
	"diffie-hellman-group14-sha1", "diffie-hellman-group-exchange-sha1", "diffie-hellman-group1-sha1",
	"aes256-cbc", "aes192-cbc", "aes128-cbc", "3des-cbc",
	"hmac-sha1", "hmac-sha1-96", "hmac-md5", "hmac-md5-96",
}

// best picks one algorithm. One is enough, and newer ssh versions reject the
// whole config when it names an algorithm they have dropped.
func best(usable []string) string {
	for _, a := range oldAlgorithms {
		if slices.Contains(usable, a) {
			return a
		}
	}
	return usable[0]
}

// supported lists the algorithms that the local ssh still knows.
func supported(query string) []string {
	out, _ := exec.Command("ssh", "-Q", query).Output()
	return strings.Fields(string(out))
}

// Diagnose tries to log in once and explains what went wrong. It never changes
// anything and never asks the user.
func (c *Client) Diagnose(ctx context.Context, name string) *Report {
	r := &Report{Host: name}
	db, err := c.Store.Load()
	if err != nil {
		r.Checks = append(r.Checks, Check{false, err.Error()})
		return r
	}
	h := db.Host(name)
	if h == nil {
		r.bad("没有这台机器", "No such host")
		return r
	}
	for _, hop := range db.Hops(h) {
		sub := c.diagnoseOne(ctx, db, hop)
		if !sub.Healthy {
			sub.Checks = append([]Check{{false, i18n.T("跳板机有问题：", "Problem with the jump host: ") + hop.Name}}, sub.Checks...)
			sub.Host = name
			return sub
		}
		r.good("跳板机正常："+hop.Name, "Jump host works: "+hop.Name)
	}
	one := c.diagnoseOne(ctx, db, h)
	one.Checks = append(r.Checks, one.Checks...)
	return one
}

// diagnoseOne logs in without a jump host check. It adds one compatibility option
// after another until ssh and the server agree.
func (c *Client) diagnoseOne(ctx context.Context, db *store.DB, h *store.Host) *Report {
	r := &Report{Host: h.Name}
	var options [][2]string
	var out string
	var code int
	for range 6 { // each round can reveal one more mismatch
		args := []string{"-v", "-T", "-o", "PermitLocalCommand=no", "-o", "ClearAllForwardings=yes"}
		for _, o := range options {
			args = append(args, "-o", o[0]+"="+o[1])
		}
		runCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		b, err := c.ssh(runCtx, batch, append(args, "--", h.Name, "exit")...).CombinedOutput()
		cancel()
		out = string(b)
		code, _ = exitCode(err)
		found := false
		for _, m := range mismatches {
			g := m.re.FindStringSubmatch(out)
			if g == nil {
				continue
			}
			r.Reachable = true
			usable := slices.DeleteFunc(strings.Split(g[1], ","), func(a string) bool { return !slices.Contains(supported(m.query), a) })
			label := i18n.T(m.nameZh, m.name)
			if len(usable) == 0 {
				r.good("端口可以连通", "Port is reachable")
				r.bad("服务器只提供 "+g[1]+"，本机 ssh 已不支持这种"+m.nameZh, "Server only offers "+g[1]+", which this ssh no longer supports")
				r.advise("需要升级服务器，或用旧版 ssh 连接", "Upgrade the server or use an older ssh")
				return r
			}
			r.bad(label+i18n.T("太旧：", " is outdated: ")+strings.Join(usable, ","), label+" is outdated: "+strings.Join(usable, ","))
			options = append(options, [2]string{m.option, "+" + best(usable)})
			found = true
			break
		}
		if !found && strings.Contains(out, "Invalid key length") && !slices.ContainsFunc(options, func(o [2]string) bool { return o[0] == "RequiredRSASize" }) {
			r.Reachable = true
			r.bad("服务器密钥太短", "The server key is too short")
			options = append(options, [2]string{"RequiredRSASize", "1024"})
			found = true
		}
		if !found && strings.Contains(out, "no mutual signature algorithm") && code == 255 && !slices.ContainsFunc(options, func(o [2]string) bool { return o[0] == "PubkeyAcceptedAlgorithms" }) {
			r.bad("服务器只接受旧的密钥签名 ssh-rsa", "The server only accepts old ssh-rsa key signatures")
			options = append(options, [2]string{"PubkeyAcceptedAlgorithms", "+ssh-rsa"})
			found = true
		}
		if !found {
			break
		}
	}
	if len(options) > 0 {
		r.Fix = &Fix{Host: h.Name, Options: options}
	}
	c.explain(db, h, r, out, code)
	return r
}

// explain turns the ssh output into checks and advice. The order matters: the
// more specific messages come first.
func (c *Client) explain(db *store.DB, h *store.Host, r *Report, out string, code int) {
	reached := func() {
		r.Reachable = true
		r.Checks = append([]Check{{true, i18n.T("端口可以连通", "Port is reachable")}}, r.Checks...)
	}
	fingerprint := ""
	if all := serverKey.FindAllStringSubmatch(out, -1); len(all) > 0 {
		fingerprint = all[len(all)-1][1]
	}
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(out, p) })
	}
	switch {
	case code != 255:
		reached()
		if r.Fix == nil {
			r.good("加密算法兼容", "Algorithms are compatible")
		}
		r.good("主机指纹没有变化", "Host key unchanged")
		r.good("登录成功", "Login succeeded")
		r.Healthy = r.Fix == nil
	case has("REMOTE HOST IDENTIFICATION HAS CHANGED"):
		reached()
		r.bad("主机指纹变了", "The host key has changed")
		if old := c.savedKeys(h); old != "" {
			r.Advice = append(r.Advice, i18n.T("原指纹 ", "Old ")+old)
		}
		r.Advice = append(r.Advice, i18n.T("新指纹 ", "New ")+fingerprint)
		r.advise("重装系统会这样，但也可能是有人冒充。请先向管理员核对", "Normal after a reinstall, but it can also be an attack. Check with the administrator first")
		r.Fix = &Fix{Host: h.Name, ForgetKey: true}
	case has("Host key verification failed"):
		reached()
		r.good("第一次连接这台机器，指纹 "+fingerprint, "First connection, host key "+fingerprint)
		r.advise("先连接一次并确认指纹，再诊断登录", "Connect once and confirm the host key, then diagnose the login")
	case has("Could not resolve hostname"):
		r.bad("域名解析不了："+h.Addr, "Cannot resolve "+h.Addr)
		c.adviseNote(db, h, r)
	case has("Connection refused"):
		r.bad(fmt.Sprintf("端口 %d 拒绝连接，SSH 服务可能没启动或换了端口", db.Port(h)), fmt.Sprintf("Port %d refused the connection: sshd is down or on another port", db.Port(h)))
	case has("timed out", "No route to host", "Network is unreachable", "Host is down"):
		r.bad("连接超时，网络不通", "Timed out, the host is unreachable")
		c.adviseNote(db, h, r)
	case has("Too many authentication failures"):
		reached()
		r.bad("尝试的密钥太多，被服务器断开", "Too many keys were offered")
		r.advise("编辑这台机器，指定一个密钥文件", "Edit the host and set one key file")
	case denied.MatchString(out):
		reached()
		all := denied.FindAllStringSubmatch(out, -1)
		c.explainDenied(h, r, all[len(all)-1][1])
	case has("Bad configuration option", "terminating,"):
		r.bad("SSH 配置有误", "The SSH config is invalid")
		r.Advice = append(r.Advice, firstLines(out, 3))
	case connClosed.MatchString(out) && strings.Contains(out, "[198.18."):
		r.bad("没有收到 SSH 应答", "No SSH server answered")
		r.advise("本机的代理软件接管了这个域名（198.18.x.x）。请让它直连，或改填 IP", "A proxy on this computer handles the name (198.18.x.x). Bypass it or use the IP address")
	case connClosed.MatchString(out):
		r.Reachable = has("Remote protocol version")
		r.bad("服务器主动断开了连接", "The server closed the connection")
		r.advise("可能限制了来源 IP，或连接数已满", "It may restrict source addresses or have too many connections")
		c.adviseNote(db, h, r)
	default:
		r.bad("连接失败", "Connection failed")
		var rest []string
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "debug1:") && !strings.HasPrefix(l, "OpenSSH_") {
				rest = append(rest, l)
			}
		}
		r.Advice = append(r.Advice, firstLines(strings.Join(rest, "\n"), 4))
	}
}

// explainDenied compares what the server accepts with what the host is set to.
func (c *Client) explainDenied(h *store.Host, r *Report, methods string) {
	list := strings.Split(methods, ",")
	takesPassword := slices.Contains(list, "password") || slices.Contains(list, "keyboard-interactive")
	switch {
	case h.Auth == store.AuthPassword && !takesPassword:
		r.bad("服务器关闭了密码登录，只接受 "+methods, "The server does not allow passwords, only "+methods)
		r.advise("编辑这台机器，改用 SSH 密钥登录", "Edit the host and switch to an SSH key")
	case h.Auth == store.AuthPassword && c.Secrets.Has(h.ID):
		r.bad("保存的密码不正确，或还需要动态码", "The saved password is wrong, or a one-time code is needed")
		r.advise("更新密码：ssh2 passwd "+h.Name, "Update it: ssh2 passwd "+h.Name)
	case h.Auth == store.AuthPassword:
		r.bad("还没有保存密码", "No password is saved")
		r.advise("连接时输入一次即可保存，或运行 ssh2 passwd "+h.Name, "Type it once when connecting, or run ssh2 passwd "+h.Name)
	case takesPassword:
		r.bad("服务器不认本机的密钥，但可以用密码登录", "The server rejected your keys but accepts passwords")
		r.advise("连接时输入密码，或运行 ssh2 setup "+h.Name+" 安装公钥", "Connect with a password, or run ssh2 setup "+h.Name+" to install your key")
	default:
		r.bad("服务器不认本机的密钥，也不接受密码", "The server rejected your keys and does not accept passwords")
		r.advise("请管理员添加你的公钥，或在这台机器上指定正确的密钥文件", "Ask the administrator to add your key, or set the right key file")
	}
}

// adviseNote repeats the note, which often says what is needed, such as a VPN.
func (c *Client) adviseNote(db *store.DB, h *store.Host, r *Report) {
	if n := db.Note(h); n != "" {
		r.Advice = append(r.Advice, i18n.T("备注：", "Note: ")+n)
	}
}

// savedKeys returns the fingerprints that were accepted earlier.
func (c *Client) savedKeys(h *store.Host) string {
	out, _ := exec.Command("ssh-keygen", "-l", "-F", knownName(h), "-f", c.knownHosts(h.Name)).Output()
	var keys []string
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) >= 3 && !strings.HasPrefix(l, "#") {
			keys = append(keys, f[1]+" "+f[2])
		}
	}
	return strings.Join(keys, ", ")
}

// knownName is the name in known_hosts. It is the ID, because of HostKeyAlias.
func knownName(h *store.Host) string { return h.ID }

// Apply carries out a fix the user agreed to.
func (c *Client) Apply(f *Fix) error {
	if f.ForgetKey {
		db, err := c.Store.Load()
		if err != nil {
			return err
		}
		h := db.Host(f.Host)
		if h == nil {
			return errText("%s", f.Host)
		}
		if out, err := exec.Command("ssh-keygen", "-R", knownName(h), "-f", c.knownHosts(h.Name)).CombinedOutput(); err != nil {
			return errText("%s", firstLines(string(out), 2))
		}
		return nil
	}
	return c.Store.Update(func(db *store.DB) error {
		h := db.Host(f.Host)
		if h == nil {
			return errText("%s", f.Host)
		}
		for _, o := range f.Options {
			h.AddOption(o[0], o[1])
		}
		return nil
	})
}
