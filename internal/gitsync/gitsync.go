// Package gitsync shares the host list between computers through a private git
// repository. Passwords are never part of it.
package gitsync

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/store"
)

// Repo is the folder with the host files, used as a git repository.
type Repo struct{ Store *store.Store }

func (r Repo) dir() string { return r.Store.Paths.HostsDir() }

func (r Repo) git(args ...string) (string, error) { return gitIn(r.dir(), args...) }

// gitIn runs git in a folder and returns its trimmed output.
func gitIn(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var out, errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, &out, &errs
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errs.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return out.String(), errors.New("git " + args[0] + ": " + msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// Ready tells whether sync was set up on this computer.
func (r Repo) Ready() bool {
	_, err := os.Stat(filepath.Join(r.dir(), ".git"))
	return err == nil
}

// Remote returns the address of the repository, or "".
func (r Repo) Remote() string {
	out, _ := r.git("remote", "get-url", "origin")
	return out
}

// Init connects the folder to a repository.
func (r Repo) Init(url string) error {
	if err := os.MkdirAll(r.dir(), 0o700); err != nil {
		return err
	}
	if !r.Ready() {
		if _, err := r.git("init", "-q"); err != nil {
			return err
		}
		if _, err := r.git("symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(r.dir(), ".gitignore"), []byte("_local.conf\n.ssh2-*\n"), 0o600); err != nil {
		return err
	}
	if r.Remote() != "" {
		_, err := r.git("remote", "set-url", "origin", url)
		return err
	}
	_, err := r.git("remote", "add", "origin", url)
	return err
}

// files lists the files of a commit. Links and submodules can bring in content
// from elsewhere, and git attributes can change a file while it is checked out,
// so what was reviewed would not be what ssh reads. ssh2 needs none of them.
func (r Repo) files(commit string) ([]string, error) {
	tree, err := r.git("ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, l := range strings.Split(tree, "\x00") {
		if l == "" {
			continue
		}
		_, name, _ := strings.Cut(l, "\t")
		if !strings.HasPrefix(l, "100") || strings.EqualFold(filepath.Base(name), ".gitattributes") {
			return nil, errors.New(i18n.T("远程仓库里有符号链接、子模块或 .gitattributes，没有使用远程的修改：", "The repository contains a link, a submodule or .gitattributes, remote changes were not used: ") + store.Clean(name))
		}
		names = append(names, name)
	}
	return names, nil
}

// Sync commits local changes, merges the remote ones and pushes. approve is
// asked about remote changes that need the user's agreement, see review.
func (r Repo) Sync(approve func(lines []string) bool) (summary string, err error) {
	if !r.Ready() {
		return "", errors.New(i18n.T("还没有设置同步，请先运行 ssh2 sync init <仓库地址>", "Sync is not set up. Run ssh2 sync init <repository> first"))
	}
	if _, err := r.git("add", "-A"); err != nil {
		return "", err
	}
	if changed, _ := r.git("status", "--porcelain"); changed != "" {
		host, _ := os.Hostname()
		if _, err := r.git("commit", "-q", "-m", "ssh2: update from "+host); err != nil {
			return "", err
		}
	}
	if _, err := r.git("fetch", "-q", "origin"); err != nil {
		return "", err
	}
	if _, err := r.git("rev-parse", "-q", "--verify", "origin/main"); err == nil {
		if err := r.merge(approve); err != nil {
			return "", err
		}
	}
	if _, err := r.git("rev-parse", "-q", "--verify", "HEAD"); err != nil {
		return i18n.T("没有可同步的内容", "Nothing to sync"), nil
	}
	if _, err := r.git("push", "-q", "-u", "origin", "HEAD:main"); err != nil {
		return "", err
	}
	if err := r.Store.Refresh(); err != nil {
		return "", err
	}
	db, err := r.Store.Load()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(i18n.T("同步完成，共 %d 台机器", "Synced, %d hosts"), len(db.Hosts)), nil
}

// merge puts the local commits on top of the remote ones. That happens in a
// temporary folder, because ssh reads the real one at any time. The result is
// used only after the user agreed to what is new in it and ssh accepts it.
func (r Repo) merge(approve func(lines []string) bool) error {
	if _, err := r.files("origin/main"); err != nil {
		return err
	}
	head, err := r.git("rev-parse", "-q", "--verify", "HEAD")
	start := head
	if err != nil {
		head, start = "", "origin/main" // no local commit yet
	}
	tmp, err := os.MkdirTemp("", "ssh2-sync-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tree := filepath.Join(tmp, "tree")
	if _, err := r.git("worktree", "add", "--detach", tree, start); err != nil {
		return err
	}
	defer r.git("worktree", "remove", "--force", tree)
	if _, err := gitIn(tree, "rebase", "-q", "origin/main"); err != nil {
		return errors.New(i18n.T("两边改了同一处，没有合并。请在 "+r.dir()+" 里用 git 合并后再同步\n", "Both sides changed the same lines, nothing was merged. Merge with git in "+r.dir()+" and sync again\n") + err.Error())
	}
	result, err := gitIn(tree, "rev-parse", "HEAD")
	if err != nil || result == head {
		return err
	}

	names, err := r.files(result)
	if err != nil {
		return err
	}
	if err := distinct(tree, names); err != nil {
		return err
	}
	found, err := review(tree, names)
	if err != nil {
		return err
	}
	// Compared with this computer, not with the last sync: only what would
	// change here matters.
	if lines := added(found, r.current(head)); len(lines) > 0 && !approve(lines) {
		return errors.New(i18n.T("已取消，没有使用远程的修改", "Cancelled, remote changes were not used"))
	}
	// ssh may run a program while it reads a file, so this comes after the question.
	if err := verify(tree); err != nil {
		return err
	}
	changed := errors.New(i18n.T("同步期间列表有改动，请再同步一次", "The list changed during the sync, run it again"))
	return r.Store.Locked(func() error {
		if head == "" {
			_, err := r.git("reset", "-q", "--hard", result)
			return err
		}
		if now, err := r.git("rev-parse", "HEAD"); err != nil || now != head {
			return changed
		}
		// --keep refuses to overwrite a host that was edited in the meantime.
		if _, err := r.git("reset", "-q", "--keep", result); err != nil {
			return changed
		}
		return nil
	})
}

// distinct refuses names that lead to the same file, such as a.conf and A.conf
// on macOS. Which content wins could differ between the review and the real
// folder.
func distinct(dir string, names []string) error {
	infos := make([]os.FileInfo, len(names))
	for i, name := range names {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		for j, other := range infos[:i] {
			if os.SameFile(info, other) {
				return errors.New(i18n.T("远程仓库里有本机无法区分的文件名：", "The repository contains file names that are the same on this computer: ") + store.Clean(names[j]+", "+name))
			}
		}
		infos[i] = info
	}
	return nil
}

// current lists what already applies on this computer. A file that cannot be
// read counts as unknown, so its content is shown again.
func (r Repo) current(head string) []finding {
	if head == "" {
		return nil
	}
	tree, _ := r.git("ls-tree", "-r", "-z", "--name-only", head)
	var all []finding
	for _, name := range strings.Split(tree, "\x00") {
		if name == "" {
			continue
		}
		if found, err := review(r.dir(), []string{name}); err == nil {
			all = append(all, found...)
		}
	}
	return all
}

// verify lets ssh read every host file in dir.
func verify(dir string) error {
	files, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
	for _, f := range files {
		if err := store.CheckConfig(f, filepath.Base(f)); err != nil {
			return err
		}
	}
	return nil
}
