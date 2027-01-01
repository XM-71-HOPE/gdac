#!/usr/bin/env bash
# Run from a clean, tagged checkout on Linux. Never publish or move a tag.
set -euo pipefail
export LC_ALL=C
umask 022
fail() { echo "release: $*" >&2; exit 1; }

version=$(git describe --tags --exact-match --match 'v[0-9]*' HEAD) || fail "check out the release tag first"
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta)\.[0-9]+)?$ ]] || fail "unexpected release tag $version"
revision=$(git rev-parse HEAD)
epoch=$(git show -s --format=%ct HEAD)
[[ -z $(git status --porcelain) ]] || fail "build from a clean checkout"
for tool in dpkg-deb rpmbuild rpm rpm2cpio cpio; do
    command -v "$tool" >/dev/null || fail "install $tool to build Linux packages"
done
export SOURCE_DATE_EPOCH=$epoch

out="bin/releases/$version"
[[ ! -e $out ]] || fail "$out already exists"
mkdir -p bin/releases
tmp=$(mktemp -d bin/releases/.build.XXXXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/dist"
git archive --prefix="gdac-$version/" "$revision" | gzip -n > "$tmp/dist/gdac-$version-source.tar.gz"

# Build both programs together. Include the notices for the modules used by
# either program, plus the toolchain license (installed separately on Fedora).
export GOOS=linux CGO_ENABLED=0 GOWORK=off GOFLAGS='' GOAMD64=v1 GOARM64=v8.0
go_license=$(go env GOROOT)
if [[ ! -f "$go_license/LICENSE" ]]; then go_license=/usr/share/licenses/golang; fi
for arch in amd64 arm64; do
    export GOARCH=$arch
    name="gdac-$version-linux-$arch"
    root="$tmp/$name"
    mkdir -p "$root/bin"
    git archive "$revision" LICENSE README.md RELEASE_NOTES.md SECURITY.md OPERATIONS.md CONTRIBUTING.md DEVELOPMENT.md \
        examples skills tldr docs/design website/README.md website/src/content/docs | tar -xf - -C "$root"
    echo "$version" > "$root/VERSION"
    echo "$revision" > "$root/REVISION"
    go build -mod=readonly -buildvcs=true -trimpath -o "$root/bin/" ./cmd/gdac ./cmd/gdacd
    for cmd in gdac gdacd; do
        go version -m "$root/bin/$cmd" > "$tmp/buildinfo"
        awk -v tag="$version" -v rev="$revision" -v arch="$arch" '
            $1 == "mod" && $2 == "gdac" && $3 == tag {tagged=1}
            $2 == "vcs.revision=" rev {correct=1}
            $2 == "vcs.modified=false" {clean=1}
            $2 == "GOARCH=" arch {target=1}
            $2 ~ /^-tags=/ && /gdac_landlock_(lab|gpu)/ {lab=1}
            END {exit !(tagged && correct && clean && target && !lab)}
        ' "$tmp/buildinfo" || fail "unexpected build metadata for $name/$cmd"
    done
    {
        echo "Go runtime ($(go env GOVERSION))"
        cat "$go_license/LICENSE" "$go_license/PATENTS"
        go list -mod=readonly -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/gdac ./cmd/gdacd |
            sort -u | while read -r module release dir; do
                [[ -n $module ]] || continue
                printf '\n%s %s\n' "$module" "$release"
                [[ -f $dir/LICENSE || -f $dir/LICENSE.txt ]] || fail "missing license for $module"
                for file in "$dir"/{LICENSE,NOTICE,PATENTS}*; do
                    if [[ -f $file ]]; then cat "$file"; printf '\n'; fi
                done
            done
    } > "$root/THIRD-PARTY-NOTICES.txt"
    (cd "$root" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
    tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner --mode='u+rwX,go+rX,go-w' \
        -C "$tmp" -cf - "$name" | gzip -n > "$tmp/dist/$name.tar.gz"
    bash scripts/linux-packages.sh "$root" "$tmp/dist" "$arch"
done

(cd "$tmp/dist" && sha256sum *.deb *.rpm *.tar.gz > SHA256SUMS && sha256sum -c SHA256SUMS)
mv -T "$tmp/dist" "$out"
echo "Created $out from $revision"
