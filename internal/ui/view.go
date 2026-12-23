package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/imdake/ssh2/internal/cli"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

const detailMinWidth = 84

// cell cuts or fills text to exactly w cells.
func cell(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// block returns exactly h lines, each exactly w cells wide.
func block(lines []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = cell(lines[i], w)
		} else {
			out[i] = cell("", w)
		}
	}
	return out
}

func (m *Model) View() string {
	if m.w < 20 || m.h < 8 {
		return m.t("窗口太小", "Window too small")
	}
	var lines []string
	switch m.screen {
	case screenForm:
		lines = m.dialog(m.formView())
	case screenInstall:
		lines = m.dialog(m.installView())
	case screenDelete:
		lines = m.dialog(m.deleteView())
	case screenTunnels:
		lines = m.dialog(m.tunnelsView())
	case screenDoctor:
		lines = m.dialog(m.doctorView())
	case screenHelp:
		lines = m.dialog(m.helpView())
	case screenPlugins:
		lines = m.dialog(m.pluginsView())
	case screenTrust:
		lines = m.dialog(m.trustView())
	case screenOutput:
		lines = m.dialog(m.outputView())
	case screenTheme:
		if _, detail := m.split(); detail == 0 {
			lines = m.dialog(append(m.pickerView(), "", m.pickerKeys()))
		} else {
			lines = m.mainView()
		}
	default:
		lines = m.mainView()
	}
	return strings.Join(block(lines, m.w, m.h), "\n")
}

func (m *Model) mainView() []string {
	header, footer := m.headerView(), m.footerView()
	rule := m.st.border.Render(strings.Repeat("─", m.w))
	if m.cfg.Border == "none" {
		rule = ""
	}

	if m.cfg.Border == "rounded" {
		lines := append([]string{header}, m.bodyBoxes(m.h-2)...)
		return append(lines, footer)
	}
	lines := append([]string{header, rule}, m.bodyFlat(m.h-4)...)
	return append(lines, rule, footer)
}

// split divides the width between list and details. A narrow window has only
// the list.
func (m *Model) split() (list, detail int) {
	if m.w < detailMinWidth {
		return m.w, 0
	}
	list = m.w * 46 / 100
	return list, m.w - list
}

func (m *Model) bodyFlat(h int) []string {
	lw, dw := m.split()
	left := block(m.listView(lw, h), lw, h)
	if dw == 0 {
		return left
	}
	sep := m.st.border.Render("│")
	if m.cfg.Border == "none" {
		sep = " "
	}
	right := block(m.detailView(), dw-3, h)
	for i := range left {
		left[i] += sep + "  " + right[i]
	}
	return left
}

func (m *Model) bodyBoxes(h int) []string {
	lw, dw := m.split()
	edge := m.st.border
	if m.focus == focusList {
		edge = m.st.accent
	}
	left := box(block(m.listView(lw-2, h-2), lw-2, h-2), lw, edge)
	if dw == 0 {
		return left
	}
	inner := block(m.detailView(), dw-4, h-2)
	for i := range inner {
		inner[i] = " " + inner[i] + " "
	}
	right := box(inner, dw, m.st.border)
	for i := range left {
		left[i] += right[i]
	}
	return left
}

func box(inner []string, w int, edge lipgloss.Style) []string {
	bar := strings.Repeat("─", w-2)
	out := []string{edge.Render("╭" + bar + "╮")}
	for _, l := range inner {
		out = append(out, edge.Render("│")+l+edge.Render("│"))
	}
	return append(out, edge.Render("╰"+bar+"╯"))
}

