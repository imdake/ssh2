package sshx

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/store"
)

func newClient(t *testing.T) *Client {
	t.Helper()
	t.Setenv("SSH2_HOME", t.TempDir())
	p, err := store.DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	st := &store.Store{Paths: p}
	if err := st.Install(); err != nil {
		t.Fatal(err)
	}
	return &Client{Store: st, Secrets: secret.Memory{}}
}

func TestCheckTunnel(t *testing.T) {
	for _, c := range []struct{ kind, spec, want string }{
		{Local, "5432", "5432:localhost:5432"},
		{Local, "5433:db:5432", "5433:db:5432"},
		{Remote, "0.0.0.0:80:localhost:3000", "0.0.0.0:80:localhost:3000"},
		{Dynamic, "1080", "1080"},
		{Local, "", ""},
		{Local, "a:b:c", ""},
		{Local, "1:2", ""},
		{Local, "99999", ""},
		{Dynamic, "1:2:3", ""},
		{"oProxyCommand=id", "5432", ""},
	} {
		got, err := CheckTunnel(Tunnel{Name: "x", Host: "h", Kind: c.kind, Spec: c.spec})
		if (err == nil) != (c.want != "") || err == nil && got.Spec != c.want {
			t.Errorf("-%s %q = %q, %v, want %q", c.kind, c.spec, got.Spec, err, c.want)
		}
	}
}

// tunnels.toml is synced, so another computer can write anything into it.
func TestSyncedTunnelsAreChecked(t *testing.T) {
	c := newClient(t)
	if err := c.AddTunnel(Tunnel{Name: "ok", Host: "h", Kind: Local, Spec: "5432"}); err != nil {
		t.Fatal(err)
	}
	if ts, err := c.Tunnels(); err != nil || len(ts) != 1 {
		t.Fatal(ts, err)
	}
	for _, bad := range []string{
		"name = 'x'\nkind = 'oProxyCommand=touch /tmp/pwned'\nspec = '5432'",
		"name = '../../x'\nkind = 'L'\nspec = '5432'",
	} {
		if err := os.WriteFile(c.tunnelPath(), []byte("[[tunnel]]\nhost = 'h'\n"+bad+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if ts, err := c.Tunnels(); err == nil {
			t.Errorf("accepted %+v", ts)
		}
	}
}

func TestPrepareAndUpload(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	job := Job{Script: write("my script.py", "#!/usr/bin/env python3\n"), Args: []string{"a b"}, With: []string{filepath.Dir(write("pkg/sub/f.txt", "x"))[:len(dir)+4]}}
	words, err := job.prepare()
	if want := []string{"/usr/bin/env", "python3", "./my script.py", "a b"}; err != nil || !slices.Equal(words, want) {
		t.Fatalf("%q, %v", words, err)
	}
	var b bytes.Buffer
	if err := job.upload(&b); err != nil {
		t.Fatal(err)
	}
	var names []string
	for r := tar.NewReader(&b); ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if want := []string{"my script.py", "pkg/", "pkg/sub/", "pkg/sub/f.txt"}; !slices.Equal(names, want) {
		t.Errorf("uploaded %q", names)
	}

	windows := Job{Script: write("win.sh", "#!/bin/sh\r\necho\r\n")}
	if _, err := windows.prepare(); err == nil {
		t.Error("Windows line endings were not reported")
	}
	twice := Job{Script: job.Script, With: []string{job.Script}}
	if _, err := twice.prepare(); err == nil {
		t.Error("two files with the same name were accepted")
	}
}

func TestBestAlgorithm(t *testing.T) {
	for offer, want := range map[string]string{
		"ssh-dss,ssh-rsa":     "ssh-rsa",
		"3des-cbc,aes128-cbc": "aes128-cbc",
		"something-new":       "something-new",
	} {
		if got := best(strings.Split(offer, ",")); got != want {
			t.Errorf("best(%s) = %s", offer, got)
		}
	}
}

// A login with another key from the config must not count as proof.
func TestAcceptedKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(key+".pub", []byte("ssh-ed25519 aGVsbG8= me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const mine = "SHA256:LPJNul+wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ" // of "hello"
	line := func(sum string) string { return "debug1: Server accepts key: /k ED25519 " + sum + " explicit\r\n" }
	if !acceptedKey(line(mine), key) {
		t.Error("the right key was not recognized")
	}
	if acceptedKey(line("SHA256:AAAAul+wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ"), key) {
		t.Error("another key was taken for this one")
	}
}
