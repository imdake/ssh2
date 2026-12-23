#!/bin/bash
# Runs inside the client container, see run.sh.
fails=0
section() { printf '\n## %s\n' "$1"; }
# check <what> <command>...  The command's output is shown only on failure.
check() {
  local what=$1 out; shift
  if out=$("$@" 2>&1); then echo "ok    $what"; else echo "FAIL  $what"; printf '%s\n' "$out" | sed 's/^/      /'; fails=$((fails + 1)); fi
}
refuse() { ! "$@"; }
has() { grep -qF -- "$1" "$2" || { echo "missing: $1"; cat "$2"; return 1; }; }
hasnt() { ! grep -F -- "$1" "$2"; }
count() { [ "$(grep -cF -- "$2" "$3")" = "$1" ] || { cat "$3"; return 1; }; }
session() { expect /test/session.exp "$@"; }

echo -n keyring | gnome-keyring-daemon --unlock --components=secrets >/dev/null 2>&1
export PASSWORD="not needed"
for h in bastion app legacy; do
  for _ in $(seq 50); do (: <"/dev/tcp/$h/22") 2>/dev/null && break; sleep 0.2; done
done

section "setup and hosts"
mkdir -m 700 ~/.ssh
printf '# mine\nHost old\n  HostName 192.0.2.9\n' >~/.ssh/config
check "nothing works before init" refuse ssh2 add x 192.0.2.1
check "init" ssh2 init --yes
check "the old config is kept" has "# mine" ~/.ssh/config
ssh2 add bastion jump@bastion -g acme --password-stdin <<<"jump pass" >/dev/null
ssh2 group edit acme --jump bastion --note "connect the VPN first"
ssh2 add web root@web -g acme -t prod --password-stdin <<<"web pass" >/dev/null
ssh2 add app deploy@app -g lab -t test >/dev/null
ssh2 add legacy root@legacy -g lab -t test --password-stdin <<<"old pass" >/dev/null
check "passwords are not in any file" refuse grep -rE "(jump|web|old) pass" ~/.ssh ~/.config ~/.local

section "sessions"
session ssh2 web >web.txt 2>&1
check "login through the bastion" has "in-web" web.txt
check "both passwords come from the keyring" hasnt "password:" web.txt
check "both new host keys are shown" count 2 "(yes/no" web.txt
check "the note is shown" has "VPN" web.txt
PASSWORD="app pass" session ssh2 app >app.txt 2>&1
check "a password can be typed" has "in-app" app.txt
session ssh2 app >app2.txt 2>&1
check "and is saved for the next time" hasnt "password:" app2.txt
ssh2 passwd web --password-stdin <<<"wrong" >/dev/null
PASSWORD="web pass" session ssh2 web >wrong.txt 2>&1
check "a wrong saved password is tried once, then asked for" count 1 "'s password:" wrong.txt
check "and the new one works" ssh2 web -- true

section "doctor"
check "outdated algorithms are found and fixed" ssh2 doctor legacy --fix
session ssh2 legacy >legacy.txt 2>&1
check "the old server can be reached" has "in-legacy" legacy.txt
check "other hosts keep the safe defaults" refuse sh -c 'ssh -G app | grep -i "^ciphers.*cbc"'
check "a healthy host" ssh2 doctor legacy

section "shell integration"
for sh in bash zsh fish; do
  load="eval \"\$(ssh2 shell-init $sh)\""; [ $sh = fish ] && load="ssh2 shell-init fish | source"
  echo "from $sh" >f.txt
  check "$sh: ssh, scp and rsync fill in passwords" $sh -c "$load
    scp -q f.txt web:/tmp/a && rsync f.txt web:/tmp/b && ssh web 'cmp /tmp/a /tmp/b && grep \"from $sh\" /tmp/b'"
done

