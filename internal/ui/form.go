package ui

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

// field is a text input, or a choice when options is set.
type field struct {
	key, label string
	input      textinput.Model
	options    []string
	sel        int
	show       func(*form) bool
}

// form is a dialog with fields. submit returns an error to keep it open.
type form struct {
	title  string
	hint   string
	fields []*field
	cur    int
	err    string
	back   screen
	submit func(*form) (tea.Cmd, error)
}

func (f *form) text(key, label, value, placeholder string) *field {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	in.SetValue(value)
	fl := &field{key: key, label: label, input: in}
	f.fields = append(f.fields, fl)
	return fl
}

func (f *form) secret(key, label, placeholder string) *field {
	fl := f.text(key, label, "", placeholder)
	fl.input.EchoMode = textinput.EchoPassword
	return fl
}

func (f *form) choice(key, label string, sel int, options ...string) {
	f.fields = append(f.fields, &field{key: key, label: label, input: textinput.New(), options: options, sel: sel})
}

// field never returns nil, so an unknown key reads as empty.
func (f *form) field(key string) *field {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl
		}
	}
	return &field{}
}

func (f *form) get(key string) string { return strings.TrimSpace(f.field(key).input.Value()) }
func (f *form) sel(key string) int    { return f.field(key).sel }

func (f *form) visible(i int) bool { return f.fields[i].show == nil || f.fields[i].show(f) }

func (f *form) restyle(s styles) {
	for _, fl := range f.fields {
		fl.input.TextStyle = s.text
		fl.input.PlaceholderStyle = s.muted
		fl.input.Cursor.Style = s.accent
	}
}

// step moves to the next visible field, or to the previous one with d = -1.
func (f *form) step(d int) tea.Cmd {
	f.fields[f.cur].input.Blur()
	for {
		f.cur = (f.cur + d + len(f.fields)) % len(f.fields)
		if f.visible(f.cur) {
			break
		}
	}
	if f.fields[f.cur].options != nil {
		return nil
	}
	return f.fields[f.cur].input.Focus()
}

func (f *form) last() bool {
	for i := f.cur + 1; i < len(f.fields); i++ {
		if f.visible(i) {
			return false
		}
	}
	return true
}

// forward passes a message such as a key or a cursor blink to the input.
func (f *form) forward(msg tea.Msg) tea.Cmd {
	fl := f.fields[f.cur]
	if fl.options != nil {
		return nil
	}
	var cmd tea.Cmd
	fl.input, cmd = fl.input.Update(msg)
	return cmd
}

func (m *Model) showForm(f *form) tea.Cmd {
	f.restyle(m.st)
	f.back = m.screen
	m.form, m.screen = f, screenForm
	if f.fields[0].options != nil {
		return nil
	}
	return f.fields[0].input.Focus()
}

func (m *Model) updateForm(k tea.KeyMsg) tea.Cmd {
	f := m.form
	switch k.String() {
	case "esc":
		m.form, m.screen = nil, f.back
		return nil
	case "ctrl+s":
		return m.saveForm()
	case "enter":
		if f.last() {
			return m.saveForm()
		}
		return f.step(1)
	case "tab", "down":
		return f.step(1)
	case "shift+tab", "up":
		return f.step(-1)
	}
	f.err = ""
	if fl := f.fields[f.cur]; fl.options != nil {
		switch k.String() {
		case "right", " ", "l":
			fl.sel = (fl.sel + 1) % len(fl.options)
		case "left", "h":
			fl.sel = (fl.sel + len(fl.options) - 1) % len(fl.options)
		}
		return nil
	}
	return f.forward(k)
}

func (m *Model) saveForm() tea.Cmd {
	f := m.form
	cmd, err := f.submit(f)
	if err != nil {
		f.err = firstLine(err)
		return nil
	}
	m.form, m.screen = nil, f.back
	return cmd
}