func (m *Model) headerView() string {
	hosts, groups := 0, 0
	seen := map[string]bool{}
	for _, h := range m.db.Hosts {
		if h.Matches(m.search.Value()) {
			hosts++
			if h.Group != store.Ungrouped && !seen[h.Group] {
				seen[h.Group] = true
				groups++
			}
		}
	}
	count := m.st.muted.Render(fmt.Sprintf(m.t("%d 台 · %d 个分组 ", "%d hosts · %d groups "), hosts, groups))
	slash := m.st.muted
	if m.focus == focusSearch {
		slash = m.st.accent
	}
	left := " " + m.st.accent.Bold(true).Render("ssh2") + "   " + slash.Render("/") + " " + m.search.View()
	room := m.w - ansi.StringWidth(count)
	if room < 30 {
		return cell(left, m.w)
	}
	return cell(left, room) + count
}

func (m *Model) footerView() string {
	if m.screen == screenTheme {
		return m.pickerKeys()
	}
	if m.toast != "" {
		st := m.st.ok
		if m.toastBad {
			st = m.st.warn
		}
		return " " + st.Render(m.toast)
	}
	if m.focus == focusSearch {
		return m.keys("↵", m.t("连接", "connect"), "↑↓", m.t("选择", "select"), "Tab", m.t("进入列表", "list"), "Esc", m.t("清空", "clear"), "^C", m.t("退出", "quit"))
	}
	if r, ok := m.selected(); ok && r.host == nil {
		return m.keys("↵", m.t("展开收起", "toggle"), "e", m.t("编辑分组", "edit group"), "r", m.t("批量执行", "run"), "S", m.t("装公钥", "setup"),
			"p", m.t("插件", "plugins"), "x", m.t("删除", "delete"), "?", m.t("帮助", "help"), "q", m.t("退出", "quit"))
	}
	return m.keys("↵", m.t("连接", "open"), "/", m.t("搜索", "search"), "a", m.t("新增", "add"), "e", m.t("编辑", "edit"),
		"d", m.t("诊断", "doctor"), "r", m.t("批量", "run"), "p", m.t("插件", "plugins"), "?", m.t("帮助", "help"), "q", m.t("退出", "quit"))
}

// keys shows pairs of a key and its meaning.
func (m *Model) keys(kv ...string) string {
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		parts = append(parts, m.st.accent.Render(kv[i])+" "+m.st.muted.Render(kv[i+1]))
	}
	line := " " + strings.Join(parts, "   ")
	if ansi.StringWidth(line) > m.w {
		line = " " + strings.Join(parts, "  ")
	}
	return line
}

// listView returns the visible part of the list, around the cursor.
func (m *Model) listView(w, h int) []string {
	if len(m.rows) == 0 && m.search.Value() == "" {
		return []string{"", "  " + m.st.text.Render(m.t("还没有机器", "No hosts yet")), "",
			"  " + m.st.muted.Render(m.t("按 Tab 进入列表，然后：", "Press Tab, then:")),
			"  " + m.st.accent.Render("i") + "  " + m.st.muted.Render(m.t("从 alias 和 SSH 配置导入", "import aliases and SSH config")),
			"  " + m.st.accent.Render("a") + "  " + m.st.muted.Render(m.t("新增一台", "add a host"))}
	}
	if len(m.rows) == 0 {
		return []string{"", "  " + m.st.muted.Render(m.t("没有匹配的机器，按 Esc 清空搜索", "No matches. Press Esc to clear"))}
	}
	var lines []string
	curLine := 0
	for i, r := range m.rows {
		if r.host == nil && i > 0 && m.cfg.Density == "comfortable" {
			lines = append(lines, "")
		}
		if i == m.cur {
			curLine = len(lines)
		}
		lines = append(lines, m.rowView(r, w, i == m.cur))
	}
	if len(lines) <= h {
		return lines
	}
	top := max(0, min(len(lines)-h, curLine-h/2))
	return lines[top : top+h]
}

var columnWidth = map[string]int{"tags": 13, "address": 21, "last": 6, "status": 2}

