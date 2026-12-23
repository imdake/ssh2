package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("SSH2_HOME", t.TempDir())
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	return &Store{Paths: p}
}

func seed(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Install(); err != nil {
		t.Fatal(err)
	}
	err := s.Update(func(db *DB) error {
		g := db.EnsureGroup("acme")
		g.User, g.Jump, g.Note = "root", "acme-bastion", "先连 VPN"
		for _, h := range []*Host{
			{Name: "acme-web", Group: "acme", Addr: "10.0.0.11", Tags: []string{"prod", "web"}, Auth: AuthPassword, Note: "老机器"},
			{Name: "acme-test", Group: "acme", Addr: "10.0.0.21", User: "deploy", Port: 2222, Key: "~/my keys/id"},
			{Name: "acme-bastion", Group: "acme", Addr: "203.0.113.8", User: "jump"},
			{Name: "blog", Addr: "192.0.2.44"},
		} {
			if err := db.Add(h); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func resolved(t *testing.T, s *Store, host string) map[string]string {
	t.Helper()
	out, err := exec.Command("ssh", append(s.Paths.SSHArgs(), "-G", host)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(l, " ")
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	return m
}

func TestSSHUnderstandsTheFiles(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	for host, want := range map[string]map[string]string{
		"acme-web":     {"hostname": "10.0.0.11", "user": "root", "port": "22", "proxyjump": "acme-bastion", "hostkeyalias": "acme-web", "preferredauthentications": passwordFirst},
		"acme-test":    {"user": "deploy", "port": "2222", "proxyjump": "acme-bastion", "identityfile": "~/my keys/id"},
		"acme-bastion": {"user": "jump", "proxyjump": ""},
		"blog":         {"hostname": "192.0.2.44", "proxyjump": ""},
	} {
		got := resolved(t, s, host)
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", host, k, got[k], v)
			}
		}
	}
}

func TestRoundTrip(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	db, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	h := db.Host("acme-web")
	if h.Auth != AuthPassword || h.Note != "老机器" || !reflect.DeepEqual(h.Tags, []string{"prod", "web"}) || db.Jump(h) != "acme-bastion" || len(h.Extra) != 0 {
		t.Fatalf("%+v", h)
	}
	if db.Jump(db.Host("acme-bastion")) != "" || db.Group("acme").Note != "先连 VPN" || db.Host("acme-test").Key != "~/my keys/id" {
		t.Fatal("group settings were lost")
	}
	stamp := s.Stamp()
	if err := s.Update(func(*DB) error { return nil }); err != nil || s.Stamp() != stamp {
		t.Fatalf("saving without changes rewrote files: %v", err)
	}
}

func TestHandEditsSurvive(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	path := filepath.Join(s.Paths.HostsDir(), "acme.conf")
	b, _ := os.ReadFile(path)
	text := strings.Replace(string(b), "  HostName 10.0.0.11\n", "  HostName 10.0.0.11\n  ServerAliveInterval 30\n  # keep me\n", 1)
	os.WriteFile(path, []byte(text), 0o600)
	err := s.Update(func(db *DB) error {
		db.Host("acme-web").AddOption("HostKeyAlgorithms", "+ssh-rsa")
		db.Host("acme-web").AddOption("HostKeyAlgorithms", "+ssh-rsa,rsa-sha2-256")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	for _, want := range []string{"ServerAliveInterval 30", "# keep me", "HostKeyAlgorithms +ssh-rsa,rsa-sha2-256"} {
		if strings.Count(string(b), want) != 1 {
			t.Errorf("%q missing in:\n%s", want, b)
		}
	}
	if got := resolved(t, s, "acme-test")["serveraliveinterval"]; got != "0" {
		t.Errorf("option leaked to another host: %s", got)
	}
}

func TestUnsupportedFilesAreNotRewritten(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	path := filepath.Join(s.Paths.HostsDir(), "wild.conf")
	text := "Host *.lab\n  User lab\n"
	os.WriteFile(path, []byte(text), 0o600)
	err := s.Update(func(db *DB) error { return db.Add(&Host{Name: "x", Group: "wild", Addr: "1.1.1.1"}) })
	if err == nil {
		t.Fatal("a file with patterns was changed")
	}
	if err := s.Update(func(db *DB) error { db.Host("blog").Note = "hi"; return nil }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != text {
		t.Fatalf("%s", b)
	}
}

func TestBadConfigIsNotSaved(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	stamp := s.Stamp()
	for name, fn := range map[string]func(*DB){
		"option":    func(db *DB) { db.Host("blog").Extra = []string{"NoSuchOption yes"} },
		"injection": func(db *DB) { db.Host("blog").Addr = "x\n  ProxyCommand touch /tmp/pwned" },
		"space":     func(db *DB) { db.Host("blog").Jump = "a b" },
	} {
		if err := s.Update(func(db *DB) error { fn(db); return nil }); err == nil || s.Stamp() != stamp {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestInstallKeepsTheOldConfig(t *testing.T) {
	s := newStore(t)
	os.MkdirAll(s.Paths.SSHDir, 0o700)
	real := filepath.Join(t.TempDir(), "dotfile")
	old := "Host mine\n  HostName 1.2.3.4\n"
	os.WriteFile(real, []byte(old), 0o644)
	os.Symlink(real, s.Paths.MainConfig())
	if s.Update(func(*DB) error { return nil }) != ErrNotInstalled {
		t.Fatal("nothing may be saved before setup")
	}
	for range 2 {
		if err := s.Install(); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(real)
	if !strings.HasSuffix(string(b), old) || strings.Count(string(b), "Include") != 1 {
		t.Fatalf("%s", b)
	}
	backups, _ := filepath.Glob(filepath.Join(s.Paths.StateDir, "backup", "*-config"))
	if len(backups) != 1 {
		t.Fatalf("backups: %v", backups)
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != old {
		t.Fatal("backup differs")
	}
	if info, _ := os.Lstat(s.Paths.MainConfig()); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced")
	}
}

func TestRenameKeepsIdentity(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	err := s.Update(func(db *DB) error { return db.Rename(db.Host("acme-bastion"), "gate") })
	if err != nil {
		t.Fatal(err)
	}
	db, _ := s.Load()
	h := db.Host("gate")
	if h == nil || h.ID != "acme-bastion" || db.Group("acme").Jump != "gate" || db.Jump(h) != "" {
		t.Fatalf("%+v", h)
	}
	err = s.Update(func(db *DB) error { return db.Add(&Host{Name: "acme-bastion", Addr: "9.9.9.9"}) })
	db, _ = s.Load()
	if err != nil || db.Host("acme-bastion").ID != "acme-bastion-2" {
		t.Fatalf("a reused name must not reuse the saved password: %v", err)
	}
}

func TestEmptyGroupKeepsItsSettings(t *testing.T) {
	s := newStore(t)
	s.Install()
	if err := s.Update(func(db *DB) error { db.EnsureGroup("new").Jump = "gate"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(db *DB) error { return db.Add(&Host{Name: "a", Group: "new", Addr: "1.1.1.1"}) }); err != nil {
		t.Fatal(err)
	}
	if got := resolved(t, s, "a")["proxyjump"]; got != "gate" {
		t.Fatalf("jump = %q", got)
	}
}

func TestGroupRemoval(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	if err := s.Update(func(db *DB) error { db.DissolveGroup("acme"); return nil }); err != nil {
		t.Fatal(err)
	}
	if got := resolved(t, s, "acme-web"); got["user"] != "root" || got["proxyjump"] != "acme-bastion" {
		t.Fatalf("settings were lost: %v %v", got["user"], got["proxyjump"])
	}
	if got := resolved(t, s, "acme-bastion"); got["proxyjump"] != "" {
		t.Fatal("jump host points at itself")
	}
	if _, err := os.Stat(filepath.Join(s.Paths.HostsDir(), "acme.conf")); !os.IsNotExist(err) {
		t.Fatal("group file still exists")
	}
}

func TestParseAddr(t *testing.T) {
	for in, want := range map[string][3]any{
		"root@10.0.0.1:22": {"root", "10.0.0.1", 22}, "h": {"", "h", 0}, "a@b@h": {"a@b", "h", 0},
		"[fe80::1]:2200": {"", "fe80::1", 2200}, "fe80::1": {"", "fe80::1", 0},
	} {
		u, h, p, err := ParseAddr(in)
		if err != nil || u != want[0] || h != want[1] || p != want[2] {
			t.Errorf("%q: %q %q %d %v", in, u, h, p, err)
		}
	}
	for _, in := range []string{"", "@h", "h:", "h:0", "h:99999", "-oProxyCommand=x", "a b", "h/x", "-l@h"} {
		if _, _, _, err := ParseAddr(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

// macOS file systems ignore case, so lab.conf and Lab.conf are one file.
func TestGroupNamesThatDifferInCase(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	if err := s.Update(func(db *DB) error { return db.RenameGroup("acme", "Acme") }); err != nil {
		t.Fatal(err)
	}
	if db, err := s.Load(); err != nil || len(db.Members("Acme")) != 3 {
		t.Fatalf("hosts were lost by the rename: %+v, %v", db.Groups, err)
	}
	err := s.Update(func(db *DB) error { return db.Add(&Host{Name: "x", Group: "ACME", Addr: "192.0.2.1"}) })
	if err == nil {
		t.Error("two groups were given the same file")
	}
	if db, _ := s.Load(); len(db.Members("Acme")) != 3 {
		t.Error("the other group was overwritten")
	}
}

func TestUnsupportedFilesAreNotDeleted(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	path := filepath.Join(s.Paths.HostsDir(), "wild.conf")
	if err := os.WriteFile(path, []byte("Host a\n  HostName 192.0.2.1\nHost *.lab\n  User lab\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, fn := range map[string]func(*DB){
		"dissolve": func(db *DB) { db.DissolveGroup("wild") },
		"delete":   func(db *DB) { db.DeleteGroup("wild") },
	} {
		if err := s.Update(func(db *DB) error { fn(db); return nil }); err == nil {
			t.Errorf("%s: the patterns were dropped without a word", name)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// Host files can come from another computer through sync.
func TestUnsafeNamesAndTextFromAFile(t *testing.T) {
	for _, name := range []string{"$(id)", "`id`", "../x", "a/b", "-oProxyCommand=x", "a\x1b[31m", "a;b", "none"} {
		if _, hs := parseFile("x.conf", "Host "+name+"\n  HostName h\n"); len(hs) != 0 {
			t.Errorf("Host %q was loaded", name)
		}
	}
	_, hs := parseFile("x.conf", "# ssh2:tags a\x1b]0;x\ab \u202ec\n# ssh2:note n\x1b[2Jo\rte\nHost x\n  HostName h\x1b[31m\n")
	if len(hs) != 1 || hs[0].Note != "note" || strings.Join(hs[0].Tags, ",") != "ab,c" || hs[0].Addr != "" || len(hs[0].Extra) != 1 {
		t.Errorf("%+v", hs[0])
	}
}

func TestCheckJump(t *testing.T) {
	for _, v := range []string{"", "none", "gate", "me@192.0.2.1:22,b", "[fe80::1]:22"} {
		if err := CheckJump(v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"a$(id)", "a;id", "a,-oX", "a b", "%h", "`id`"} {
		if CheckJump(v) == nil {
			t.Errorf("%q was accepted", v)
		}
	}
}

func TestFormatAddr(t *testing.T) {
	for _, s := range []string{"root@192.0.2.1:22", "h", "a@b@h", "me@[fe80::1]:2200", "fe80::1"} {
		u, h, p, err := ParseAddr(s)
		if got := FormatAddr(u, h, p); err != nil || got != s {
			t.Errorf("%q became %q, %v", s, got, err)
		}
	}
}
