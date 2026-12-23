// Package importer finds hosts in shell aliases and in ~/.ssh/config. It only
// reads those files.
package importer

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/store"
)

// Candidate is a host that was found and can be imported.
type Candidate struct {
	Host store.Host
	// Password was found in plain text, for example after sshpass -p.
	Password string
	Source   string
	Notes    []string
	// Skip says why the entry cannot be imported.
	Skip string
}

// ShellFiles are the usual places for aliases.
func ShellFiles(home string) []string {
	var found []string
	for _, n := range []string{".zshrc", ".zprofile", ".zshenv", ".zsh_aliases", ".bashrc", ".bash_profile", ".bash_aliases", ".aliases"} {
		p := filepath.Join(home, n)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			found = append(found, p)
		}
	}
	return found
}

// words splits a line like a shell. The comment after an unquoted # is
// returned separately.
func words(line string) (out []string, comment string, ok bool) {
	var cur strings.Builder
	inWord := false
	var quote rune
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			if r == '"' {
				quote = 0
			} else if r == '\\' && i+1 < len(rs) && strings.ContainsRune("\"\\$`", rs[i+1]) {
				i++
				cur.WriteRune(rs[i])
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			inWord = true
		case r == ' ' || r == '\t':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		case r == '#' && !inWord:
			return out, strings.TrimSpace(string(rs[i+1:])), true
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out, "", quote == 0
}

// Aliases reads "alias name='ssh ...'" lines.
func Aliases(path string) ([]Candidate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var found []Candidate
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "alias ") {
			continue
		}
		ws, comment, ok := words(line)
		if !ok {
			continue
		}
		for _, w := range ws[1:] {
			name, body, ok := strings.Cut(w, "=")
			if !ok {
				continue
			}
			if c, isSSH := parseCommand(body); isSSH {
				c.Host.Name, c.Source = name, path
				if c.Host.Note == "" {
					c.Host.Note = comment
				}
				if err := store.CheckName(name); err != nil && c.Skip == "" {
					c.Skip = err.Error()
				}
				found = append(found, c)
			}
		}
	}
	return found, nil
}

const flagsWithValue = "BbcDEeFIiJLlmOopPQRSWw"

