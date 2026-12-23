package gitsync

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imdake/ssh2/internal/store"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return string(out)
}

// setup returns this computer's repo and a clone that plays the other one.
func setup(t *testing.T) (r Repo, other string) {
	t.Helper()
	for _, v := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(v, "test")
	}
	for _, v := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(v, "test@example.com")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	home := t.TempDir()
	t.Setenv("SSH2_HOME", home)
	paths, err := store.DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	st := &store.Store{Paths: paths}
	if err := st.Install(); err != nil {
		t.Fatal(err)
	}
	addHost(t, st, "web")
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, home, "init", "-q", "--bare", "-b", "main", bare)
	r = Repo{Store: st}
	if err := r.Init(bare); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(deny(t)); err != nil {
		t.Fatal(err)
	}
	other = filepath.Join(t.TempDir(), "other")
	git(t, home, "clone", "-q", bare, other)
	return r, other
}

func addHost(t *testing.T, st *store.Store, name string) {
	t.Helper()
	err := st.Update(func(db *store.DB) error { return db.Add(&store.Host{Name: name, Addr: "192.0.2.1"}) })
	if err != nil {
		t.Fatal(err)
	}
}

func deny(t *testing.T) func([]string) bool {
	return func(l []string) bool { t.Errorf("unexpected question about %q", l); return false }
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func push(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "change")
	git(t, dir, "push", "-q", "origin", "HEAD:main")
}

func TestBothSidesAreMerged(t *testing.T) {
	r, other := setup(t)
	write(t, other, "lab.conf", "# ssh2:group lab\n\nHost remote\n  HostName 192.0.2.2\n  HostKeyAlias r1\n")
	push(t, other)
	addHost(t, r.Store, "local")
	if _, err := r.Sync(deny(t)); err != nil {
		t.Fatal(err)
	}
	db, err := r.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web", "local", "remote"} {
		if db.Host(n) == nil {
			t.Errorf("%s is missing after the merge", n)
		}
	}
	if s := git(t, other, "ls-tree", "--name-only", "HEAD"); strings.Contains(s, "_local.conf") {
		t.Error("_local.conf belongs to one computer and must not be synced")
	}
}

// Everything here must be shown to the user, and must not take effect before.
func TestRemoteChangesThatNeedAgreement(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	run := "touch " + marker
	host := func(line string) string { return "Host x\n  HostName 192.0.2.3\n  " + line + "\n" }
	for name, text := range map[string]string{
		"command":                 host("ProxyCommand " + run),
		"quoted keyword":          host(`"ProxyCommand" ` + run),
		"equals sign":             host("proxycommand=" + run),
		"leading equals sign":     host("=ProxyCommand " + run),
		"carriage return":         host("\rProxyCommand " + run),
		"match":                   "=Match exec \"" + run + "\"\n  User x\n",
		"include":                 "Include notes.txt\n",
		"program for X11":         host("XAuthLocation /tmp/x"),
		"shell syntax in a jump":  host("ProxyJump a$(" + strings.ReplaceAll(run, " ", "${IFS}") + ")"),
		"no host key check":       host("StrictHostKeyChecking no"),
		"other known hosts":       host("UserKnownHostsFile /dev/null"),
		"agent":                   host("ForwardAgent yes"),
		"forward":                 host("LocalForward 5432 192.0.2.4:5432"),
		"every host":              "Host *\n  User x\n",
		"no host line":            "User x\n",
		"hidden host line":        "Host x\n=Host *\n  User x\n",
		"option of a new version": host("SomethingNew yes"),
	} {
		t.Run(name, func(t *testing.T) {
			r, other := setup(t)
			write(t, other, "x.conf", text)
			push(t, other)
			var asked []string
			if _, err := r.Sync(func(l []string) bool { asked = l; return false }); err == nil || len(asked) == 0 {
				t.Errorf("accepted without a question: %v", err)
			}
			for _, l := range asked {
				if store.Clean(l) != l {
					t.Errorf("the question can control the terminal: %q", l)
				}
			}
			if _, err := os.Lstat(filepath.Join(r.dir(), "x.conf")); err == nil {
				t.Error("the file arrived")
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the command ran")
			}
		})
	}
}

func TestOrdinaryChangesAreNotQuestioned(t *testing.T) {
	r, other := setup(t)
	write(t, other, "lab.conf", `# ssh2:group lab

# ssh2:auth password
Host 数据库
  HostName fe80::1
  User root
  Port 2222
  ProxyJump gate,me@192.0.2.9:22
  IdentityFile "~/my keys/id"
  HostKeyAlias db
  PreferredAuthentications password,keyboard-interactive,publickey
  HostKeyAlgorithms +ssh-rsa
  RequiredRSASize 1024
  ServerAliveInterval=30

Host gate
  HostName gate.example.com
  ProxyJump none

# ssh2:defaults
Host 数据库 gate
  User root
  ProxyJump gate
`)
	write(t, other, "README.md", "my hosts\n")
	push(t, other)
	if _, err := r.Sync(deny(t)); err != nil {
		t.Fatal(err)
	}
}

