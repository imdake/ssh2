// Package ui is the terminal interface.
package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/imdake/ssh2/internal/cli"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/settings"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

// focus says where keys go on the main screen.
type focus int

const (
	focusSearch focus = iota
	focusList
)

// screen is the dialog on top of the list, or the list itself.
type screen int

const (
	screenMain screen = iota
	screenInstall
	screenForm
	screenDelete
	screenDoctor
	screenHelp
	screenTheme
	screenPlugins
	screenTrust
	screenOutput
	screenTunnels
)

// row is a group header when host is nil.
type row struct {
	group string
	host  *store.Host
}

// Options are what New needs. Dark is the background of the terminal.
type Options struct {
	App  *cli.App
	Dark bool
}

// Model is the state of the interface. Only Update and what it calls may change
// it; background work sends its result back as a message.
type Model struct {
	app       *cli.App
	opts      Options
	w, h      int
	db        *store.DB
	dbStamp   string
	status    map[string]sshx.Status
	history   map[string]int64
	saved     map[string]bool // host IDs with a password in the keychain
	collapsed map[string]bool
	rows      []row
	cur       int

	search textinput.Model
	focus  focus
	screen screen
	form   *form

	doctor     *sshx.Report // nil while the check is running
	doctorName string

	tunnels   []sshx.Tunnel
	states    map[string]sshx.TunnelState
	tunnelCur int
	busy      bool

	cfg      Config
	cfgStamp string
	dark     bool
	st       styles
	picker   *picker

	target    row
	menu      []menuItem
	menuCur   int
	trusted   map[string]string // plugin folder to content hash
	runID     int
	running   bool
	cancelRun func()
	output    string
	outputErr error
	outputTop int

	toast    string
	toastBad bool
}

// Run opens the interface.
func Run(app *cli.App) error {
	if err := settings.Prepare(app.Client.Store.Paths, app.Assets); err != nil {
		return err
	}
	m := New(Options{App: app, Dark: lipgloss.HasDarkBackground()})
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// New prepares the interface without touching the terminal, which tests rely on.
func New(o Options) *Model {
	m := &Model{app: o.App, opts: o, w: 80, h: 24, dark: o.Dark, db: &store.DB{}, cfg: defaultConfig(),
		collapsed: map[string]bool{}, trusted: map[string]string{}, status: map[string]sshx.Status{}, saved: map[string]bool{}}
	m.search = textinput.New()
	m.search.Prompt = ""
	m.search.Focus()
	m.paths().ReadState(trustFile, &m.trusted)
	m.applyConfig()
	m.reloadConfig()
	m.reload("")
	if !m.app.Client.Store.Installed() {
		m.screen = screenInstall
	}
	return m
}

func (m *Model) paths() store.Paths { return m.app.Client.Store.Paths }

func (m *Model) t(zh, en string) string { return i18n.T(zh, en) }

type (
	tickMsg     struct{}
	statusMsg   map[string]sshx.Status
	savedMsg    map[string]bool
	doctorMsg   *sshx.Report
	execDoneMsg struct {
		connect bool
		err     error
	}
	tunnelMsg struct {
		states map[string]sshx.TunnelState
		err    error
	}
)

// tick drives the check for files that changed outside the interface.
func tick() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink, tick(), m.checkSaved()}
	if m.app.Settings.CheckStatus {
		cmds = append(cmds, m.checkStatus(false))
	}
	return tea.Batch(cmds...)
}

// checkStatus tests in the background which hosts are online.
func (m *Model) checkStatus(force bool) tea.Cmd {
	db, c := m.db, m.app.Client
	return func() tea.Msg { return statusMsg(c.CheckStatus(db, force)) }
}

// checkSaved asks the keychain which passwords exist, without reading them.
func (m *Model) checkSaved() tea.Cmd {
	secrets := m.app.Client.Secrets
	var ids []string
	for _, h := range m.db.Hosts {
		if h.Auth == store.AuthPassword {
			ids = append(ids, h.ID)
		}
	}
	return func() tea.Msg {
		found := savedMsg{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				has := secrets.Has(id)
				<-slots
				mu.Lock()
				found[id] = has
				mu.Unlock()
			}()
		}
		wg.Wait()
		return found
	}
}

