package askpass

import "testing"

func TestIdentity(t *testing.T) {
	for prompt, want := range map[string]string{
		"root@acme-web's password: ":                                   "root@acme-web",
		"(root@acme-web) Password: ":                                   "root@acme-web",
		"(root@acme-web) Password:":                                    "root@acme-web",
		"(root@acme-web) root's Password:":                             "root@acme-web",
		"(root@客户-web) 密码：":                                            "root@客户-web",
		"(root@acme-web) Verification code: ":                          "",
		"(root@acme-web) Password & verification code: ":               "",
		"(root@evil) root@acme-web's password: ":                       "root@evil", // never the password of acme-web
		"Enter passphrase for key '/k': ":                              "",
		"Are you sure you want to continue connecting (yes/no/[fp])? ": "",
		"[sudo] password for root: ":                                   "",
	} {
		user, host, ok := identity(prompt)
		got := ""
		if ok {
			got = user + "@" + host
		}
		if got != want {
			t.Errorf("%q: %q, want %q", prompt, got, want)
		}
	}
}

func TestSavedPasswordIsTriedOnce(t *testing.T) {
	dir := t.TempDir()
	if !firstTry(dir, 1, "a@b") || firstTry(dir, 1, "a@b") {
		t.Fatal("same process must get one try")
	}
	if !firstTry(dir, 1, "a@c") || !firstTry(dir, 2, "a@b") {
		t.Fatal("another host or process gets its own try")
	}
}
