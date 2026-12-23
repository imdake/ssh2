package sshx

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/store"
)

// Job is one script or command for many hosts.
type Job struct {
	Script    string // path of a local script, or
	Command   string // a shell command
	Args      []string
	With      []string // extra files or folders, uploaded next to the script
	Sudo      bool
	AcceptNew bool // trust host keys seen for the first time
	Parallel  int
	LogDir    string
}

// Result is the outcome of a job on one host.
type Result struct {
	Host string
	Code int
	Err  string // why the job did not run; empty when the script ran
	Log  string
	Took time.Duration
}

func (r Result) OK() bool { return r.Err == "" && r.Code == 0 }

const commandFile = "ssh2-command.sh"

// prepare checks the local files and returns the remote command words.
func (j *Job) prepare() ([]string, error) {
	name := commandFile
	interpreter := []string{"sh"}
	if j.Command == "" {
		f, err := os.Open(j.Script)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if info, err := f.Stat(); err != nil || info.IsDir() {
			return nil, errors.New(i18n.T("不是脚本文件：", "Not a script file: ") + j.Script)
		}
		first, _ := bufio.NewReader(io.LimitReader(f, 256)).ReadString('\n')
		if strings.HasSuffix(first, "\r\n") {
			return nil, errors.New(i18n.T("脚本使用 Windows 换行，请先转换：", "The script has Windows line endings, convert it first: ") + j.Script)
		}
		if s, ok := strings.CutPrefix(first, "#!"); ok && len(strings.Fields(s)) > 0 {
			interpreter = strings.Fields(s)
		}
		name = filepath.Base(j.Script)
	}
	seen := map[string]bool{name: true}
	for _, w := range j.With {
		if _, err := os.Stat(w); err != nil {
			return nil, err
		}
		base := filepath.Base(filepath.Clean(w))
		if seen[base] || base == "." || base == ".." || base == "/" {
			return nil, errors.New(i18n.T("附带文件重名或路径不明确：", "Duplicate or unclear file name: ") + w)
		}
		seen[base] = true
	}
	return append(append(interpreter, "./"+name), j.Args...), nil
}

// upload writes the script and the extra files as a tar stream.
func (j *Job) upload(w io.Writer) error {
	tw := tar.NewWriter(w)
	if j.Command != "" {
		body := j.Command + "\n"
		if err := tw.WriteHeader(&tar.Header{Name: commandFile, Mode: 0o700, Size: int64(len(body)), ModTime: time.Now()}); err != nil {
			return err
		}
		if _, err := io.WriteString(tw, body); err != nil {
			return err
		}
	} else if err := addToTar(tw, j.Script, filepath.Base(j.Script)); err != nil {
		return err
	}
	for _, extra := range j.With {
		root := filepath.Clean(extra)
		base := filepath.Base(root)
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			return addToTar(tw, p, filepath.ToSlash(filepath.Join(base, rel)))
		})
		if err != nil {
			return err
		}
	}
	return tw.Close()
}

// addToTar adds a file or an empty folder. Devices and sockets are left out.
func addToTar(tw *tar.Writer, path, name string) error {
	info, err := os.Stat(path) // follows links: the target must exist remotely
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil
	}
	hdr := &tar.Header{Name: name, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime(), Typeflag: tar.TypeReg}
	if info.IsDir() {
		hdr.Typeflag, hdr.Name = tar.TypeDir, name+"/"
		return tw.WriteHeader(hdr)
	}
	hdr.Size = info.Size()
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.CopyN(tw, f, info.Size())
	return err
}

// Exit codes of the remote wrapper, chosen to be unlikely in scripts.
const (
	codeNoTemp = 213
	codeUpload = 214
	codeSudo   = 215
)

// elevate runs words as root. The password arrives in $p and reaches sudo
// through a pipe; the script itself gets an empty stdin and never sees it.
func elevate(words string, sudo bool) string {
	if !sudo {
		return words + " </dev/null"
	}
	return `if [ "$(id -u)" = 0 ]; then ` + words + ` </dev/null; ` +
		`elif sudo -n true 2>/dev/null; then sudo -n ` + words + ` </dev/null; ` +
		`elif printf '%s\n' "$p" | sudo -S -p '' true 2>/dev/null; then ` +
		`printf '%s\n' "$p" | sudo -S -p '' sh -c 'exec "$@" </dev/null' sh ` + words + `; ` +
		fmt.Sprintf(`else echo "sudo: password rejected or not allowed" >&2; exit %d; fi`, codeSudo)
}

