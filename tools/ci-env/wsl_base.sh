#!/bin/bash
# Turns a new WSL 2 distribution into the test machine: Go, Node and a user the tests run as. Runs as root in a checkout.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y ca-certificates curl fish gcc git libc6-dev openssh-client openssh-server python3 tmux unzip zsh
useradd --create-home --shell /bin/bash tester
version=$(sed -n 's/^go //p' go.mod)
curl -fsSL --retry 3 -o /tmp/go.tgz "https://go.dev/dl/go$version.linux-amd64.tar.gz"
tar -C /usr/local -xzf /tmp/go.tgz
curl -fsSL --retry 3 https://nodejs.org/dist/latest-v24.x/SHASUMS256.txt -o /tmp/sums
node=$(sed -n 's/.*  \(node-v.*-linux-x64\.tar\.gz\)$/\1/p' /tmp/sums)
curl -fsSL --retry 3 -o "/tmp/$node" "https://nodejs.org/dist/latest-v24.x/$node"
(cd /tmp && grep "  $node\$" sums | sha256sum -c -)
tar -C /usr/local --strip-components=1 -xzf "/tmp/$node"
rm /tmp/go.tgz /tmp/sums "/tmp/$node"
chmod -R a+rwX /usr/local/lib/node_modules /usr/local/bin
# A Windows program on PATH must not stand in for a Linux one.
printf '[boot]\nsystemd=true\n[interop]\nappendWindowsPath=false\n' >/etc/wsl.conf
install -o tester -g tester /dev/null /home/tester/.agent-cli-path
cat >/usr/local/bin/as-tester <<'SCRIPT'
#!/bin/sh
path=/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin$(sed 's/^/:/' /home/tester/.agent-cli-path | tr -d '\n')
exec su - tester -c "export PATH='$path' LANG=C.UTF-8 CI=1; cd ~/$1 && $2"
SCRIPT
cat >/usr/local/bin/copy-code <<'SCRIPT'
#!/bin/sh
# The home folder of Linux, since the Windows drive is slow and has other file modes.
cp -r . "/home/tester/$1" && chown -R tester:tester "/home/tester/$1"
SCRIPT
chmod +x /usr/local/bin/as-tester /usr/local/bin/copy-code
copy-code build-cache-code
as-tester build-cache-code 'go mod download && go vet ./... && go test -run NoSuchTest ./... >/dev/null'
apt-get clean