// hostForm edits a host, or adds one when h is nil.
func (m *Model) hostForm(h *store.Host, group string) *form {
	f := &form{title: m.t("新增机器", "Add host")}
	cur := store.Host{Group: group}
	addr, keep := "", m.t("留空则首次连接时再输入", "empty: type it when connecting")
	if h != nil {
		f.title, cur = m.t("编辑机器", "Edit host"), *h
		addr = store.FormatAddr(h.User, h.Addr, h.Port)
		if m.saved[h.ID] {
			keep = m.t("已保存，留空则不变", "saved, empty keeps it")
		}
	}
	auth := 0
	if cur.Auth == store.AuthPassword {
		auth = 1
	}
	usesPassword := func(f *form) bool { return f.sel("auth") == 1 }
	f.text("name", m.t("名称", "Name"), cur.Name, "acme-web")
	f.text("addr", m.t("地址", "Address"), addr, "root@10.0.0.11:22")
	f.text("group", m.t("分组", "Group"), cur.Group, m.t("留空则不分组", "optional"))
	f.text("tags", m.t("标签", "Tags"), strings.Join(cur.Tags, ", "), "prod, mysql")
	f.choice("auth", m.t("登录", "Login"), auth, m.t("SSH 密钥", "SSH key"), m.t("密码", "Password"))
	f.secret("password", m.t("密码", "Password"), keep).show = usesPassword
	f.text("key", m.t("密钥文件", "Key file"), cur.Key, m.t("留空则自动选择", "default keys")).show = func(f *form) bool { return !usesPassword(f) }
	f.text("jump", m.t("跳板", "Jump"), cur.Jump, m.t("留空则继承分组，none 不用跳板", "empty: from group, none: direct"))
	f.secret("sudo", m.t("sudo 密码", "sudo"), m.t("留空则与登录密码相同", "empty: same as login"))
	f.text("note", m.t("备注", "Note"), cur.Note, m.t("例如：先连 VPN", "e.g. connect the VPN first"))
	f.submit = func(f *form) (tea.Cmd, error) { return m.saveHost(f, h) }
	return f
}