// exec leaves the interface, runs an ssh2 command in the terminal and returns.
func (m *Model) exec(args ...string) tea.Cmd {
	self, err := os.Executable()
	if err != nil {
		m.notify(err.Error(), true)
		return nil
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), cli.EnvTUI+"=1", "SSH2_LANG="+m.t("zh", "en"))
	connect := args[0] == "connect"
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return execDoneMsg{connect, err} })
}

// reload reads the host files again and keeps the cursor on the same host.
func (m *Model) reload(keepID string) {
	if keepID == "" {
		if r, ok := m.selected(); ok && r.host != nil {
			keepID = r.host.ID
		}
	}
	m.dbStamp = m.app.Client.Store.Stamp()
	db, err := m.app.Client.Store.Load()
	if err != nil {
		m.notify(err.Error(), true)
		return
	}
	m.db = db
	m.history = m.app.Client.History()
	m.rebuild(db.HostByID(keepID))
}

// reloadConfig keeps the previous look when the file is missing or invalid.
func (m *Model) reloadConfig() {
	path := m.paths().ThemeFile()
	stamp := configStamp(path)
	if stamp == "" || stamp == m.cfgStamp || m.screen == screenTheme {
		return
	}
	first := m.cfgStamp == ""
	m.cfgStamp = stamp
	c, err := m.loadTheme("")
	if err != nil {
		m.notify(m.t("主题文件有误，沿用之前的样式：", "Theme file ignored: ")+firstLine(err), true)
		return
	}
	m.cfg = c
	m.applyConfig()
	if !first {
		m.notify(m.t("主题已更新", "Theme reloaded"), false)
	}
}

func (m *Model) loadTheme(name string) (Config, error) {
	return loadConfigAs(m.paths().ThemeFile(), name, m.app.Assets)
}

func (m *Model) applyConfig() {
	switch m.cfg.Mode {
	case "dark":
		m.dark = true
	case "light":
		m.dark = false
	default:
		m.dark = m.opts.Dark
	}
	m.restyle()
}

func (m *Model) restyle() {
	m.st = newStyles(m.cfg, m.dark)
	m.search.TextStyle = m.st.text
	m.search.PlaceholderStyle = m.st.muted
	m.search.Cursor.Style = m.st.accent
	m.search.Placeholder = m.t("搜索名称、IP、标签", "Search name, IP or tag")
	if m.form != nil {
		m.form.restyle(m.st)
	}
}

// notify shows a message in the footer until the next key.
func (m *Model) notify(s string, bad bool) {
	m.toast, m.toastBad = strings.ReplaceAll(s, "\n", " "), bad
}

func (m *Model) groupLabel(name string) string {
	if name == store.Ungrouped {
		return m.t("未分组", "Ungrouped")
	}
	return store.Clean(name)
}

// rebuild recomputes the visible rows and puts the cursor on keep, or on the
// first host when keep is not visible.
func (m *Model) rebuild(keep *store.Host) {
	q := m.search.Value()
	m.rows = m.rows[:0]
	for _, g := range m.db.Groups {
		var hs []*store.Host
		for _, h := range m.db.Members(g.Name) {
			if h.Matches(q) {
				hs = append(hs, h)
			}
		}
		if len(hs) == 0 && (q != "" || g.Name == store.Ungrouped) {
			continue
		}
		m.rows = append(m.rows, row{group: g.Name})
		if m.collapsed[g.Name] && q == "" {
			continue
		}
		for _, h := range hs {
			m.rows = append(m.rows, row{group: g.Name, host: h})
		}
	}
	m.cur = 0
	firstHost := -1
	for i, r := range m.rows {
		if r.host == nil {
			continue
		}
		if firstHost < 0 {
			firstHost = i
		}
		if keep != nil && r.host == keep {
			m.cur = i
			return
		}
	}
	if firstHost >= 0 {
		m.cur = firstHost
	}
}

func (m *Model) selected() (row, bool) {
	if m.cur < 0 || m.cur >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.cur], true
}

// targets are the selected host, or every host of the selected group.
func (m *Model) targets(r row) []*store.Host {
	if r.host != nil {
		return []*store.Host{r.host}
	}
	return m.db.Members(r.group)
}