// rowView paints every cell itself, so the selection has no gaps.
func (m *Model) rowView(r row, w int, sel bool) string {
	paint := func(st lipgloss.Style, s string) string {
		if sel {
			st = st.Background(m.st.selected)
		}
		return st.Render(s)
	}
	mark := " "
	if sel {
		mark = "▌"
	}
	line := paint(m.st.accent, mark)

	if r.host == nil {
		n := 0
		for _, h := range m.db.Members(r.group) {
			if h.Matches(m.search.Value()) {
				n++
			}
		}
		arrow := "▾ "
		if m.collapsed[r.group] && m.search.Value() == "" {
			arrow = "▸ "
		}
		line += paint(m.st.muted, arrow) + paint(m.st.title, m.groupLabel(r.group)) + paint(m.st.muted, fmt.Sprintf("  %d", n))
		return line + paint(m.st.text, strings.Repeat(" ", max(0, w-ansi.StringWidth(line))))
	}

	cols := m.fitColumns(w - 4)
	nameW := w - 4
	for _, c := range cols {
		nameW -= columnWidth[c]
	}
	line += paint(m.st.text, "   "+cell(r.host.Name, nameW))
	for _, c := range cols {
		cw := columnWidth[c]
		switch c {
		case "tags":
			used := 0
			for _, t := range r.host.Tags {
				tw := ansi.StringWidth(t) + 1
				if used+tw > cw {
					break
				}
				line += paint(m.st.tag(t), t+" ")
				used += tw
			}
			line += paint(m.st.text, strings.Repeat(" ", cw-used))
		case "address":
			line += paint(m.st.muted, cell(r.host.Addr, cw))
		case "last":
			line += paint(m.st.muted, cell(m.last(r.host), cw))
		case "status":
			dot, st := m.dot(r.host)
			line += paint(st, dot+" ")
		}
	}
	return line
}

// fitColumns drops the least useful columns until the name has room.
func (m *Model) fitColumns(w int) []string {
	var cols []string
	total := 0
	for _, c := range m.cfg.Columns {
		if c != "name" {
			cols = append(cols, c)
			total += columnWidth[c]
		}
	}
	for _, drop := range []string{"last", "address", "tags", "status"} {
		if w-total >= 14 {
			break
		}
		for i, c := range cols {
			if c == drop {
				cols = append(cols[:i:i], cols[i+1:]...)
				total -= columnWidth[c]
				break
			}
		}
	}
	return cols
}

// dot shows whether a host is online.
func (m *Model) dot(h *store.Host) (string, lipgloss.Style) {
	st, ok := m.status[h.ID]
	switch {
	case !ok:
		return "·", m.st.muted
	case st.Online:
		return "●", m.st.ok
	}
	return "○", m.st.danger
}

func (m *Model) field(label, value string) string {
	return m.st.muted.Render(cell(label, 10)) + value
}

// inherited shows a value and whether it comes from the group.
func (m *Model) inherited(own, fromGroup string) string {
	switch {
	case own == store.NoJump:
		return m.st.muted.Render(m.t("无", "none"))
	case own != "":
		return m.st.text.Render(own)
	case fromGroup != "":
		return m.st.text.Render(fromGroup) + m.st.muted.Render(m.t("  继承自分组", "  from group"))
	}
	return m.st.muted.Render("-")
}

func portText(p int) string {
	if p == 0 {
		return ""
	}
	return fmt.Sprint(p)
}

