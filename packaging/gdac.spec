# Package the static Go programs exactly as they appear in the tarball.
%global debug_package %{nil}
%global _build_id_links none
%global __os_install_post %{nil}
%global _binary_payload w7.zstdio

Name:           gdac
Version:        %{gdac_version}
Release:        1
Summary:        Schedule GPU and CPU jobs across Linux machines
License:        AGPL-3.0-or-later
URL:            https://github.com/XM-71-HOPE/gdac
ExclusiveArch:  x86_64 aarch64
Recommends:     bubblewrap

%description
GDAC schedules jobs on workstations and small clusters. This package
includes the gdac client, the gdacd node daemon and local examples.

%install
mkdir -p "%{buildroot}/usr"
cp -a "%{_sourcedir}/." "%{buildroot}/usr/"

%files
%{_bindir}/gdac
%{_bindir}/gdacd
%doc %{_datadir}/doc/gdac
%license %{_datadir}/licenses/gdac