func (m *Model) move(d int) {
	m.cur = max(0, min(len(m.rows)-1, m.cur+d))
}

func (m *Model) selectGroup(name string) {
	for i, r := range m.rows {
		if r.host == nil && r.group == name {
			m.cur = i
		}
	}
}

// setCollapsed does nothing during a search, where all groups are open.
func (m *Model) setCollapsed(name string, v bool) {
	if m.search.Value() != "" {
		return
	}
	m.collapsed[name] = v
	m.rebuild(nil)
	m.selectGroup(name)
}

func (m *Model) setFocus(f focus) tea.Cmd {
	m.focus = f
	if f == focusSearch {
		return m.search.Focus()
	}
	m.search.Blur()
	return nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.reloadConfig()
		if m.screen != screenForm && m.app.Client.Store.Stamp() != m.dbStamp {
			m.reload("")
			return m, tea.Batch(tick(), m.checkSaved())
		}
		return m, tick()
	case statusMsg:
		m.status = msg
		return m, nil
	case savedMsg:
		m.saved = msg
		return m, nil
	case doctorMsg:
		if m.screen == screenDoctor && msg.Host == m.doctorName {
			m.doctor = msg
		}
		if h := m.db.Host(msg.Host); h != nil {
			m.status[h.ID] = sshx.Status{Online: msg.Reachable, At: time.Now().Unix()}
		}
		return m, nil
	case execDoneMsg:
		if msg.connect && m.app.Settings.AfterSession == "exit" {
			return m, tea.Quit
		}
		m.reload("")
		return m, m.checkSaved()
	case tunnelMsg:
		m.busy = false
		m.states = msg.states
		if msg.err != nil {
			m.notify(firstLine(msg.err), true)
		}
		return m, nil
	case pluginDoneMsg:
		m.pluginDone(msg)
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		m.toast = ""
		return m, m.updateKey(msg)
	}
	var cmd tea.Cmd
	if m.screen == screenForm {
		cmd = m.form.forward(msg)
	} else {
		m.search, cmd = m.search.Update(msg)
	}
	return m, cmd
}

// updateKey sends a key to the screen that is open.
func (m *Model) updateKey(k tea.KeyMsg) tea.Cmd {
	switch m.screen {
	case screenInstall:
		return m.updateInstall(k)
	case screenForm:
		return m.updateForm(k)
	case screenDelete:
		return m.updateDelete(k)
	case screenDoctor:
		return m.updateDoctor(k)
	case screenHelp:
		m.screen = screenMain
		return nil
	case screenTheme:
		m.updatePicker(k)
		return nil
	case screenPlugins:
		return m.updatePlugins(k)
	case screenTrust:
		return m.updateTrust(k)
	case screenOutput:
		m.updateOutput(k)
		return nil
	case screenTunnels:
		return m.updateTunnels(k)
	}
	if m.focus == focusSearch {
		return m.updateSearch(k)
	}
	return m.updateList(k)
}

func (m *Model) updateSearch(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "up", "ctrl+p":
		m.move(-1)
	case "down", "ctrl+n":
		m.move(1)
	case "enter":
		return m.open()
	case "tab":
		return m.setFocus(focusList)
	case "esc":
		if m.search.Value() == "" {
			return m.setFocus(focusList)
		}
		m.search.SetValue("")
		m.rebuild(nil)
	default:
		before := m.search.Value()
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(k)
		if m.search.Value() != before {
			m.rebuild(nil)
		}
		return cmd
	}
	return nil
}