// wrapper is the remote side of run: it unpacks the files into a private folder,
// runs the script there and removes the folder in every case.
func wrapper(words []string, sudo bool) string {
	s := `u=$(umask); umask 077; d=$(mktemp -d "${TMPDIR:-/tmp}/ssh2.XXXXXX") || exit ` + fmt.Sprint(codeNoTemp) + `; ` +
		`trap 'cd /; sudo -n rm -rf "$d" 2>/dev/null; rm -rf "$d"' EXIT; trap 'exit 129' HUP INT TERM; ` +
		`cd "$d" || exit ` + fmt.Sprint(codeNoTemp) + `; `
	if !sudo {
		s = strings.Replace(s, `sudo -n rm -rf "$d" 2>/dev/null; `, "", 1)
	} else {
		s += `IFS= read -r p; `
	}
	s += `umask "$u"; tar xmf - || exit ` + fmt.Sprint(codeUpload) + `; ` + elevate(quoteAll(words), sudo)
	return "sh -c " + quote(s)
}

// sudoPassword prefers the separate one. Without any, only root logins and
// passwordless sudo work.
func (c *Client) sudoPassword(h *store.Host) string {
	for _, a := range []string{secret.Sudo(h.ID), h.ID} {
		if pw, err := c.Secrets.Get(a); err == nil {
			return pw
		}
	}
	return ""
}

// Run starts the job on every host and calls done as each one finishes.
func (c *Client) Run(ctx context.Context, hosts []*store.Host, job Job, done func(Result)) error {
	words, err := job.prepare()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(job.LogDir, 0o700); err != nil {
		return err
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, max(1, job.Parallel))
	for _, h := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			r := Result{Host: h.Name, Code: 255, Err: i18n.T("已取消", "cancelled")}
			if ctx.Err() == nil {
				r = c.runOne(ctx, h, job, words)
			}
			mu.Lock()
			defer mu.Unlock()
			done(r)
		}()
	}
	wg.Wait()
	return nil
}

// runOne runs the job on one host. The password for sudo, then the files, go in
// through stdin; all output goes to the log.
func (c *Client) runOne(ctx context.Context, h *store.Host, job Job, words []string) Result {
	start := time.Now()
	r := Result{Host: h.Name, Log: filepath.Join(job.LogDir, h.Name+".log")}
	fail := func(err error) Result {
		r.Code, r.Err, r.Took = 255, err.Error(), time.Since(start)
		return r
	}
	log, err := os.OpenFile(r.Log, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fail(err)
	}
	defer log.Close()

	args := []string{"-T", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4", "-o", "PermitLocalCommand=no", "-o", "ClearAllForwardings=yes"}
	if job.AcceptNew {
		args = append(args, "-o", "StrictHostKeyChecking=accept-new")
	}
	cmd := c.ssh(ctx, batch, append(args, "--", h.Name, wrapper(words, job.Sudo))...)
	cmd.Stdout, cmd.Stderr = log, log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	uploaded := make(chan error, 1)
	go func() {
		defer stdin.Close()
		w := bufio.NewWriterSize(stdin, 64<<10)
		if job.Sudo {
			fmt.Fprintf(w, "%s\n", c.sudoPassword(h))
		}
		err := job.upload(w)
		if err == nil {
			err = w.Flush()
		}
		uploaded <- err
	}()
	r.Code, err = exitCode(cmd.Wait())
	stdin.Close()
	uploadErr := <-uploaded
	r.Took = time.Since(start)
	switch {
	case ctx.Err() != nil:
		r.Err = i18n.T("已取消", "cancelled")
	case err != nil:
		r.Err = err.Error()
	case r.Code == 255:
		r.Err = connectError(r.Log)
	case r.Code == codeNoTemp:
		r.Err = i18n.T("远程无法创建临时目录", "Cannot create a temporary folder on the host")
	case r.Code == codeUpload:
		r.Err = i18n.T("文件上传或解包失败", "Upload or unpacking failed")
	case r.Code == codeSudo:
		r.Err = i18n.T("sudo 密码不对或没有权限，可用 ssh2 passwd --sudo 更新", "sudo password rejected or not allowed. Update it with ssh2 passwd --sudo")
	case uploadErr != nil && r.Code == 0:
		r.Err = uploadErr.Error()
	}
	return r
}

// connectError turns the last ssh message in the log into one line.
func connectError(log string) string {
	b, _ := os.ReadFile(log)
	switch {
	case bytes.Contains(b, []byte("REMOTE HOST IDENTIFICATION HAS CHANGED")):
		return i18n.T("主机指纹变了，请先运行 ssh2 doctor", "Host key changed, run ssh2 doctor first")
	case bytes.Contains(b, []byte("Host key verification failed")):
		return i18n.T("还没确认过指纹，请先连接一次，或加 --accept-new", "Unknown host key. Connect once, or add --accept-new")
	case bytes.Contains(b, []byte("Permission denied")):
		return i18n.T("登录失败，密码或密钥不对", "Login failed: wrong password or key")
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return i18n.T("连接失败", "Connection failed")
}
