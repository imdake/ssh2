// Package store keeps hosts and groups as standard SSH config files, one per
// group, so ssh, scp and rsync understand them without ssh2.
package store

import (
	"errors"
	"fmt"
	"os/user"
	"slices"
	"strconv"
	"strings"

	"github.com/imdake/ssh2/internal/i18n"
)

const (
	AuthKey      = "key"
	AuthPassword = "password"
	// NoJump overrides the jump host of the group.
	NoJump = "none"
	// Ungrouped is the internal name; the UI shows a translated label.
	Ungrouped = ""
)

// Host leaves User, Port and Jump empty when the value comes from its group.
type Host struct {
	// ID never changes, even when the host is renamed. It is written as
	// HostKeyAlias, and passwords are stored under it.
	ID               string
	Name, Group      string
	User, Addr, Jump string
	Port             int
	Key              string
	Tags             []string
	Auth             string
	Note             string
	// Extra holds SSH options and comments that ssh2 keeps but does not edit.
	Extra    []string
	comments []string
}

// Group holds the settings that its hosts share. Each host can override them.
type Group struct {
	Name, User, Jump, Note string
	Port                   int
	Extra                  []string
	// ReadOnly explains why ssh2 will not rewrite the file.
	ReadOnly string
}

// DB is the content of all group files.
type DB struct {
	Groups []*Group
	Hosts  []*Host
}

// Host finds a host by its exact name, or returns nil.
func (db *DB) Host(name string) *Host {
	for _, h := range db.Hosts {
		if h.Name == name {
			return h
		}
	}
	return nil
}

// HostByID finds a host by the ID that survives a rename, or returns nil.
func (db *DB) HostByID(id string) *Host {
	for _, h := range db.Hosts {
		if strings.EqualFold(h.ID, id) {
			return h
		}
	}
	return nil
}

// Group never returns nil.
func (db *DB) Group(name string) *Group {
	for _, g := range db.Groups {
		if g.Name == name {
			return g
		}
	}
	return &Group{Name: name}
}

func (db *DB) HasGroup(name string) bool {
	return slices.ContainsFunc(db.Groups, func(g *Group) bool { return g.Name == name })
}

// EnsureGroup returns the group, creating it before the ungrouped section.
func (db *DB) EnsureGroup(name string) *Group {
	if db.HasGroup(name) {
		return db.Group(name)
	}
	g := &Group{Name: name}
	db.Groups = append(db.Groups, g)
	sortGroups(db.Groups)
	return g
}

// Members lists the hosts of a group in file order.
func (db *DB) Members(group string) []*Host {
	var hs []*Host
	for _, h := range db.Hosts {
		if h.Group == group {
			hs = append(hs, h)
		}
	}
	return hs
}

// User is the own user name or the one of the group. It can be empty.
func (db *DB) User(h *Host) string {
	if h.User != "" {
		return h.User
	}
	return db.Group(h.Group).User
}