func (m *Model) updateList(k tea.KeyMsg) tea.Cmd {
	r, ok := m.selected()
	key := k.String()
	if strings.Contains("aeimxrST", key) && !m.app.Client.Store.Installed() {
		m.screen = screenInstall
		return nil
	}
	switch key {
	case "q":
		return tea.Quit
	case "/", "tab":
		return m.setFocus(focusSearch)
	case "esc":
		if m.search.Value() != "" {
			m.search.SetValue("")
			m.rebuild(r.host)
		}
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "home", "g":
		m.cur = 0
	case "end", "G":
		m.move(len(m.rows))
	case "left", "h":
		if ok {
			m.setCollapsed(r.group, true)
		}
	case "right", "l":
		if ok && r.host == nil {
			m.setCollapsed(r.group, false)
		}
	case "enter":
		return m.open()
	case "a":
		return m.showForm(m.hostForm(nil, r.group))
	case "e":
		switch {
		case !ok:
		case r.host != nil:
			return m.showForm(m.hostForm(r.host, r.group))
		case r.group == store.Ungrouped:
			m.notify(m.t("未分组没有共用设置", "Ungrouped hosts share no settings"), true)
		default:
			return m.showForm(m.groupForm(m.db.Group(r.group)))
		}
	case "x":
		if ok && (r.host != nil || r.group != store.Ungrouped) {
			m.target, m.screen = r, screenDelete
		}
	case "d":
		if r.host != nil {
			return m.diagnose(r.host.Name)
		}
	case "r":
		if ok && len(m.targets(r)) > 0 {
			return m.showForm(m.runForm(r))
		}
	case "S":
		if ok && len(m.targets(r)) > 0 {
			return m.showForm(m.setupForm(r))
		}
	case "T":
		m.target, m.tunnelCur = r, 0
		m.screen = screenTunnels
		return m.loadTunnels()
	case "i":
		return m.exec("import")
	case "R":
		m.notify(m.t("正在检查在线状态…", "Checking hosts…"), false)
		return m.checkStatus(true)
	case "p":
		m.openPlugins()
	case "t":
		m.openPicker()
	case "b":
		m.cfg.Border = next(m.cfg.Border, "line", "rounded", "none")
		m.notify("border = "+m.cfg.Border, false)
	case "s":
		m.cfg.Density = next(m.cfg.Density, "compact", "comfortable")
		m.notify("density = "+m.cfg.Density, false)
	case "L":
		i18n.Chinese = !i18n.Chinese
		m.restyle()
		if err := settings.SetLanguage(m.paths(), m.t("zh", "en")); err != nil {
			m.notify(m.t("语言没有保存，只在本次有效：", "Language not saved, this session only: ")+firstLine(err), true)
		}
	case "?":
		m.screen = screenHelp
	}
	return nil
}

func (m *Model) updateInstall(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "y", "enter":
		if err := m.app.Client.Store.Install(); err != nil {
			m.notify(err.Error(), true)
		} else {
			m.notify(m.t("设置完成。按 Tab 再按 a 新增，或按 i 导入现有机器", "Done. Press Tab, then a to add a host or i to import"), false)
		}
		m.screen = screenMain
		m.reload("")
		return m.setFocus(focusList)
	case "esc", "n", "q":
		m.screen = screenMain
	}
	return nil
}

// updateDelete uses different keys for hosts and groups, so that a habit cannot
// delete a whole group.
func (m *Model) updateDelete(k tea.KeyMsg) tea.Cmd {
	c := m.app.Client
	hosts := m.targets(m.target)
	ids := []string{}
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	var change func(*store.DB)
	forget := false
	key := k.String()
	switch {
	case key == "esc" || key == "q" || key == "n":
		m.screen = screenMain
		return nil
	case m.target.host != nil && key == "y":
		forget = true
		change = func(db *store.DB) {
			if h := db.HostByID(ids[0]); h != nil {
				db.Remove(h)
			}
		}
	case m.target.host == nil && key == "m":
		change = func(db *store.DB) { db.DissolveGroup(m.target.group) }
	case m.target.host == nil && key == "D":
		forget = true
		change = func(db *store.DB) { db.DeleteGroup(m.target.group) }
	default:
		return nil
	}
	m.screen = screenMain
	if err := c.Store.Update(func(db *store.DB) error { change(db); return nil }); err != nil {
		m.notify(err.Error(), true)
		return nil
	}
	m.notify(m.t("已删除", "Deleted"), false)
	if forget {
		for _, id := range ids {
			if err := c.Forget(id); err != nil {
				m.notify(err.Error(), true)
			}
		}
	}
	at := m.cur
	m.reload("")
	m.cur = max(0, min(at, len(m.rows)-1))
	return nil
}

