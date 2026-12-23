package cli

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

func newApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("SSH2_HOME", t.TempDir())
	i18n.Chinese = false
	p, err := store.DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	return &App{Client: &sshx.Client{Store: &store.Store{Paths: p}, Secrets: secret.Memory{}}}
}

// call runs one command with the given standard input and returns its output.
func call(t *testing.T, a *App, stdin string, args ...string) (string, int) {
	t.Helper()
	files := [2]*os.File{}
	for i := range files {
		f, err := os.CreateTemp(t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		files[i] = f
	}
	if _, err := files[0].WriteString(stdin); err != nil {
		t.Fatal(err)
	}
	if _, err := files[0].Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	in, out, errs := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = files[0], files[1], files[1]
	defer func() { os.Stdin, os.Stdout, os.Stderr = in, out, errs }()
	code := a.Main(args)
	b, err := os.ReadFile(files[1].Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b), code
}

func TestHostCommands(t *testing.T) {
	a := newApp(t)
	must := func(stdin string, args ...string) string {
		t.Helper()
		out, code := call(t, a, stdin, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, code, out)
		}
		return out
	}
	if out, code := call(t, a, "", "add", "web", "root@192.0.2.1"); code == 0 || !strings.Contains(out, "ssh2 init") {
		t.Fatalf("worked before the setup: %s", out)
	}
	must("", "init", "--yes")
	must("secret pw\n", "add", "web", "root@192.0.2.1:2222", "-g", "lab", "-t", "prod,db", "--password-stdin")
	must("", "add", "app", "192.0.2.2", "-g", "lab")
	if out := must("", "list", "--names", "-t", "prod"); out != "web\n" {
		t.Errorf("list by tag: %q", out)
	}
	if out := must("", "list", "--json"); strings.Contains(out, "secret pw") || !strings.Contains(out, "192.0.2.1") {
		t.Errorf("json: %s", out)
	}
	if out, code := call(t, a, "", "add", "web", "192.0.2.3"); code == 0 {
		t.Errorf("added the same name twice: %s", out)
	}
	if out, code := call(t, a, "", "add", "run", "192.0.2.3"); code == 0 {
		t.Errorf("a host may not be named like a command: %s", out)
	}

	// The password follows the host through a rename and goes away with it.
	must("", "edit", "web", "--name", "web2")
	db, err := a.Client.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	id := db.Host("web2").ID
	if pw, err := a.Client.Secrets.Get(id); err != nil || pw != "secret pw" {
		t.Errorf("password after the rename: %q, %v", pw, err)
	}
	if _, code := call(t, a, "", "rm", "web2"); code == 0 {
		t.Error("deleted without a confirmation")
	}
	must("", "rm", "web2", "--yes")
	if a.Client.Secrets.Has(id) {
		t.Error("the password outlived the host")
	}
}

func TestParseRanges(t *testing.T) {
	if got, err := parseRanges("3, 1-2,2", 3); err != nil || !slices.Equal(got, []int{3, 1, 2}) {
		t.Errorf("%v, %v", got, err)
	}
	for _, s := range []string{"0", "4", "2-1", "x", "1-"} {
		if got, err := parseRanges(s, 3); err == nil {
			t.Errorf("parseRanges(%q) = %v", s, got)
		}
	}
}

// The names in the word list come from files that another computer may have
// written, so completing them must not run anything.
func TestBashCompletionDoesNotExpandNames(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	fake := "#!/bin/sh\nprintf '%s\\n' web web-2 other '$(touch " + marker + ")'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh2"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	script, code := call(t, newApp(t), "", "shell-init", "bash")
	if code != 0 {
		t.Fatal(script)
	}
	for word, want := range map[string]string{"we": "web web-2", "do": "doctor", "$(": "$(touch " + marker + ")"} {
		cmd := exec.Command("bash", "-c", script+"\nCOMP_WORDS=(ssh2 '"+word+"'); COMP_CWORD=1; _ssh2; echo \"${COMPREPLY[*]}\"")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", word, got, err, want)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a name ran as a command")
	}
}