func (m *Model) detailView() []string {
	if m.screen == screenTheme {
		return m.pickerView()
	}
	r, ok := m.selected()
	if !ok {
		return nil
	}
	g := m.db.Group(r.group)
	if r.host == nil {
		lines := []string{
			m.st.title.Render(m.groupLabel(g.Name)),
			m.st.muted.Render(m.t("组内机器共用的配置", "Shared by every host in this group")),
			"",
			m.field(m.t("用户", "User"), m.inherited(g.User, "")),
			m.field(m.t("端口", "Port"), m.inherited(portText(g.Port), "")),
			m.field(m.t("跳板", "Jump"), m.inherited(g.Jump, "")),
			m.field(m.t("备注", "Note"), m.inherited(g.Note, "")),
		}
		if g.ReadOnly != "" {
			lines = append(lines, "", m.st.warn.Render(m.t("只读：", "Read-only: ")+g.ReadOnly))
		}
		return lines
	}

	h := r.host
	title := m.st.title.Render(h.Name)
	for _, t := range h.Tags {
		title += "  " + m.st.tag(t).Render(t)
	}
	dot, st := m.dot(h)
	state := m.t("在线", "online")
	switch {
	case dot == "○":
		state = m.t("端口不通", "unreachable")
	case dot == "·" && m.db.Jump(h) != "":
		state = m.t("经跳板，未检测", "behind a jump host")
	case dot == "·":
		state = m.t("未检测", "not checked")
	}
	if last := m.last(h); last != "" {
		state += m.t("   上次连接 ", "   last used ") + last
	}
	auth := m.t("SSH 密钥", "SSH key")
	if h.Key != "" {
		auth += " · " + h.Key
	}
	if h.Auth == store.AuthPassword {
		auth = m.t("密码 · 未保存", "Password · not saved")
		if m.saved[h.ID] {
			auth = m.t("密码 · 已存钥匙串", "Password · in keychain")
		}
	}
	jump := m.inherited(h.Jump, g.Jump)
	if m.db.Jump(h) == "" {
		jump = m.st.muted.Render("-")
	}
	lines := []string{
		title,
		st.Render(dot) + " " + m.st.muted.Render(state),
		"",
		m.field(m.t("地址", "Address"), m.st.text.Render(fmt.Sprintf("%s:%d", h.Addr, m.db.Port(h)))),
		m.field(m.t("用户", "User"), m.inherited(h.User, g.User)),
		m.field(m.t("登录", "Login"), m.st.text.Render(auth)),
		m.field(m.t("跳板", "Jump"), jump),
		m.field(m.t("分组", "Group"), m.st.text.Render(m.groupLabel(h.Group))),
		m.field(m.t("备注", "Note"), m.inherited(h.Note, g.Note)),
	}
	for i, l := range h.Extra {
		label := ""
		if i == 0 {
			label = m.t("其他", "Options")
		}
		lines = append(lines, m.field(label, m.st.muted.Render(l)))
	}
	return lines
}

func (m *Model) dialogWidth() int { return min(68, m.w-2) }

// dialog draws a box in the middle of the screen.
func (m *Model) dialog(content []string) []string {
	w := m.dialogWidth()
	inner := block(content, w-6, min(len(content), m.h-2))
	for i := range inner {
		inner[i] = "  " + inner[i] + "  "
	}
	b := strings.Join(box(inner, w, m.st.border), "\n")
	return strings.Split(lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, b), "\n")
}

func (m *Model) formView() []string {
	f := m.form
	lines := []string{m.st.title.Render(f.title), ""}
	if f.hint != "" {
		lines = []string{m.st.title.Render(f.title), m.st.muted.Render(f.hint), ""}
	}
	choices := false
	for i, fl := range f.fields {
		if !f.visible(i) {
			continue
		}
		mark, label := "  ", m.st.muted
		if i == f.cur {
			mark, label = m.st.accent.Render("▌ "), m.st.accent
		}
		value := fl.input.View()
		if fl.options != nil {
			choices = true
			var parts []string
			for j, o := range fl.options {
				parts = append(parts, m.choice(j == fl.sel, o))
			}
			value = strings.Join(parts, "   ")
		}
		lines = append(lines, mark+label.Render(cell(fl.label, 11))+value)
	}
	keys := []string{"Tab", m.t("下一项", "next")}
	if choices {
		keys = append(keys, "←→", m.t("切换选项", "choose"))
	}
	keys = append(keys, "^S", m.t("确定", "save"), "Esc", m.t("取消", "cancel"))
	return append(lines, "", m.st.danger.Render(f.err), m.keys(keys...))
}

func (m *Model) choice(on bool, label string) string {
	if on {
		return m.st.accent.Render("● " + label)
	}
	return m.st.muted.Render("○ " + label)
}