// parseCommand reads an ssh command line, with sshpass or variables in front.
func parseCommand(body string) (c Candidate, isSSH bool) {
	args, _, ok := words(body)
	if !ok {
		return c, false
	}
	for len(args) > 0 && (args[0] == "command" || (strings.Contains(args[0], "=") && !strings.HasPrefix(args[0], "-"))) {
		args = args[1:]
	}
	if len(args) > 1 && filepath.Base(args[0]) == "sshpass" {
		args = args[1:]
		for len(args) > 0 && strings.HasPrefix(args[0], "-") {
			switch {
			case args[0] == "-p" && len(args) > 1:
				c.Password, args = args[1], args[1:]
			case strings.HasPrefix(args[0], "-p"):
				c.Password = args[0][2:]
			case (args[0] == "-f" || args[0] == "-d" || args[0] == "-P") && len(args) > 1:
				args = args[1:]
			}
			args = args[1:]
		}
	}
	if len(args) == 0 || filepath.Base(args[0]) != "ssh" {
		return c, false
	}
	h := &c.Host
	h.Auth = store.AuthKey
	if c.Password != "" {
		h.Auth = store.AuthPassword
	}
	note := func(zh, en string) { c.Notes = append(c.Notes, i18n.T(zh, en)) }
	dest, user, port := "", "", 0
	option := func(kv string) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			k, v, _ = strings.Cut(kv, " ")
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch strings.ToLower(k) {
		case "user":
			user = v
		case "port":
			port, _ = store.ParsePort(v)
		case "hostname":
			h.Addr = v
		case "proxyjump":
			h.Jump = v
		case "identityfile":
			h.Key = v
		case "stricthostkeychecking", "userknownhostsfile", "globalknownhostsfile", "loglevel":
			note("没有导入 "+k+"，首次连接会请你确认指纹", k+" was dropped, you will confirm the host key once")
		case "preferredauthentications", "pubkeyauthentication", "passwordauthentication":
		default:
			h.Extra = append(h.Extra, k+" "+v)
		}
	}
	rest := args[1:]
	for len(rest) > 0 {
		a := rest[0]
		rest = rest[1:]
		if a == "--" {
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if dest == "" {
				dest = a
				continue
			}
			c.Skip = i18n.T("带有远程命令："+strings.Join(append([]string{a}, rest...), " "), "runs a remote command: "+strings.Join(append([]string{a}, rest...), " "))
			break
		}
		for i := 1; i < len(a); i++ {
			f := a[i]
			if !strings.ContainsRune(flagsWithValue, rune(f)) {
				switch f {
				case 'A':
					h.Extra = append(h.Extra, "ForwardAgent yes")
				case 'C':
					h.Extra = append(h.Extra, "Compression yes")
				case 'X':
					h.Extra = append(h.Extra, "ForwardX11 yes")
				case 'Y':
					h.Extra = append(h.Extra, "ForwardX11 yes", "ForwardX11Trusted yes")
				}
				continue
			}
			v := a[i+1:]
			if v == "" && len(rest) > 0 {
				v, rest = rest[0], rest[1:]
			}
			switch f {
			case 'p':
				p, err := store.ParsePort(v)
				if err != nil {
					c.Skip = err.Error()
				}
				port = p
			case 'l':
				user = v
			case 'i':
				h.Key = v
			case 'J':
				h.Jump = v
			case 'o':
				option(v)
			case 'L', 'R', 'D':
				note("没有导入端口转发 -"+string(f)+" "+v+"，可以用 ssh2 tunnel add", "Forward -"+string(f)+" "+v+" was dropped, see ssh2 tunnel add")
			}
			break
		}
	}
	if c.Skip != "" {
		return c, true
	}
	if strings.ContainsAny(dest+user+h.Jump+h.Key, "$`") {
		c.Skip = i18n.T("使用了 shell 变量", "uses shell variables")
		return c, true
	}
	if s, ok := strings.CutPrefix(dest, "ssh://"); ok {
		dest = s
	}
	u, addr, p, err := store.ParseAddr(dest)
	if err != nil {
		c.Skip = i18n.T("看不懂地址：", "cannot read the address: ") + dest
		return c, true
	}
	if h.Addr == "" {
		h.Addr = addr
	}
	h.User, h.Port = u, p
	if h.User == "" {
		h.User = user
	}
	if port != 0 {
		h.Port = port
	}
	if h.Port == 22 {
		h.Port = 0
	}
	return c, true
}

// SSHConfig lists the plain hosts of an SSH config. Other options stay in that
// file and keep working, because the imported host has the same name.
func SSHConfig(path string) ([]Candidate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var all, cur []*Candidate
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexAny(line, " \t=")
		if i < 0 {
			continue
		}
		key := strings.ToLower(line[:i])
		value := strings.Trim(strings.TrimLeft(line[i:], " \t="), `"`)
		switch key {
		case "match":
			cur = nil
		case "host":
			cur = nil
			for _, name := range strings.Fields(value) {
				if strings.ContainsAny(name, "*?!") {
					continue
				}
				c := &Candidate{Source: path, Host: store.Host{Name: name, Auth: store.AuthKey}}
				if err := store.CheckName(name); err != nil {
					c.Skip = err.Error()
				}
				cur, all = append(cur, c), append(all, c)
			}
		default:
			for _, c := range cur {
				h := &c.Host
				first := func(dst *string) {
					if *dst == "" {
						*dst = value
					}
				}
				switch key {
				case "hostname":
					first(&h.Addr)
				case "user":
					first(&h.User)
				case "proxyjump":
					first(&h.Jump)
				case "identityfile":
					first(&h.Key)
				case "port":
					if h.Port == 0 {
						h.Port, _ = store.ParsePort(value)
					}
				}
			}
		}
	}
	var found []Candidate
	for _, c := range all {
		found = append(found, *c)
	}
	return found, nil
}

// Dedupe marks names that already exist or appear twice.
func Dedupe(cs []Candidate, db *store.DB) []Candidate {
	seen := map[string]bool{}
	for i := range cs {
		c := &cs[i]
		if c.Skip != "" {
			continue
		}
		switch {
		case db.Host(c.Host.Name) != nil:
			c.Skip = i18n.T("已经在 ssh2 里", "already in ssh2")
		case seen[c.Host.Name]:
			c.Skip = i18n.T("前面有同名的", "same name as an earlier entry")
		}
		seen[c.Host.Name] = true
	}
	return cs
}
