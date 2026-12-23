package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/imdake/ssh2/internal/i18n"
)

const (
	pluginTimeout   = 10 * time.Second
	pluginMaxOutput = 256 << 10
)

// action is one menu entry of a plugin.
type action struct {
	Key     string   `toml:"key"`
	Title   string   `toml:"title"`
	TitleEn string   `toml:"title_en"`
	Scope   string   `toml:"scope"`
	Run     []string `toml:"run"`
}

// plugin is the content of a plugin.toml.
type plugin struct {
	Name    string   `toml:"name"`
	Actions []action `toml:"actions"`
	dir     string
}

// menuItem is one runnable action, or a plugin that failed to load.
type menuItem struct {
	plugin plugin
	action action
	err    error
}

// loadPlugin reads and checks a plugin.toml. It does not run anything.
func loadPlugin(dir string) (plugin, error) {
	p := plugin{dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, "plugin.toml"))
	if err != nil {
		return p, err
	}
	if _, err := toml.Decode(string(b), &p); err != nil {
		return p, err
	}
	if p.Name == "" || len(p.Actions) == 0 {
		return p, errors.New(i18n.T("缺少 name 或 [[actions]]", "name and [[actions]] are required"))
	}
	for i := range p.Actions {
		a := &p.Actions[i]
		if a.Scope == "" {
			a.Scope = "any"
		}
		if a.Title == "" || len(a.Run) == 0 || a.Run[0] == "" {
			return p, errors.New(i18n.T("[[actions]] 缺少 title 或 run", "[[actions]] need title and run"))
		}
		if a.Scope != "host" && a.Scope != "any" {
			return p, errors.New(i18n.T("scope 只能是 host 或 any", "scope must be host or any"))
		}
	}
	return p, nil
}

// pluginMenu lists the actions that apply to the selected row.
func pluginMenu(root string, onHost bool) []menuItem {
	manifests, _ := filepath.Glob(filepath.Join(root, "*", "plugin.toml"))
	var items []menuItem
	for _, f := range manifests {
		p, err := loadPlugin(filepath.Dir(f))
		if err != nil {
			p.Name = filepath.Base(p.dir)
			items = append(items, menuItem{plugin: p, err: err})
			continue
		}
		for _, a := range p.Actions {
			if onHost || a.Scope == "any" {
				items = append(items, menuItem{plugin: p, action: a})
			}
		}
	}
	return items
}

// pluginHost is the public plugin format. It must never carry a password.
type pluginHost struct {
	Name string   `json:"name"`
	Addr string   `json:"addr"`
	Port int      `json:"port"`
	User string   `json:"user"`
	Jump string   `json:"jump"`
	Tags []string `json:"tags"`
	Note string   `json:"note"`
}

// pluginInput is what a plugin gets on stdin, as JSON.
type pluginInput struct {
	Version int          `json:"version"`
	Lang    string       `json:"lang"`
	Group   string       `json:"group"`
	Hosts   []pluginHost `json:"hosts"`
}

// pluginInput describes the selected host, or every host of the selected group.
func (m *Model) pluginInput(r row) pluginInput {
	in := pluginInput{Version: 1, Lang: m.t("zh", "en"), Group: r.group, Hosts: []pluginHost{}}
	for _, h := range m.targets(r) {
		in.Hosts = append(in.Hosts, pluginHost{
			Name: h.Name, Addr: h.Addr, Port: m.db.Port(h), User: m.db.User(h), Jump: m.db.Jump(h),
			Tags: append([]string{}, h.Tags...), Note: m.db.Note(h),
		})
	}
	return in
}

type pluginDoneMsg struct {
	id     int
	output string
	err    error
}