func (m *Model) installView() []string {
	s := m.app.Client.Store
	return []string{
		m.st.title.Render(m.t("首次设置", "First setup")),
		"",
		m.st.text.Render(m.t("机器会保存成标准 SSH 配置，放在 ~/.ssh/ssh2.d/。", "Hosts are saved as standard SSH config in ~/.ssh/ssh2.d/.")),
		m.st.text.Render(m.t("需要在 ~/.ssh/config 最前面加一行，才能让 ssh 读到：", "ssh finds them through one line at the top of ~/.ssh/config:")),
		"",
		m.st.accent.Render("  " + s.IncludeLine()),
		"",
		m.st.muted.Render(m.t("原文件会先备份，其他内容不变。不会改动 zshrc。", "The file is backed up first. Your shell files are not touched.")),
		"",
		m.keys("y", m.t("同意并继续", "add it"), "Esc", m.t("先看看界面", "look around first")),
	}
}

func (m *Model) deleteView() []string {
	r := m.target
	if h := r.host; h != nil {
		lines := []string{m.st.title.Render(m.t("删除 ", "Delete ") + h.Name), "", m.st.text.Render(m.t("保存的密码也会从钥匙串里删除。", "Its password is removed from the keychain too."))}
		if by := m.db.UsedAsJump(h.Name); len(by) > 0 {
			lines = append(lines, m.st.warn.Render(m.t("正被用作跳板：", "Used as a jump host by: ")+strings.Join(by, ", ")))
		}
		return append(lines, "", m.keys("y", m.t("删除", "delete"), "Esc", m.t("取消", "cancel")))
	}
	n := len(m.targets(r))
	return []string{
		m.st.title.Render(m.t("删除分组 ", "Delete group ") + r.group), "",
		m.st.accent.Render("m") + "  " + m.st.text.Render(fmt.Sprintf(m.t("只删除分组，%d 台机器移到未分组", "Delete the group only, move %d hosts to ungrouped"), n)),
		m.st.danger.Render("D") + "  " + m.st.text.Render(fmt.Sprintf(m.t("连同 %d 台机器和保存的密码一起删除", "Delete %d hosts and their passwords too"), n)),
		"", m.keys("Esc", m.t("取消", "cancel")),
	}
}

func (m *Model) doctorView() []string {
	lines := []string{m.st.title.Render(m.t("诊断 ", "Doctor ") + m.doctorName), ""}
	r := m.doctor
	if r == nil {
		return append(lines, m.st.muted.Render(m.t("正在尝试登录…", "Trying to log in…")), "", m.keys("Esc", m.t("返回", "back")))
	}
	width := m.dialogWidth() - 8
	wrap := func(st lipgloss.Style, first, s string) {
		for i, l := range strings.Split(ansi.Hardwrap(s, max(1, width), true), "\n") {
			if i > 0 {
				first = "  "
			}
			lines = append(lines, first+st.Render(l))
		}
	}
	for _, c := range r.Checks {
		mark := m.st.danger.Render("✗ ")
		if c.OK {
			mark = m.st.ok.Render("✓ ")
		}
		wrap(m.st.text, mark, c.Text)
	}
	if len(r.Advice) > 0 {
		lines = append(lines, "")
		for _, a := range r.Advice {
			wrap(m.st.muted, "  ", a)
		}
	}
	keys := []string{"↵", m.t("连接", "connect"), "Esc", m.t("返回", "back")}
	if f := r.Fix; f != nil {
		lines = append(lines, "")
		if f.ForgetKey {
			lines = append(lines, m.st.warn.Render(m.t("已经向管理员核对过，才按 y 删除旧指纹", "Press y to remove the old key only after checking with the administrator")))
			keys = append([]string{"y", m.t("删除旧指纹", "remove old key")}, keys[2:]...)
		} else {
			lines = append(lines, m.st.text.Render(m.t("建议只给 ", "Suggested for ")+f.Host+m.t(" 加上：", " only:")))
			for _, o := range f.Options {
				wrap(m.st.accent, "  ", o[0]+" "+o[1])
			}
			keys = append([]string{"y", m.t("应用并重试", "apply and retry")}, keys[2:]...)
		}
	}
	return append(lines, "", m.keys(keys...))
}

