package gitsync

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

// harmless lists the options that sync accepts without a question. They cannot
// run a program, skip the host key check, or hand out keys and ports. It is a
// list of what is known to be safe, not of what is dangerous: options that are
// missing here, or that a later ssh version adds, are shown to the user.
var harmless = map[string]bool{
	"hostname": true, "user": true, "port": true, "hostkeyalias": true, "proxyjump": true, "addressfamily": true,
	"identityfile": true, "identitiesonly": true, "preferredauthentications": true, "pubkeyauthentication": true,
	"passwordauthentication": true, "kbdinteractiveauthentication": true, "numberofpasswordprompts": true,
	"hostkeyalgorithms": true, "kexalgorithms": true, "ciphers": true, "macs": true,
	"pubkeyacceptedalgorithms": true, "requiredrsasize": true,
	"compression": true, "connecttimeout": true, "connectionattempts": true, "ipqos": true, "loglevel": true,
	"requesttty": true, "serveraliveinterval": true, "serveralivecountmax": true, "tcpkeepalive": true,
}

// option matches "Key value" and "Key=value". ssh accepts more spellings, such
// as quoted keywords and a leading "=". Those do not match and are shown.
var option = regexp.MustCompile(`^([A-Za-z]+)(?:[ \t]+|[ \t]*=[ \t]*)([^ \t=].*)$`)

// finding is something in the repository that the user has to agree to. It is
// new when one of its keys was not on this computer before.
type finding struct {
	keys []string
	text string
}

// review lists everything in the given files that needs the user's agreement.
func review(dir string, names []string) ([]finding, error) {
	var all []finding
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		switch {
		case name == ".gitignore" || name == "README.md" || name == "LICENSE":
		case name == "tunnels.toml":
			found, err := reviewTunnels(b)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			all = append(all, found...)
		case isHostFile(name):
			all = append(all, reviewHosts(name, string(b))...)
		default:
			// An approved option can point at any file, so its content counts.
			all = append(all, finding{[]string{fmt.Sprintf("%s\x00%x", name, sha256.Sum256(b))}, store.Clean(name)})
		}
	}
	return all, nil
}

// isHostFile tells whether the Include line makes ssh read the file, and the
// name is one that ssh2 could have written.
func isHostFile(name string) bool {
	group, ok := strings.CutSuffix(name, ".conf")
	return ok && (group == "_ungrouped" || group == "_local" || store.CheckGroup(group) == nil)
}

// reviewHosts reads a file the way ssh does: options belong to the Host line
// above them. Inside a block for named hosts, harmless options pass. Anywhere
// else they could reach hosts outside ssh2, so every line is shown.
func reviewHosts(file, text string) []finding {
	var all []finding
	block, hosts, named := "", []string{""}, false
	for _, line := range strings.Split(text, "\n") {
		line = strings.Trim(line, " \t\r")
		if line == "" || line[0] == '#' {
			continue
		}
		key, value := "", ""
		if m := option.FindStringSubmatch(line); m != nil {
			key, value = strings.ToLower(m[1]), m[2]
		}
		if key == "" || key == "host" || key == "match" {
			names := strings.Fields(value)
			block, hosts, named = line, names, key == "host" && !slices.ContainsFunc(names, func(n string) bool { return store.CheckName(n) != nil })
			if !named {
				hosts = []string{line}
				all = append(all, finding{hosts, show(file, line)})
			}
			continue
		}
		if named && harmless[key] && plainValue(key, value) {
			continue
		}
		f := finding{text: show(file, block, line)}
		for _, h := range hosts {
			f.keys = append(f.keys, h+"\x00"+line)
		}
		all = append(all, f)
	}
	return all
}

// plainValue refuses values that a shell or ssh itself would expand.
func plainValue(key, value string) bool {
	switch key {
	case "proxyjump":
		return store.CheckJump(value) == nil
	case "identityfile":
		return !strings.ContainsAny(strings.Trim(value, `"`), "\"'\\$`#") && store.Clean(value) == value
	}
	return !slices.ContainsFunc(strings.Fields(value), func(v string) bool { return store.CheckValue("", v) != nil })
}

// reviewTunnels shows every tunnel: a changed target sends traffic elsewhere.
func reviewTunnels(b []byte) ([]finding, error) {
	ts, err := sshx.ParseTunnels(b)
	if err != nil {
		return nil, err
	}
	var all []finding
	for _, t := range ts {
		text := fmt.Sprintf("%s  -%s %s", t.Host, t.Kind, t.Spec)
		all = append(all, finding{[]string{t.Name + "\x00" + text}, show("tunnels.toml", t.Name, text)})
	}
	return all, nil
}

// show formats a finding for the terminal and shortens long lists of hosts.
func show(file string, parts ...string) string {
	s := store.Clean(file) + ":"
	for i, p := range parts {
		p = store.Clean(p)
		if i < len(parts)-1 {
			p = ansi.Truncate(p, 60, "…")
		}
		if p != "" {
			s += "  " + p
		}
	}
	return s
}

// added returns the texts of the findings that are not in old.
func added(found, old []finding) []string {
	known := map[string]bool{}
	for _, f := range old {
		for _, k := range f.keys {
			known[k] = true
		}
	}
	var lines []string
	for _, f := range found {
		if slices.ContainsFunc(f.keys, func(k string) bool { return !known[k] }) {
			lines = append(lines, f.text)
		}
	}
	return lines
}
