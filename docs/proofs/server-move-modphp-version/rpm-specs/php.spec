Name:           php
Version:        8.2.27
Release:        1.sifrunotest
Summary:        Sifruno test package: a stand-in at RHEL's mod_php path
License:        MIT
BuildArch:      noarch
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none

%description
Test-only package. It owns a stand-in file (not a real module) where
RHEL's php package puts mod_php, so rpm -qf can be asked who installed it.

%install
mkdir -p %{buildroot}/usr/lib64/httpd/modules
printf 'stand-in, not a real module\n' > %{buildroot}/usr/lib64/httpd/modules/libphp.so

%files
/usr/lib64/httpd/modules/libphp.so
