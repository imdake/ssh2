package store

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/imdake/ssh2/internal/i18n"
)

const (
	fileHeader    = "# Managed by ssh2, safe to edit by hand. Passwords are in the system keychain, not here."
	ungroupedFile = "_ungrouped.conf"
	localFile     = "_local.conf"
	// Password first, so a long list of keys cannot use up the login attempts.
	passwordFirst = "password,keyboard-interactive,publickey"
)

// fileName is the reverse of the group name that parseFile derives.
func fileName(group string) string {
	if group == Ungrouped {
		return ungroupedFile
	}
	return group + ".conf"
}

// splitOption reads "Key value" and "Key=value".
func splitOption(line string) (key, value string) {
	line = strings.TrimSpace(line)
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return line, ""
	}
	key = line[:i]
	value = strings.TrimSpace(line[i:])
	value = strings.TrimSpace(strings.TrimPrefix(value, "="))
	if len(value) >= 2 && value[0] == '"' && strings.Count(value, `"`) == 2 && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	return key, value
}

// parseFile reads one group file. Content that ssh2 cannot write back makes the
// group read-only instead of being lost.
func parseFile(name, data string) (*Group, []*Host) {
	g := &Group{Name: strings.TrimSuffix(name, ".conf")}
	if name == ungroupedFile {
		g.Name = Ungrouped
	}
	var hosts []*Host
	var cur *Host
	inDefaults := false
	meta := map[string]string{}
	var comments []string
	readOnly := func(why string) {
		if g.ReadOnly == "" {
			g.ReadOnly = why
		}
	}

	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || line == fileHeader {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# ssh2:"); ok {
			k, v, _ := strings.Cut(rest, " ")
			v = strings.TrimSpace(v)
			switch k {
			case "group":
			case "group-note":
				g.Note = Clean(v)
			default:
				meta[k] = Clean(v)
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			indented := strings.TrimLeft(raw, " \t") != raw
			switch {
			case indented && cur != nil:
				cur.Extra = append(cur.Extra, line)
			case indented && inDefaults:
				g.Extra = append(g.Extra, line)
			default:
				comments = append(comments, line)
			}
			continue
		}

		key, value := splitOption(line)
		switch lower := strings.ToLower(key); {
		case lower == "match":
			readOnly(i18n.T("文件里有 Match 配置", "the file contains a Match block"))
			cur, inDefaults = nil, false
		case lower == "host":
			_, inDefaults = meta["defaults"]
			if inDefaults {
				cur = nil
				meta = map[string]string{}
				continue
			}
			if !validName(value) {
				readOnly(i18n.T("文件里有通配、多名称或含特殊符号的 Host", "the file has a Host line with patterns, several names or special characters"))
				cur = nil
				continue
			}
			cur = &Host{Name: value, Group: g.Name, Auth: AuthKey, Tags: SplitTags(meta["tags"]), Note: meta["note"], comments: comments}
			if meta["auth"] == AuthPassword {
				cur.Auth = AuthPassword
			}
			hosts = append(hosts, cur)
			meta, comments = map[string]string{}, nil
		case cur != nil:
			cur.set(lower, value, line)
		case inDefaults:
			g.set(lower, value, line)
		default:
			readOnly(i18n.T("文件里有不属于任何 Host 的配置", "the file has options outside any Host block"))
		}
	}
	if len(comments) > 0 {
		readOnly(i18n.T("文件末尾有注释", "the file ends with comments"))
	}
	for _, h := range hosts {
		if h.ID == "" {
			h.ID = strings.ToLower(h.Name)
		}
	}
	return g, hosts
}

// set stores an option of the host. Values that ssh2 has no field for, or that
// are not safe to show, stay in Extra as they are.
func (h *Host) set(key, value, line string) {
	put := func(dst *string) bool {
		if *dst != "" || value == "" || strings.ContainsFunc(value, unprintable) {
			return false
		}
		*dst = value
		return true
	}
	done := false
	switch key {
	case "hostname":
		done = put(&h.Addr)
	case "user":
		done = put(&h.User)
	case "proxyjump":
		done = put(&h.Jump)
	case "identityfile":
		done = put(&h.Key)
	case "hostkeyalias":
		done = put(&h.ID)
	case "port":
		if n, err := ParsePort(value); err == nil && h.Port == 0 {
			h.Port, done = n, true
		}
	case "preferredauthentications":
		done = h.Auth == AuthPassword && value == passwordFirst
	}
	if !done {
		h.Extra = append(h.Extra, line)
	}
}

// set stores an option that the whole group shares.
func (g *Group) set(key, value, line string) {
	if strings.ContainsFunc(value, unprintable) {
		key = "" // keep it in Extra
	}
	switch key {
	case "user":
		g.User = value
	case "proxyjump":
		g.Jump = value
	case "port":
		if n, err := ParsePort(value); err == nil {
			g.Port = n
		}
	default:
		g.Extra = append(g.Extra, line)
	}
}

// oneLine keeps a note from starting a new line in the config file.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// render writes a group file. parseFile reads the result back without loss.
func (db *DB) render(g *Group) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("%s", fileHeader)
	if g.Name != Ungrouped {
		w("# ssh2:group %s", g.Name)
	}
	if g.Note != "" {
		w("# ssh2:group-note %s", oneLine(g.Note))
	}
	var names []string
	for _, h := range db.Members(g.Name) {
		names = append(names, h.Name)
		w("")
		for _, c := range h.comments {
			w("%s", c)
		}
		if len(h.Tags) > 0 {
			w("# ssh2:tags %s", strings.Join(h.Tags, " "))
		}
		if h.Note != "" {
			w("# ssh2:note %s", oneLine(h.Note))
		}
		if h.Auth == AuthPassword {
			w("# ssh2:auth password")
		}
		w("Host %s", h.Name)
		if h.Addr != "" {
			w("  HostName %s", h.Addr)
		}
		if h.User != "" {
			w("  User %s", h.User)
		}
		if h.Port != 0 {
			w("  Port %s", strconv.Itoa(h.Port))
		}
		jump := h.Jump
		if jump == "" && g.Jump != "" && db.Jump(h) == "" {
			jump = NoJump // the jump host itself must not go through itself
		}
		if jump != "" {
			w("  ProxyJump %s", jump)
		}
		if h.Key != "" {
			if strings.ContainsAny(h.Key, " \t") {
				w("  IdentityFile \"%s\"", h.Key)
			} else {
				w("  IdentityFile %s", h.Key)
			}
		}
		w("  HostKeyAlias %s", h.ID)
		if h.Auth == AuthPassword {
			w("  PreferredAuthentications %s", passwordFirst)
		}
		for _, l := range h.Extra {
			w("  %s", l)
		}
	}
	if len(names) == 0 {
		names = []string{"_no-hosts-yet"} // keeps the settings of an empty group
	}
	if g.User != "" || g.Port != 0 || g.Jump != "" || len(g.Extra) > 0 {
		w("")
		w("# ssh2:defaults")
		w("Host %s", strings.Join(names, " "))
		if g.User != "" {
			w("  User %s", g.User)
		}
		if g.Port != 0 {
			w("  Port %d", g.Port)
		}
		if g.Jump != "" {
			w("  ProxyJump %s", g.Jump)
		}
		for _, l := range g.Extra {
			w("  %s", l)
		}
	}
	return b.String()
}
