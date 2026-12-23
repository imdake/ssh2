package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imdake/ssh2/internal/store"
)

func file(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rc")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAliases(t *testing.T) {
	cs, err := Aliases(file(t, `
export FOO=1
alias ll='ls -l'
alias web='ssh root@10.0.0.1'   # 南区 web
alias db="ssh -p 2222 -i ~/.ssh/k -J gate admin@10.0.0.2"
alias glued='ssh -p2200 -l bob -A 10.0.0.3'
alias pw='sshpass -p "p@ss '"'"'x" ssh -o StrictHostKeyChecking=no root@10.0.0.4'
alias old='TERM=xterm ssh -oKexAlgorithms=+diffie-hellman-group1-sha1 root@10.0.0.5 -p 22'
alias cmd='ssh root@10.0.0.6 uptime'
alias var='ssh root@$HOST'
alias fwd='ssh -L 1:h:1 root@10.0.0.7'
alias one='ssh a@1.1.1.1' two='ssh b@2.2.2.2'
#alias off='ssh root@9.9.9.9'
alias broken='ssh root@1.1.1.1
`))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Candidate{}
	for _, c := range cs {
		got[c.Host.Name] = c
	}
	if len(got) != 10 {
		t.Fatalf("%d entries: %v", len(got), got)
	}
	if h := got["web"].Host; h.User != "root" || h.Addr != "10.0.0.1" || h.Note != "南区 web" || h.Auth != store.AuthKey {
		t.Errorf("web: %+v", h)
	}
	if h := got["db"].Host; h.User != "admin" || h.Port != 2222 || h.Key != "~/.ssh/k" || h.Jump != "gate" {
		t.Errorf("db: %+v", h)
	}
	if h := got["glued"].Host; h.User != "bob" || h.Port != 2200 || len(h.Extra) != 1 {
		t.Errorf("glued: %+v", h)
	}
	if c := got["pw"]; c.Password != "p@ss 'x" || c.Host.Auth != store.AuthPassword || len(c.Notes) != 1 || len(c.Host.Extra) != 0 {
		t.Errorf("pw: %+v", c)
	}
	if h := got["old"].Host; h.Port != 0 || strings.Join(h.Extra, "") != "KexAlgorithms +diffie-hellman-group1-sha1" {
		t.Errorf("old: %+v", h)
	}
	if got["cmd"].Skip == "" || got["var"].Skip == "" || len(got["fwd"].Notes) != 1 || got["fwd"].Skip != "" {
		t.Error("cmd, var and fwd are not handled")
	}
	if got["two"].Host.Addr != "2.2.2.2" {
		t.Error("second alias on a line")
	}
}

func TestSSHConfig(t *testing.T) {
	cs, err := SSHConfig(file(t, `
Host a b
  HostName 10.0.0.1
  User root
Host *.lab
  User lab
Host c
  Port=2222
  IdentityFile "~/my key"
Match all
  User x
`))
	if err != nil || len(cs) != 3 {
		t.Fatalf("%v %+v", err, cs)
	}
	if cs[1].Host.Name != "b" || cs[1].Host.User != "root" || cs[2].Host.Port != 2222 || cs[2].Host.Key != "~/my key" || cs[2].Host.User != "" {
		t.Fatalf("%+v", cs)
	}
}