// LoginUser is the name the server sees.
func (db *DB) LoginUser(h *Host) string {
	if u := db.User(h); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// Port is the own port, the one of the group, or 22.
func (db *DB) Port(h *Host) int {
	if h.Port != 0 {
		return h.Port
	}
	if p := db.Group(h.Group).Port; p != 0 {
		return p
	}
	return 22
}

// Jump returns "" for a direct connection.
func (db *DB) Jump(h *Host) string {
	j := h.Jump
	if j == "" {
		j = db.Group(h.Group).Jump
	}
	if j == NoJump || slices.Contains(strings.Split(j, ","), h.Name) {
		return ""
	}
	return j
}

// Hops lists the managed jump hosts in connection order.
func (db *DB) Hops(h *Host) []*Host {
	var hops []*Host
	seen := map[*Host]bool{h: true}
	var walk func(*Host)
	walk = func(h *Host) {
		for _, name := range strings.Split(db.Jump(h), ",") {
			if hop := db.Host(name); hop != nil && !seen[hop] {
				seen[hop] = true
				walk(hop)
				hops = append(hops, hop)
			}
		}
	}
	walk(h)
	return hops
}

// Note is the own note or the one of the group.
func (db *DB) Note(h *Host) string {
	if h.Note != "" {
		return h.Note
	}
	return db.Group(h.Group).Note
}

// Add checks the name and gives the host an ID.
func (db *DB) Add(h *Host) error {
	if err := CheckName(h.Name); err != nil {
		return err
	}
	if db.Host(h.Name) != nil {
		return errors.New(i18n.T("名称已存在：", "Name already exists: ") + h.Name)
	}
	if h.ID == "" {
		h.ID = db.newID(h.Name)
	}
	if h.Auth == "" {
		h.Auth = AuthKey
	}
	db.EnsureGroup(h.Group)
	db.Hosts = append(db.Hosts, h)
	return nil
}

// newID never returns an ID in use, even if a renamed host still has the old
// name as its ID. A new host must not get the password of another one.
func (db *DB) newID(name string) string {
	id := strings.ToLower(name)
	for n := 2; db.HostByID(id) != nil; n++ {
		id = strings.ToLower(name) + "-" + strconv.Itoa(n)
	}
	return id
}

// Rename also updates every jump setting that mentions the host.
func (db *DB) Rename(h *Host, name string) error {
	if name == h.Name {
		return nil
	}
	if err := CheckName(name); err != nil {
		return err
	}
	if db.Host(name) != nil {
		return errors.New(i18n.T("名称已存在：", "Name already exists: ") + name)
	}
	swap := func(jump string) string {
		hops := strings.Split(jump, ",")
		for i := range hops {
			if hops[i] == h.Name {
				hops[i] = name
			}
		}
		return strings.Join(hops, ",")
	}
	for _, other := range db.Hosts {
		other.Jump = swap(other.Jump)
	}
	for _, g := range db.Groups {
		g.Jump = swap(g.Jump)
	}
	h.Name = name
	return nil
}

// UsedAsJump names the hosts and groups that connect through name.
func (db *DB) UsedAsJump(name string) []string {
	var by []string
	uses := func(jump string) bool { return slices.Contains(strings.Split(jump, ","), name) }
	for _, h := range db.Hosts {
		if uses(h.Jump) {
			by = append(by, h.Name)
		}
	}
	for _, g := range db.Groups {
		if uses(g.Jump) {
			by = append(by, i18n.T("分组 ", "group ")+g.Name)
		}
	}
	return by
}

func (db *DB) Remove(h *Host) {
	db.Hosts = slices.DeleteFunc(db.Hosts, func(o *Host) bool { return o == h })
}

// RenameGroup moves the hosts along. The old file is removed when saving.
func (db *DB) RenameGroup(old, name string) error {
	if old == name {
		return nil
	}
	if err := CheckGroup(name); err != nil {
		return err
	}
	if old == Ungrouped || !db.HasGroup(old) {
		return errors.New(i18n.T("没有这个分组：", "No such group: ") + old)
	}
	if db.HasGroup(name) {
		return errors.New(i18n.T("分组已存在：", "Group already exists: ") + name)
	}
	for _, h := range db.Members(old) {
		h.Group = name
	}
	db.Group(old).Name = name
	sortGroups(db.Groups)
	return nil
}

// DissolveGroup moves the hosts to ungrouped and copies the shared settings
// into each of them, so they keep connecting the same way.
func (db *DB) DissolveGroup(name string) {
	g := db.Group(name)
	for _, h := range db.Members(name) {
		h.User, h.Note = db.User(h), db.Note(h)
		if p := db.Port(h); p != 22 {
			h.Port = p
		}
		h.Jump = db.Jump(h)
		h.Extra = append(h.Extra, g.Extra...)
	}
	for _, h := range db.Members(name) {
		h.Group = Ungrouped
	}
	db.EnsureGroup(Ungrouped)
	db.dropGroup(name)
}

// DeleteGroup removes the group together with its hosts.
func (db *DB) DeleteGroup(name string) {
	db.Hosts = slices.DeleteFunc(db.Hosts, func(h *Host) bool { return h.Group == name })
	db.dropGroup(name)
}

func (db *DB) dropGroup(name string) {
	db.Groups = slices.DeleteFunc(db.Groups, func(g *Group) bool { return g.Name == name })
}

// Reserved are subcommand names. A host with such a name could not be opened
// with "ssh2 <name>".
var Reserved []string

const badNameChars = " \t\r\n/:@*?!#\"'\\,%$`=;&|<>(){}[]~^"

// validName keeps names safe as a file name and as a word in a shell. Names
// are checked when they are typed and when a file is read, because the file may
// come from another computer.
func validName(name string) bool {
	return name != "" && name != NoJump && !strings.HasPrefix(name, "-") &&
		!strings.ContainsAny(name, badNameChars) && !strings.ContainsFunc(name, unprintable)
}

// CheckName keeps names usable in ssh, scp and the config file.
func CheckName(name string) error {
	if !validName(name) {
		return errors.New(i18n.T("名称不能为空，也不能包含空格、/、: 等符号", "Name is required and cannot contain spaces, /, : or similar"))
	}
	if slices.Contains(Reserved, name) {
		return errors.New(i18n.T("这个名称是 ssh2 的命令，请换一个：", "That name is an ssh2 command, pick another: ") + name)
	}
	return nil
}

// CheckGroup is stricter than CheckName, because the name becomes a file name
// and names with _ are used by ssh2 itself.
func CheckGroup(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") ||
		strings.ContainsAny(name, badNameChars) || strings.ContainsFunc(name, unprintable) {
		return errors.New(i18n.T("分组名不能为空，不能以 _ 或 . 开头，也不能包含空格、/ 等符号", "Group name is required, cannot start with _ or . and cannot contain spaces or /"))
	}
	return nil
}

// CheckValue rejects text that would break out of its config line.
func CheckValue(label, v string) error {
	if strings.HasPrefix(v, "-") || strings.ContainsAny(v, " \t\r\n\"'#\\`$;&|<>(){}") || strings.ContainsFunc(v, unprintable) {
		return fmt.Errorf(i18n.T("%s包含不支持的符号", "%s contains unsupported characters"), label)
	}
	return nil
}

// CheckJump checks a list such as "gate,user@host:22". ssh passes ProxyJump to
// a shell, and older versions such as 9.2 run commands that are hidden in it.
func CheckJump(v string) error {
	label := i18n.T("跳板", "Jump")
	for _, hop := range strings.Split(v, ",") {
		if err := CheckValue(label, hop); err != nil {
			return err
		}
		if strings.ContainsAny(hop, "%*?!~^=") {
			return fmt.Errorf(i18n.T("%s包含不支持的符号", "%s contains unsupported characters"), label)
		}
	}
	return nil
}

// validate runs before every save, whichever way the data was changed.
func (db *DB) validate() error {
	names, ids := map[string]bool{}, map[string]bool{}
	for _, h := range db.Hosts {
		if names[h.Name] {
			return errors.New(i18n.T("名称重复：", "Duplicate name: ") + h.Name)
		}
		id := strings.ToLower(h.ID)
		if id != "" && ids[id] {
			return errors.New(i18n.T("HostKeyAlias 重复：", "Duplicate HostKeyAlias: ") + h.ID)
		}
		names[h.Name], ids[id] = true, true
		if h.Group != Ungrouped {
			if err := CheckGroup(h.Group); err != nil {
				return err
			}
		}
		for label, v := range map[string]string{
			i18n.T("用户", "User"): h.User, i18n.T("地址", "Address"): h.Addr,
		} {
			if err := CheckValue(label, v); err != nil {
				return fmt.Errorf("%s: %w", h.Name, err)
			}
		}
		if err := CheckJump(h.Jump); err != nil {
			return fmt.Errorf("%s: %w", h.Name, err)
		}
		if strings.ContainsAny(h.Key, "\"\r\n") {
			return fmt.Errorf("%s: %s", h.Name, i18n.T("密钥路径包含不支持的符号", "key path contains unsupported characters"))
		}
	}
	files := map[string]string{} // macOS treats Lab.conf and lab.conf as one file
	for _, g := range db.Groups {
		if other, ok := files[strings.ToLower(g.Name)]; ok {
			return errors.New(i18n.T("分组名只有大小写不同：", "Group names differ only in case: ") + other + ", " + g.Name)
		}
		files[strings.ToLower(g.Name)] = g.Name
		if err := CheckValue(i18n.T("用户", "User"), g.User); err != nil {
			return fmt.Errorf("%s: %w", g.Name, err)
		}
		if err := CheckJump(g.Jump); err != nil {
			return fmt.Errorf("%s: %w", g.Name, err)
		}
	}
	return nil
}

// sortGroups orders by name and puts the ungrouped hosts last.
func sortGroups(gs []*Group) {
	slices.SortStableFunc(gs, func(a, b *Group) int {
		if (a.Name == Ungrouped) != (b.Name == Ungrouped) {
			if a.Name == Ungrouped {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// ParseAddr reads [user@]host[:port]. Port 0 means the default.
func ParseAddr(s string) (user, host string, port int, err error) {
	bad := errors.New(i18n.T("地址格式应为 用户@主机:端口", "Address must look like user@host:port"))
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "@"); i >= 0 {
		user, s = s[:i], s[i+1:]
		if user == "" {
			return "", "", 0, bad
		}
	}
	host = s
	p := ""
	if strings.HasPrefix(s, "[") {
		h, rest, ok := strings.Cut(s[1:], "]")
		if !ok || (rest != "" && !strings.HasPrefix(rest, ":")) {
			return "", "", 0, bad
		}
		host, p = h, strings.TrimPrefix(rest, ":")
	} else if strings.Count(s, ":") == 1 {
		host, p, _ = strings.Cut(s, ":")
		if p == "" {
			return "", "", 0, bad
		}
	}
	if p != "" {
		if port, err = ParsePort(p); err != nil {
			return "", "", 0, bad
		}
	}
	if host == "" || strings.HasPrefix(user, "-") || strings.Contains(host, "/") ||
		CheckValue("", host) != nil || CheckValue("", user) != nil {
		return "", "", 0, bad
	}
	return user, host, port, nil
}

// FormatAddr is the reverse of ParseAddr. An IPv6 address with a port needs
// brackets, or the port would be read as part of the address.
func FormatAddr(user, host string, port int) string {
	if port != 0 {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		host += ":" + strconv.Itoa(port)
	}
	if user != "" {
		host = user + "@" + host
	}
	return host
}

// ParsePort reads a port number from 1 to 65535.
func ParsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New(i18n.T("端口应为 1 到 65535", "Port must be between 1 and 65535"))
	}
	return n, nil
}

// SplitTags accepts spaces and Chinese or English commas, and drops duplicates.
func SplitTags(s string) []string {
	var tags []string
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\t' || r == '\n' }) {
		if !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	return tags
}

// HasTags tells whether the host has all of the tags.
func (h *Host) HasTags(tags []string) bool {
	for _, t := range tags {
		if !slices.Contains(h.Tags, t) {
			return false
		}
	}
	return true
}

// Matches tells whether every word of the query occurs somewhere in the host.
func (h *Host) Matches(query string) bool {
	text := strings.ToLower(strings.Join([]string{
		h.Name, h.Group, h.User, h.Addr, h.Note, strings.Join(h.Tags, " "),
	}, " "))
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

// AddOption puts "+a,b" style options into Extra, joining an existing line.
func (h *Host) AddOption(key, value string) {
	for i, l := range h.Extra {
		k, v := splitOption(l)
		if !strings.EqualFold(k, key) {
			continue
		}
		if strings.HasPrefix(v, "+") && strings.HasPrefix(value, "+") {
			have := strings.Split(v[1:], ",")
			for _, a := range strings.Split(value[1:], ",") {
				if !slices.Contains(have, a) {
					have = append(have, a)
				}
			}
			value = "+" + strings.Join(have, ",")
		}
		h.Extra[i] = key + " " + value
		return
	}
	h.Extra = append(h.Extra, key+" "+value)
}
