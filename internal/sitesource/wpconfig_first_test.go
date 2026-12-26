package sitesource

import (
	"errors"
	"strings"
	"testing"
)

// PHP keeps the first define of a constant. A later, plain one must never be
// read for it, and what only looks like a define in a string is none.
func TestWPConfigReadsTheDefinePHPKeeps(t *testing.T) {
	const rest = "define('DB_USER', 'u');\ndefine('DB_PASSWORD', 'p');\ndefine('DB_HOST', 'localhost');\n"
	const plain = "define('DB_NAME', 'c');\n"
	for name, c := range map[string]struct{ head, tail, want string }{
		// Ordinary files, read as before.
		"plain":                      {"", "", "c"},
		"wp-config-sample":           {"/** The name of the database */\n", "$table_prefix = 'wp_';\ndefine( 'WP_DEBUG', false );\nif ( ! defined( 'ABSPATH' ) ) {\n\tdefine( 'ABSPATH', __DIR__ . '/' );\n}\n", "c"},
		"commented out":              {"/*\ndefine('DB_NAME', getenv('OLD'));\n*/\n# define('DB_NAME', OLD);\n// define('DB_NAME', OLD);\n", "", "c"},
		"another host, in an if":     {"if ($_SERVER['HTTP_HOST'] === 'dev.test') {\n\tdefine('DB_NAME', 'dev');\n} else {\n", "}\n", "dev"},
		"a later expression":         {"", "if (getenv('CI')) define('DB_NAME', getenv('CI_DB'));\n", "c"},
		"an apostrophe in a heredoc": {"$x = <<<X\ndon't\n/* nor this\nX;\n", "", "c"},
		"in a string":                {"$x = '\ndefine(\"DB_NAME\", \"evil\");\n';\n", "", "c"},
		"in a heredoc":               {"$x = <<<X\ndefine('DB_NAME', 'evil');\nX;\n", "", "c"},
		"in a nowdoc":                {"$x = <<<'X'\n  define('DB_NAME', 'evil');\n  X;\n", "", "c"},
		// Refused: what PHP keeps is not the plain define.
		"an expression first": {"define('DB_NAME', 'liv'.'e');\n", "", ""},
		"a one-line if first": {"if (getenv('X')) define('DB_NAME', getenv('X'));\n", "", ""},
		"DEFINE first":        {"DEFINE ( 'DB_NAME', NAME );\n", "", ""},
		"the user":            {"define('DB_USER', NAME);\n", "", ""},
	} {
		data := "<?php\n" + c.head + plain + rest + c.tail
		got, err := ParseWPConfig([]byte(data))
		if c.want == "" {
			if !errors.Is(err, ErrWPConfig) {
				t.Errorf("%s: read %q", name, got.Name)
			}
			continue
		}
		if err != nil || got.Name != c.want {
			t.Errorf("%s: %q %v", name, got.Name, err)
			continue
		}
		out, err := RewriteWPConfig([]byte(data), "acct_n", "acct_u")
		if err != nil || !strings.Contains(string(out), "define('DB_NAME', 'acct_n');") || strings.Contains(string(out), "'evil', ") || strings.Count(string(out), "evil") != strings.Count(data, "evil") {
			t.Errorf("%s: rewrite %v\n%s", name, err, out)
		}
	}
}