// diagnose opens the doctor screen and starts the check in the background.
func (m *Model) diagnose(name string) tea.Cmd {
	m.screen, m.doctorName, m.doctor = screenDoctor, name, nil
	c := m.app.Client
	return func() tea.Msg { return doctorMsg(c.Diagnose(context.Background(), name)) }
}

func (m *Model) updateDoctor(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "y":
		if m.doctor == nil || m.doctor.Fix == nil {
			return nil
		}
		fix := m.doctor.Fix
		if err := m.app.Client.Apply(fix); err != nil {
			m.screen = screenMain
			m.notify(err.Error(), true)
			return nil
		}
		m.reload("")
		if fix.ForgetKey {
			m.screen = screenMain
			m.notify(m.t("旧指纹已删除，下次连接请核对新指纹", "Old key removed. Verify the new one at the next login"), false)
			return nil
		}
		return m.diagnose(m.doctorName) // prove that the fix works
	case "enter":
		if m.doctor != nil {
			m.screen = screenMain
			return m.exec("connect", m.doctorName)
		}
	case "esc", "q":
		m.screen = screenMain
	}
	return nil
}

func (m *Model) loadTunnels() tea.Cmd {
	ts, err := m.app.Client.Tunnels()
	if err != nil {
		m.notify(err.Error(), true)
	}
	m.tunnels = ts
	m.tunnelCur = max(0, min(m.tunnelCur, len(ts)-1))
	return m.tunnelStates(nil)
}

// tunnelStates runs work in the background and then reads all states.
func (m *Model) tunnelStates(work func() error) tea.Cmd {
	c, ts := m.app.Client, slices.Clone(m.tunnels)
	return func() tea.Msg {
		var err error
		if work != nil {
			err = work()
		}
		states := map[string]sshx.TunnelState{}
		for _, t := range ts {
			states[t.Name] = c.TunnelState(t.Name)
		}
		return tunnelMsg{states, err}
	}
}

func (m *Model) updateTunnels(k tea.KeyMsg) tea.Cmd {
	c := m.app.Client
	var cur sshx.Tunnel
	if m.tunnelCur < len(m.tunnels) {
		cur = m.tunnels[m.tunnelCur]
	}
	switch k.String() {
	case "up", "k":
		m.tunnelCur = max(0, m.tunnelCur-1)
	case "down", "j":
		m.tunnelCur = max(0, min(len(m.tunnels)-1, m.tunnelCur+1))
	case "a":
		if m.target.host == nil {
			m.notify(m.t("请先在列表里选中一台机器，再按 T 新增隧道", "Select a host in the list first, then press T"), true)
			return nil
		}
		return m.showForm(m.tunnelForm(m.target.host))
	case "enter", " ":
		if cur.Name == "" || m.busy {
			return nil
		}
		m.busy = true
		on := m.states[cur.Name].State == sshx.TunnelUp || m.states[cur.Name].State == sshx.TunnelConnecting
		return m.tunnelStates(func() error {
			if on {
				return c.StopTunnel(cur.Name)
			}
			_, err := c.StartTunnel(cur.Name)
			return err
		})
	case "x":
		if cur.Name == "" || m.busy {
			return nil
		}
		if err := c.RemoveTunnel(cur.Name); err != nil {
			m.notify(err.Error(), true)
			return nil
		}
		m.notify(m.t("已删除隧道 ", "Deleted tunnel ")+cur.Name, false)
		return m.loadTunnels()
	case "esc", "q":
		m.screen = screenMain
	}
	return nil
}

// open connects to a host or toggles a group.
func (m *Model) open() tea.Cmd {
	r, ok := m.selected()
	if !ok {
		return nil
	}
	if r.host == nil {
		m.setCollapsed(r.group, !m.collapsed[r.group])
		return nil
	}
	return m.exec("connect", r.host.Name)
}

// last is a short relative time.
func (m *Model) last(h *store.Host) string {
	ts, ok := m.history[h.ID]
	if !ok {
		return ""
	}
	d := time.Since(time.Unix(ts, 0))
	switch {
	case d < time.Minute:
		return m.t("刚刚", "now")
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// next returns the value after cur and starts over at the end.
func next(cur string, all ...string) string {
	for i, v := range all {
		if v == cur {
			return all[(i+1)%len(all)]
		}
	}
	return all[0]
}