func (m *Model) tunnelsView() []string {
	lines := []string{m.st.title.Render(m.t("隧道", "Tunnels")), ""}
	if len(m.tunnels) == 0 {
		lines = append(lines, m.st.muted.Render(m.t("还没有隧道。选中一台机器后按 T，再按 a 新增", "No tunnels. Select a host, press T, then a")))
	}
	from, to := window(len(m.tunnels), m.tunnelCur, m.h-10)
	for i := from; i < to; i++ {
		t := m.tunnels[i]
		host := t.Host
		if h := m.db.HostByID(t.Host); h != nil {
			host = h.Name
		}
		mark, name := "  ", m.st.text
		if i == m.tunnelCur {
			mark, name = m.st.accent.Render("▌ "), m.st.title
		}
		st := m.states[t.Name]
		dot, color := "·", m.st.muted
		switch st.State {
		case sshx.TunnelUp:
			dot, color = "●", m.st.ok
		case sshx.TunnelConnecting:
			dot, color = "○", m.st.warn
		case sshx.TunnelFailed:
			dot, color = "✗", m.st.danger
		}
		if m.busy && i == m.tunnelCur {
			dot, color = "…", m.st.warn
		}
		lines = append(lines, mark+color.Render(dot)+" "+name.Render(cell(t.Name, 14))+" "+m.st.muted.Render(cell(host, 14)+" -"+t.Kind+" "+t.Spec))
	}
	if m.tunnelCur < len(m.tunnels) {
		st := m.states[m.tunnels[m.tunnelCur].Name]
		lines = append(lines, "", m.st.muted.Render(cli.TunnelStateText(st.State)))
		if st.Error != "" {
			lines = append(lines, m.st.danger.Render(strings.Split(st.Error, "\n")[0]))
		}
	}
	if m.toast != "" {
		lines = append(lines, "", m.st.warn.Render(m.toast))
	}
	return append(lines, "", m.keys("↵", m.t("启动/停止", "start/stop"), "a", m.t("新增", "add"), "x", m.t("删除", "delete"), "Esc", m.t("返回", "back")))
}

func (m *Model) helpView() []string {
	lines := []string{m.st.title.Render(m.t("快捷键", "Keys")), ""}
	for _, kv := range [][2]string{
		{"/  Tab", m.t("在搜索和列表之间切换", "switch between search and list")},
		{"↑↓ ← →", m.t("移动，收起或展开分组", "move, collapse or expand")},
		{"↵", m.t("连接，或展开分组", "connect, or toggle a group")},
		{"a  e  x", m.t("新增、编辑、删除（分组也可以编辑和删除）", "add, edit, delete (groups too)")},
		{"i", m.t("从 alias 和 SSH 配置导入", "import aliases and SSH config")},
		{"d", m.t("诊断连不上的原因", "explain why a host cannot be reached")},
		{"r", m.t("在这台或整个分组上执行脚本、命令", "run a script or command on a host or group")},
		{"S", m.t("安装公钥，可选关闭密码登录", "install your key, optionally turn off passwords")},
		{"T", m.t("隧道（端口转发）", "tunnels (port forwards)")},
		{"p", m.t("插件", "plugins")},
		{"R", m.t("重新检查在线状态", "check again which hosts are online")},
		{"t  b  s", m.t("主题、边框、疏密", "theme, border, density")},
		{"L", m.t("切换中英文", "Chinese or English")},
	} {
		lines = append(lines, m.st.accent.Render(cell(kv[0], 11))+m.st.text.Render(kv[1]))
	}
	return append(lines, "", m.st.muted.Render(m.t("设置文件在 ", "Settings are in ")+m.paths().ConfigDir))
}