// limitedBuffer drops everything past pluginMaxOutput.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := pluginMaxOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// pluginCommand starts the program without a shell, so host names and notes are
// never read as commands.
func pluginCommand(ctx context.Context, p plugin, a action, in pluginInput, single bool) (*exec.Cmd, error) {
	stdin, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(p.dir)
	if err != nil {
		return nil, err
	}
	name := a.Run[0]
	if strings.HasPrefix(name, "./") {
		name = filepath.Join(dir, name)
	}
	cmd := exec.CommandContext(ctx, name, a.Run[1:]...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Env = append(os.Environ(), "SSH2_LANG="+in.Lang, "SSH2_GROUP="+in.Group)
	if single && len(in.Hosts) == 1 {
		h := in.Hosts[0]
		cmd.Env = append(cmd.Env, "SSH2_HOST="+h.Name, "SSH2_ADDR="+h.Addr, "SSH2_PORT="+strconv.Itoa(h.Port),
			"SSH2_USER="+h.User, "SSH2_JUMP="+h.Jump, "SSH2_TAGS="+strings.Join(h.Tags, ","))
	}
	return cmd, nil
}

// runPlugin runs in the background and stops a plugin that takes too long.
func runPlugin(ctx context.Context, id int, p plugin, a action, in pluginInput, single bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, pluginTimeout)
		defer cancel()
		cmd, err := pluginCommand(ctx, p, a, in, single)
		if err != nil {
			return pluginDoneMsg{id: id, err: err}
		}
		var out limitedBuffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err = cmd.Run()
		if ctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf(i18n.T("运行超过 %s，已终止", "stopped after %s"), pluginTimeout)
		}
		return pluginDoneMsg{id: id, output: cleanOutput(out.String()), err: err}
	}
}

// cleanOutput keeps plugin text from moving the cursor or restyling the screen.
func cleanOutput(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimRight(s, "\n ")
}

func (m *Model) openPlugins() {
	r, ok := m.selected()
	if !ok {
		return
	}
	m.target = r
	m.menu, m.menuCur = pluginMenu(m.paths().PluginDir(), r.host != nil), 0
	m.screen = screenPlugins
}

func (m *Model) updatePlugins(k tea.KeyMsg) tea.Cmd {
	switch key := k.String(); key {
	case "up", "k":
		m.menuCur = max(0, m.menuCur-1)
	case "down", "j":
		m.menuCur = max(0, min(len(m.menu)-1, m.menuCur+1))
	case "esc", "q":
		m.screen = screenMain
	case "enter":
		return m.choosePlugin()
	default:
		for i, it := range m.menu {
			if it.err == nil && it.action.Key == key {
				m.menuCur = i
				return m.choosePlugin()
			}
		}
	}
	return nil
}

const trustFile = "trusted-plugins.json"

// folderHash covers every file, so a changed plugin asks for approval again.
func folderHash(dir string) string {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		fmt.Fprintf(sum, "%s %d\n", p, len(b))
		sum.Write(b)
		return err
	})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}

// choosePlugin asks before a plugin runs for the first time.
func (m *Model) choosePlugin() tea.Cmd {
	if m.menuCur >= len(m.menu) || m.menu[m.menuCur].err != nil {
		return nil
	}
	dir := m.menu[m.menuCur].plugin.dir
	if hash := folderHash(dir); hash == "" || m.trusted[dir] != hash {
		m.screen = screenTrust
		return nil
	}
	return m.startPlugin()
}

// updateTrust remembers the approval together with the content of the folder.
func (m *Model) updateTrust(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "y":
		dir := m.menu[m.menuCur].plugin.dir
		m.trusted[dir] = folderHash(dir)
		if err := m.paths().WriteState(trustFile, m.trusted); err != nil {
			m.notify(err.Error(), true)
		}
		return m.startPlugin()
	case "esc", "q", "n":
		m.screen = screenPlugins
	}
	return nil
}

func (m *Model) startPlugin() tea.Cmd {
	it := m.menu[m.menuCur]
	ctx, cancel := context.WithCancel(context.Background())
	m.runID++
	m.cancelRun = cancel
	m.running, m.output, m.outputErr, m.outputTop = true, "", nil, 0
	m.screen = screenOutput
	return runPlugin(ctx, m.runID, it.plugin, it.action, m.pluginInput(m.target), m.target.host != nil)
}

// pluginDone ignores the result of a run that was closed in the meantime.
func (m *Model) pluginDone(msg pluginDoneMsg) {
	if msg.id != m.runID || !m.running {
		return
	}
	m.cancelRun()
	m.running, m.output, m.outputErr = false, msg.output, msg.err
}

