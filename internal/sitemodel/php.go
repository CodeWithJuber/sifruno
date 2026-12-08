package sitemodel

import (
	"fmt"
	"strings"

	"sifruno/internal/htaccess"
)

// The model's PHP settings are the ones a copy carries: the vhost's
// phpIniOverride, with internal/htaccess's own rule (phpsettings.go,
// CarryPHP), never a .user.ini, which Sifruno's LSPHP does not read
// (docs/migration-design.md, "PHP settings"). A setting the rule does not
// carry is in NotCarried with the rule's reason, so the summary and the
// copy agree.

// HtaccessSettings reads php_value and php_flag lines from one .htaccess
// file, named where (for the item text, "public_html/.htaccess"). The
// admin forms are what only the server may set, so they do not move.
func (s *Site) HtaccessSettings(where string, data []byte) {
	f, err := htaccess.Parse(data)
	if err != nil {
		s.Skip("php", "The PHP settings in this .htaccess could not be read: it is larger than 1 MiB.", where)
		return
	}
	var walk func(nodes []*htaccess.Node)
	walk = func(nodes []*htaccess.Node) {
		for _, n := range nodes {
			if n.Kind == htaccess.KindSection {
				walk(n.Children)
				continue
			}
			if n.Kind != htaccess.KindDirective {
				continue
			}
			at := fmt.Sprintf("%s line %d", where, n.Line)
			switch name := strings.ToLower(n.Name); name {
			case "php_value", "php_flag":
				if len(n.Args) != 2 {
					s.Skip("php", "A "+name+" line does not have a name and one value, so it was not read.", at)
					continue
				}
				s.addSetting(n.Args[0], n.Args[1], name == "php_flag", at)
			case "php_admin_value", "php_admin_flag":
				setting := "line"
				if len(n.Args) > 0 {
					setting = clip(n.Args[0])
				}
				s.Skip("php", "The PHP setting "+setting+" is one only the old server's administrator could set; it does not move to the website's own settings.", at)
			}
		}
	}
	walk(f.Nodes)
}

// AddSetting carries one PHP setting from the source, as a php_value line
// gives it, or records why not.
func (s *Site) AddSetting(name, value, from string) {
	s.addSetting(name, value, false, from)
}

func (s *Site) addSetting(name, value string, flag bool, from string) {
	p, ok, why := htaccess.CarryPHP(name, value, flag)
	switch {
	case !ok && why == "":
		// It does nothing on either server.
	case !ok:
		s.Skip("php", "The PHP setting "+clip(name)+" is not carried: "+why+".", from)
	case len(s.PHP.Settings) >= MaxSettings:
		s.Skip("php", "The website has more PHP settings than one move carries; "+p.Name+" was not carried.", from)
	default:
		set := Setting{Name: p.Name, Value: p.Value, From: from}
		for i, old := range s.PHP.Settings {
			if old.Name == set.Name {
				// The later line wins, as it does in Apache and in PHP.
				s.PHP.Settings[i] = set
				return
			}
		}
		s.PHP.Settings = append(s.PHP.Settings, set)
	}
}
