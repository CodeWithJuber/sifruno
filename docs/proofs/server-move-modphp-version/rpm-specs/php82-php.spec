Name:           php82-php
Version:        8.2.36
Release:        1.sifrunotest
Summary:        Sifruno test package: Remi's php82 collection's mod_php layout
License:        MIT
BuildArch:      noarch
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none

%description
Test-only package. Like Remi's php82-php, it owns a stand-in module in
/opt/remi/php82/root and a link to it, libphp82.so, in Apache's module folder.

%install
mkdir -p %{buildroot}/opt/remi/php82/root/usr/lib64/httpd/modules %{buildroot}/usr/lib64/httpd/modules
printf 'stand-in, not a real module\n' > %{buildroot}/opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so
ln -s /opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so %{buildroot}/usr/lib64/httpd/modules/libphp82.so

%files
/opt/remi/php82/root/usr/lib64/httpd/modules/libphp.so
/usr/lib64/httpd/modules/libphp82.so
