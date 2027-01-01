#!/usr/bin/env bash
# Internal step of release.sh. Use only its fresh, verified build tree.
set -euo pipefail
export LC_ALL=C
umask 022
root=$(realpath "$1")
out=$(realpath "$2")
arch=$3
case "$arch" in
    amd64) rpmarch=x86_64 ;;
    arm64) rpmarch=aarch64 ;;
    *) echo "Unknown Go architecture: $arch" >&2; exit 1 ;;
esac
tag=$(cat "$root/VERSION")
# GitHub rewrites '~' in asset names, which would break SHA256SUMS.
# Preserve the tag in filenames. Both DEB and RPM sort '~' before stable.
release=${tag#v}
version=${release/-/\~}
deb="$out/gdac_${release}-1_$arch.deb"
rpm="$out/gdac-$release-1.$rpmarch.rpm"
: "${SOURCE_DATE_EPOCH:?set the release commit timestamp}"
work=$(mktemp -d "$(dirname "$out")/packages.XXXXXXXX")
stage="$work/tree"
doc="$stage/usr/share/doc/gdac"

install -Dm755 -t "$stage/usr/bin" "$root/bin/gdac" "$root/bin/gdacd"
mkdir -p "$doc"
for path in VERSION REVISION README.md RELEASE_NOTES.md OPERATIONS.md SECURITY.md CONTRIBUTING.md \
    DEVELOPMENT.md examples tldr skills docs website; do
    cp -R "$root/$path" "$doc/"
done

# DEB and RPM share the same layout except for their license directories.
mkdir "$stage/DEBIAN"
cat "$root/LICENSE" "$root/THIRD-PARTY-NOTICES.txt" > "$doc/copyright"
cat > "$stage/DEBIAN/control" <<CONTROL
Package: gdac
Version: $version-1
Architecture: $arch
Maintainer: XM-71-HOPE <61964314+XM-71-HOPE@users.noreply.github.com>
Homepage: https://github.com/XM-71-HOPE/gdac
Section: utils
Priority: optional
Installed-Size: $(du -sk --apparent-size "$stage/usr" | cut -f1)
Recommends: bubblewrap
Description: Schedule GPU and CPU jobs across Linux machines
 GDAC schedules jobs on workstations and small clusters. This package
 includes the gdac client, the gdacd node daemon and local examples.
CONTROL
dpkg-deb --build --root-owner-group -Zgzip -z6 "$stage" "$deb"

rm "$doc/copyright"
install -Dm644 -t "$stage/usr/share/licenses/gdac" "$root/LICENSE" "$root/THIRD-PARTY-NOTICES.txt"
rpmbuild -bb --quiet --target "$rpmarch" \
    --define "_tmppath $work" \
    --define "_topdir $work/rpmbuild" --define "_sourcedir $stage/usr" \
    --define "_buildhost gdac" --define "gdac_version $version" \
    --define 'source_date_epoch_from_changelog 0' \
    --define 'use_source_date_epoch_as_buildtime 1' \
    --define 'clamp_mtime_to_source_date_epoch 1' \
    packaging/gdac.spec
mv "$work/rpmbuild/RPMS/$rpmarch/gdac-$version-1.$rpmarch.rpm" "$rpm"

# Some RPM toolchains strip Go executables by default. Verify the actual
# payload of each package against the two binaries in the release archive.
[[ $(dpkg-deb -f "$deb" Version) == "$version-1" ]]
[[ $(dpkg-deb -f "$deb" Architecture) == "$arch" ]]
[[ $(rpm -qp --qf '%{VERSION}-%{RELEASE}.%{ARCH}' "$rpm") == "$version-1.$rpmarch" ]]
dpkg-deb -x "$deb" "$work/deb"
mkdir "$work/rpm"
(cd "$work/rpm" && rpm2cpio "$rpm" | cpio --quiet -id --no-absolute-filenames)
for format in deb rpm; do
    cmp "$root/RELEASE_NOTES.md" "$work/$format/usr/share/doc/gdac/RELEASE_NOTES.md"
    for cmd in gdac gdacd; do
        installed="$work/$format/usr/bin/$cmd"
        test -x "$installed"
        cmp "$root/bin/$cmd" "$installed"
    done
done