func (m *Model) updateOutput(k tea.KeyMsg) {
	switch k.String() {
	case "up", "k":
		m.outputTop = max(0, m.outputTop-1)
	case "down", "j":
		m.outputTop++ // clamped when drawn
	case "esc", "q", "enter":
		m.cancelRun()
		m.running = false
		m.screen = screenMain
	}
}

func (a action) label() string {
	if !i18n.Chinese && a.TitleEn != "" {
		return a.TitleEn
	}
	return a.Title
}

func (m *Model) targetLabel() string {
	if m.target.host != nil {
		return m.target.host.Name
	}
	return m.groupLabel(m.target.group)
}

// window returns the slice bounds that keep cur visible in h lines.
func window(n, cur, h int) (from, to int) {
	h = max(1, h)
	from = max(0, min(n-h, cur-h/2))
	return from, min(n, from+h)
}

func (m *Model) pluginsView() []string {
	lines := []string{m.st.title.Render(m.t("插件", "Plugins")) + m.st.muted.Render("  "+m.targetLabel()), ""}
	if len(m.menu) == 0 {
		lines = append(lines, m.st.muted.Render(m.t("没有适用的插件，插件目录：", "No matching plugin in ")+m.paths().PluginDir()))
	}
	from, to := window(len(m.menu), m.menuCur, m.h-8)
	for i := from; i < to; i++ {
		it := m.menu[i]
		mark, st := "  ", m.st.text
		if i == m.menuCur {
			mark, st = m.st.accent.Render("▌ "), m.st.title
		}
		if it.err != nil {
			lines = append(lines, mark+m.st.warn.Render("!  "+it.plugin.Name+": "+firstLine(it.err)))
			continue
		}
		lines = append(lines, mark+m.st.accent.Render(cell(it.action.Key, 3))+
			st.Render(cell(it.action.label(), 30))+" "+m.st.muted.Render(it.plugin.Name))
	}
	return append(lines, "", m.keys("↵", m.t("运行", "run"), "↑↓", m.t("选择", "select"), "Esc", m.t("返回", "back")))
}

func (m *Model) trustView() []string {
	it := m.menu[m.menuCur]
	return []string{
		m.st.title.Render(m.t("首次运行或有改动的插件 ", "New or changed plugin: ") + it.plugin.Name),
		"",
		m.field(m.t("目录", "Folder"), m.st.text.Render(it.plugin.dir)),
		m.field(m.t("命令", "Command"), m.st.text.Render(strings.Join(it.action.Run, " "))),
		m.field(m.t("会收到", "Receives"), m.st.text.Render(m.t("地址、用户、跳板、标签、备注，不含密码", "address, user, jump, tags, note; no password"))),
		"",
		m.st.warn.Render(m.t("插件能做你在终端里能做的任何事，只运行信任的插件", "A plugin can do anything you can. Run only what you trust")),
		"",
		m.keys("y", m.t("信任并运行", "trust and run"), "Esc", m.t("取消", "cancel")),
	}
}

func (m *Model) outputView() []string {
	it := m.menu[m.menuCur]
	lines := []string{m.st.title.Render(it.action.label()) + m.st.muted.Render("  "+m.targetLabel()), ""}
	var body []string
	switch {
	case m.running:
		body = []string{m.st.muted.Render(m.t("运行中…", "Running…"))}
	case m.output == "" && m.outputErr == nil:
		body = []string{m.st.muted.Render(m.t("完成，没有输出", "Done, no output"))}
	case m.output != "":
		for _, l := range strings.Split(ansi.Hardwrap(m.output, max(1, m.dialogWidth()-6), true), "\n") {
			body = append(body, m.st.text.Render(l))
		}
	}
	if m.outputErr != nil {
		body = append(body, m.st.danger.Render(m.t("运行失败：", "Failed: ")+firstLine(m.outputErr)))
	}
	h := max(1, m.h-8)
	m.outputTop = max(0, min(m.outputTop, len(body)-h))
	lines = append(lines, body[m.outputTop:min(len(body), m.outputTop+h)]...)
	return append(lines, "", m.keys("↑↓", m.t("滚动", "scroll"), "Esc", m.t("返回", "back")))
}

// firstLine shortens an error for places with a single line.
func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
