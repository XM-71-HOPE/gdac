#!/usr/bin/env bash
# Fedora x86-64 fixture. No KVM, shares, host network, host auth or GPU.
set -euo pipefail
if [[ $EUID == 0 ]]; then echo 'Run as a regular user.' >&2; exit 2; fi
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../../.."
kernel="/boot/vmlinuz-$(uname -r)"
if [[ ! -r $kernel || ! -x /usr/bin/python3.15 || ! -d /usr/lib64/python3.15 || ! -x /usr/bin/uv ]]; then
    echo 'Requires a readable boot kernel, Fedora CPython 3.15 and uv.' >&2
    exit 2
fi
temp=$(mktemp -d "${TMPDIR:-/tmp}/gdac-unix-vm.XXXXXXXX")
echo "Guest logs and image in $temp"
export CGO_ENABLED=0 GOARCH=amd64 GOPROXY=off GOTELEMETRY=off
unset LD_PRELOAD LD_LIBRARY_PATH
umask 022
dir="$temp/image"
mkdir -p "$dir"/{bin,lib,lib64,usr/bin,usr/lib,usr/lib64,proc,sys,dev,tmp,etc}
# Only the storage test uses these IDs, outside the normal UID pool. Never copy
# host account databases into the guest.
printf '%s\n' 'root:x:0:0:root:/root:/bin/sh' 'fixture:x:52200:52201::/:/bin/false' >"$dir/etc/passwd"
printf '%s\n' 'root:x:0:' 'occupied:x:52201:fixture' >"$dir/etc/group"
if [[ -n ${GDAC_REPLAY_BIN:-} ]]; then
    # Use the verified archive's executables unchanged. Only the harness
    # below gets the lab tag. Never fall back to rebuilding a missing file.
    for name in gdac gdacd; do
        install -m 0755 "$GDAC_REPLAY_BIN/$name" "$dir/bin/$name"
        cmp "$GDAC_REPLAY_BIN/$name" "$dir/bin/$name"
    done
else
    go build -trimpath -buildvcs=false -o "$dir/bin/" ./cmd/gdac ./cmd/gdacd
fi
go test -c -trimpath -buildvcs=false -tags gdac_unix_lab -o "$dir/bin/unixlab" ./integration
# Copy system tools and their shared libraries, excluding site packages.
tools=(/usr/bin/{sh,cat,id,sleep,true,false,kill,touch,setsid,mkdir,rm,python3,uv})
cp -L "${tools[@]}" "$dir/bin"
cp -L /usr/bin/python3.15 "$dir/usr/bin/"
ln -s python3.15 "$dir/usr/bin/python3"
tar -C /usr/lib64 --exclude=site-packages --exclude=__pycache__ -cf - python3.15 |
    tar -C "$dir/usr/lib64" -xf -
for file in "${tools[@]}" /usr/lib64/python3.15/lib-dynload/*.so; do
    ldd "$file"
done | awk '{for (i=1; i<=NF; i++) if ($i ~ /^\/lib64\//) print $i}' |
    sort -u | xargs -r -I{} cp -L {} "$dir/lib64/"
if [[ $# == 0 ]]; then set -- limited lifecycle gpu; fi
round=0
for profile in "$@"; do
    case "$profile" in limited|lifecycle|gpu) ;; *) echo 'Use limited, lifecycle or gpu.' >&2; exit 2 ;; esac
    ((++round))
    log="$temp/$round-$profile.log"
    go build -trimpath -buildvcs=false -ldflags "-X main.profile=$profile" -o "$dir/init" "$here/init.go"
    (cd "$dir" && find . -print0 | cpio -o --null --format=newc --owner=0:0 >"$temp/lab.cpio")
    timeout 250 qemu-system-x86_64 -no-user-config -nodefaults -no-reboot \
        -display none -serial stdio -nic none -accel tcg -cpu max -smp 2 -m 1408 \
        -kernel "$kernel" -initrd "$temp/lab.cpio" \
        -append 'console=ttyS0 quiet panic=-1 rdinit=/init lsm=capability random.trust_cpu=on' |
        tee "$log"
    grep -q '^PASS' "$log"
    grep -q '^VM result: <nil>' "$log"
    if grep -q '^--- SKIP' "$log"; then echo 'Fixture unexpectedly skipped.' >&2; exit 1; fi
done