// saveHost looks the host up again by ID, as the file may have changed while the
// form was open.
func (m *Model) saveHost(f *form, old *store.Host) (tea.Cmd, error) {
	name := f.get("name")
	if err := store.CheckName(name); err != nil {
		return nil, err
	}
	user, addr, port, err := store.ParseAddr(f.get("addr"))
	if err != nil {
		return nil, err
	}
	group := f.get("group")
	if group == m.groupLabel(store.Ungrouped) {
		group = store.Ungrouped
	}
	var saved *store.Host
	err = m.app.Client.Store.Update(func(db *store.DB) error {
		h := &store.Host{Name: name}
		if old != nil {
			if h = db.HostByID(old.ID); h == nil {
				return errors.New(m.t("这台机器已被删除", "This host was deleted"))
			}
			if err := db.Rename(h, name); err != nil {
				return err
			}
		}
		h.User, h.Addr, h.Port, h.Group = user, addr, port, group
		h.Tags, h.Jump, h.Note = store.SplitTags(f.get("tags")), f.get("jump"), f.get("note")
		h.Auth = store.AuthKey
		if f.sel("auth") == 1 {
			h.Auth = store.AuthPassword
		} else {
			h.Key = sshx.KeyPath(f.get("key"))
		}
		saved = h
		if old == nil {
			return db.Add(h)
		}
		db.EnsureGroup(h.Group)
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.collapsed[group] = false
	m.search.SetValue("")
	verb := m.t("已新增 ", "Added ")
	if old != nil {
		verb = m.t("已更新 ", "Updated ")
	}
	m.notify(verb+name, false)
	// Passwords may contain spaces, so they are not trimmed.
	for account, pw := range map[string]string{
		saved.ID:              f.field("password").input.Value(),
		secret.Sudo(saved.ID): f.field("sudo").input.Value(),
	} {
		if pw == "" || (account == saved.ID && saved.Auth != store.AuthPassword) {
			continue
		}
		if err := m.app.Client.Secrets.Set(account, pw); err != nil {
			m.notify(verb+name+m.t("，但密码没有存上：", ", but the password was not saved: ")+err.Error(), true)
		}
	}
	m.reload(saved.ID)
	return m.checkSaved(), nil
}

func (m *Model) groupForm(g *store.Group) *form {
	f := &form{title: m.t("编辑分组", "Edit group"), hint: m.t("组内机器共用，单台可以覆盖", "Shared by the group, each host can override")}
	port := ""
	if g.Port != 0 {
		port = strconv.Itoa(g.Port)
	}
	f.text("name", m.t("名称", "Name"), g.Name, "")
	f.text("user", m.t("用户", "User"), g.User, "root")
	f.text("port", m.t("端口", "Port"), port, "22")
	f.text("jump", m.t("跳板", "Jump"), g.Jump, m.t("跳板机的名称", "name of the jump host"))
	f.text("note", m.t("备注", "Note"), g.Note, m.t("例如：先连 VPN", "e.g. connect the VPN first"))
	old := g.Name
	f.submit = func(f *form) (tea.Cmd, error) {
		port := 0
		if p := f.get("port"); p != "" {
			var err error
			if port, err = store.ParsePort(p); err != nil {
				return nil, err
			}
		}
		name := f.get("name")
		err := m.app.Client.Store.Update(func(db *store.DB) error {
			if err := db.RenameGroup(old, name); err != nil {
				return err
			}
			g := db.EnsureGroup(name)
			g.User, g.Port, g.Jump, g.Note = f.get("user"), port, f.get("jump"), f.get("note")
			return nil
		})
		if err != nil {
			return nil, err
		}
		m.reload("")
		m.selectGroup(name)
		m.notify(m.t("已更新 ", "Updated ")+name, false)
		return nil, nil
	}
	return f
}

func (m *Model) rowLabel(r row) string {
	if r.host != nil {
		return r.host.Name
	}
	return fmt.Sprintf(m.t("%s 的 %d 台机器", "%s, %d hosts"), m.groupLabel(r.group), len(m.targets(r)))
}

func (m *Model) names(r row) []string {
	var names []string
	for _, h := range m.targets(r) {
		names = append(names, h.Name)
	}
	return names
}

// runForm collects the options and leaves the rest to the run command, which
// shows the hosts and asks before it starts.
func (m *Model) runForm(r row) *form {
	f := &form{title: m.t("批量执行", "Run"), hint: m.rowLabel(r) + m.t("，执行前还会确认一次", ", you confirm once more before it runs")}
	f.choice("kind", m.t("内容", "What"), 0, m.t("脚本文件", "Script file"), m.t("一条命令", "Command"))
	f.text("script", m.t("脚本", "Script"), "", "~/scripts/install.sh").show = func(f *form) bool { return f.sel("kind") == 0 }
	f.text("command", m.t("命令", "Command"), "", "uptime").show = func(f *form) bool { return f.sel("kind") == 1 }
	f.text("with", m.t("附带文件", "With files"), "", m.t("可选，一起上传的文件或目录", "optional file or folder to upload"))
	f.choice("sudo", "root", 0, m.t("否", "No"), m.t("用 sudo 执行", "Use sudo"))
	f.submit = func(f *form) (tea.Cmd, error) {
		args := []string{"run"}
		if r.host == nil && r.group != store.Ungrouped {
			args = append(args, "-g", r.group)
		} else {
			args = append(args, "-n", strings.Join(m.names(r), ","))
		}
		if f.sel("sudo") == 1 {
			args = append(args, "--sudo")
		}
		if w := f.get("with"); w != "" {
			w = sshx.ExpandHome(w)
			if _, err := os.Stat(w); err != nil {
				return nil, err
			}
			args = append(args, "--with", w)
		}
		if f.sel("kind") == 1 {
			if f.get("command") == "" {
				return nil, errors.New(m.t("请填写命令", "Enter a command"))
			}
			return m.exec(append(args, "-c", f.get("command"))...), nil
		}
		script := sshx.ExpandHome(f.get("script"))
		if info, err := os.Stat(script); err != nil || info.IsDir() {
			return nil, errors.New(m.t("找不到脚本：", "Script not found: ") + script)
		}
		return m.exec(append(args, "--", script)...), nil
	}
	return f
}

func (m *Model) setupForm(r row) *form {
	f := &form{title: m.t("安装公钥", "Install your key"), hint: m.rowLabel(r)}
	f.choice("disable", m.t("密码登录", "Passwords"), 0, m.t("保留", "Keep"), m.t("验证密钥后关闭", "Turn off once the key works"))
	f.submit = func(f *form) (tea.Cmd, error) {
		args := []string{"setup"}
		if f.sel("disable") == 1 {
			args = append(args, "--disable-password")
		}
		return m.exec(append(args, m.names(r)...)...), nil
	}
	return f
}

func (m *Model) tunnelForm(h *store.Host) *form {
	f := &form{title: m.t("新增隧道", "Add tunnel"), hint: m.t("经过 ", "Through ") + h.Name}
	kinds := []string{sshx.Local, sshx.Remote, sshx.Dynamic}
	f.text("name", m.t("名称", "Name"), "", "acme-pg")
	f.choice("kind", m.t("类型", "Type"), 0, m.t("访问远端", "Local"), m.t("开放本机", "Remote"), "SOCKS")
	f.text("spec", m.t("转发", "Forward"), "", m.t("5433:localhost:5432，SOCKS 只填端口", "5433:localhost:5432, or a port for SOCKS"))
	f.submit = func(f *form) (tea.Cmd, error) {
		err := m.app.Client.AddTunnel(sshx.Tunnel{Name: f.get("name"), Host: h.ID, Kind: kinds[f.sel("kind")], Spec: f.get("spec")})
		if err != nil {
			return nil, err
		}
		m.notify(m.t("已新增，按 Enter 启动", "Added, press Enter to start"), false)
		return m.loadTunnels(), nil
	}
	return f
}