section "run"
mkdir -p "my files/sub"; echo payload >"my files/sub/f.txt"
cat >job.sh <<'X'
#!/usr/bin/env bash
echo "user=$(id -un) args=$1|$2"
cat "my files/sub/f.txt"
read -r leaked && echo "LEAK $leaked"
pwd >/tmp/where
[ "$1" = fail ] && [ "$(hostname)" = app ] && exit 7
exit 0
X
ssh2 run -t test --yes --with "my files" job.sh "a b" 'x$y' >run.txt 2>&1
check "arguments arrive unchanged" count 2 'args=a b|x$y' run.txt
check "extra files arrive" count 2 "  payload" run.txt
check "the temporary folder is gone" ssh2 app -- 'test ! -e "$(cat /tmp/where)"'
check "a wrong sudo password is an error" refuse ssh2 run -n app --yes --sudo -c true
ssh2 passwd app --sudo --password-stdin <<<"sudo pass" >/dev/null
ssh2 run -n app --yes --sudo --with "my files" job.sh >sudo.txt 2>&1
check "sudo with its own password" has "user=root" sudo.txt
check "the script cannot read the password" hasnt "LEAK" sudo.txt
check "a failed host makes the run fail" refuse ssh2 run -t test --yes --with "my files" job.sh fail
ssh2 run --retry --yes >retry.txt 2>&1
check "retry skips the hosts that worked" hasnt "legacy" retry.txt
check "prod needs a confirmation" refuse ssh2 run -g acme -c true

section "setup"
ssh-keygen -q -t rsa -b 2048 -N '' -f ~/.ssh/id_rsa
check "installs the key" ssh2 setup app legacy
check "turns off passwords" ssh2 setup app --disable-password --yes
ssh -o PubkeyAuthentication=no -o BatchMode=yes app true 2>denied.txt
check "the server now refuses them" has "Permission denied (publickey)" denied.txt

section "changed host key"
ssh2 run -n legacy --yes --sudo -c 'rm /etc/ssh/ssh_host_*; ssh-keygen -A; kill -HUP "$(cat /run/sshd.pid)"' >/dev/null 2>&1; sleep 1
check "is refused" refuse ssh2 run -n legacy --yes --accept-new -c true
ssh2 doctor legacy --fix </dev/null >changed.txt 2>&1
check "is explained" has "host key has changed" changed.txt
check "is never accepted by --fix" refuse ssh2 run -n legacy --yes --accept-new -c true

section "tunnels"
ssh2 tunnel add t web 10022:localhost:22 >/dev/null
check "start" ssh2 tunnel start t
check "traffic goes through" sh -c 'ssh-keyscan -p 10022 127.0.0.1 2>/dev/null | grep -q ed25519'
check "stop" ssh2 tunnel stop t
check "the port is closed" refuse bash -c ': </dev/tcp/127.0.0.1/10022'

section "import and sync"
echo "alias nw1='ssh -p 2222 root@192.0.2.7'" >~/.bashrc
check "import" ssh2 import -g old --yes
check "the alias became a host" has "HostName 192.0.2.7" ~/.ssh/ssh2.d/old.conf
git config --global user.name me; git config --global user.email me@example.com
git init -q --bare remote.git
check "sync" ssh2 sync init ~/remote.git
check "no passwords in the repository" refuse sh -c 'git -C remote.git show main | grep -E "(jump|web|app|old|sudo) pass"'

# The other computer is not trusted. This OpenSSH runs commands in ProxyJump.
git clone -q -b main remote.git other
evil() { printf 'Host evil\n  HostName 192.0.2.8\n  %s\n' "$1" >other/evil.conf; git -C other add -A; git -C other commit -qm evil; git -C other push -q; }
for line in 'ProxyJump a$(touch${IFS}/tmp/ran)' '=ProxyCommand touch /tmp/ran' 'StrictHostKeyChecking no'; do
  evil "$line"
  check "sync does not accept: $line" refuse ssh2 sync
done
printf '=Match exec "touch /tmp/ran"\n' >other/evil.conf; git -C other commit -qam evil; git -C other push -q
check "sync does not accept: =Match exec" refuse ssh2 sync
check "nothing arrived" test ! -e ~/.ssh/ssh2.d/evil.conf
check "nothing ran" test ! -e /tmp/ran
git -C other rm -q evil.conf; printf 'Host fine\n  HostName 192.0.2.8\n' >other/more.conf
git -C other add -A; git -C other commit -qm fine; git -C other push -q
check "ordinary changes need no question" ssh2 sync
check "and arrive" has "Host fine" ~/.ssh/ssh2.d/more.conf

printf '\n%s\n' "$([ $fails = 0 ] && echo "all checks passed" || echo "$fails checks failed")"
[ $fails = 0 ]