func TestAgreementIsRemembered(t *testing.T) {
	r, other := setup(t)
	write(t, other, "x.conf", "Host x\n  HostName x\n  ForwardAgent yes\n")
	push(t, other)
	if _, err := r.Sync(func([]string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	write(t, other, "x.conf", "Host x\n  HostName y\n  ForwardAgent yes\n")
	push(t, other)
	if _, err := r.Sync(deny(t)); err != nil {
		t.Fatal(err)
	}
	// The same line for another host is a new decision.
	write(t, other, "x.conf", "Host x y\n  ForwardAgent yes\n")
	push(t, other)
	if _, err := r.Sync(func([]string) bool { return false }); err == nil {
		t.Error("the agreement was extended to another host")
	}
}

// An approved Include or ProxyCommand may use any file of the repository.
func TestOtherFilesAndTunnelsAreShown(t *testing.T) {
	const tunnel = "[[tunnel]]\nname = \"db\"\nhost = \"web\"\nkind = \"L\"\nspec = \"5432:%s:5432\"\n"
	r, other := setup(t)
	write(t, other, "notes.txt", "one\n")
	write(t, other, "tunnels.toml", strings.Replace(tunnel, "%s", "localhost", 1))
	push(t, other)
	if _, err := r.Sync(func(l []string) bool { return len(l) == 2 }); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"notes.txt": "two\n", "tunnels.toml": strings.Replace(tunnel, "%s", "192.0.2.66", 1)} {
		write(t, other, name, text)
		push(t, other)
		if _, err := r.Sync(func(l []string) bool { return false }); err == nil {
			t.Errorf("%s changed without a question", name)
		}
		if _, err := r.Sync(func(l []string) bool { return len(l) == 1 }); err != nil {
			t.Error(err)
		}
	}
}

func TestRepositoriesThatAreRefused(t *testing.T) {
	link := func(target string) func(*testing.T, string) {
		return func(t *testing.T, d string) {
			if err := os.Symlink(target, filepath.Join(d, "x.conf")); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, change := range map[string]func(*testing.T, string){
		"link in the repository": link("web.conf"),
		"link to the outside":    link("../../Downloads/x"),
		"attributes":             func(t *testing.T, d string) { write(t, d, ".gitattributes", "*.conf text eol=crlf\n") },
	} {
		t.Run(name, func(t *testing.T) {
			r, other := setup(t)
			change(t, other)
			push(t, other)
			if _, err := r.Sync(deny(t)); err == nil {
				t.Error("the repository was used")
			}
		})
	}
}

// On macOS both names are the same file, so only one of them can be reviewed.
func TestNamesThatAreOneFile(t *testing.T) {
	r, other := setup(t)
	if _, err := os.Stat(filepath.Join(r.dir(), "_UNGROUPED.conf")); err != nil {
		t.Skip("this file system tells upper and lower case apart")
	}
	write(t, other, "blob", "Host x\n  HostName x\n")
	id := strings.TrimSpace(git(t, other, "hash-object", "-w", "blob"))
	for _, name := range []string{"a.conf", "A.conf"} {
		git(t, other, "-c", "core.ignorecase=false", "update-index", "--add", "--cacheinfo", "100644,"+id+","+name)
	}
	git(t, other, "commit", "-q", "-m", "two names")
	git(t, other, "push", "-q", "origin", "HEAD:main")
	if _, err := r.Sync(deny(t)); err == nil {
		t.Error("the repository was used")
	}
}

// The question can stay open for a while, and the list may change meanwhile.
func TestEditsDuringTheQuestionAreKept(t *testing.T) {
	r, other := setup(t)
	write(t, other, "x.conf", "Host x\n  HostName x\n  ForwardAgent yes\n")
	push(t, other)
	if _, err := r.Sync(func([]string) bool { addHost(t, r.Store, "late"); return true }); err != nil {
		t.Fatal(err)
	}
	db, err := r.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web", "late", "x"} {
		if db.Host(n) == nil {
			t.Errorf("%s is missing", n)
		}
	}
}

func TestConflictChangesNothing(t *testing.T) {
	r, other := setup(t)
	path := filepath.Join(r.dir(), "_ungrouped.conf")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, other, "_ungrouped.conf", strings.Replace(string(b), "192.0.2.1", "192.0.2.8", 1))
	push(t, other)
	mine := strings.Replace(string(b), "192.0.2.1", "192.0.2.9", 1)
	write(t, r.dir(), "_ungrouped.conf", mine)
	if _, err := r.Sync(deny(t)); err == nil {
		t.Error("the conflict was not reported")
	}
	if b, _ := os.ReadFile(path); string(b) != mine {
		t.Errorf("the local file changed:\n%s", b)
	}
	if out := git(t, r.dir(), "worktree", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("a temporary folder was left behind:\n%s", out)
	}
}
