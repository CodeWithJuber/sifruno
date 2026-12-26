package cyberbackup

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
)

// Bounds on meta.xml's shape, beside maxMeta on its size. Its deepest value
// is metaFile/Databases/database/databaseUsers/password.
const (
	maxElements = 100000
	maxDepth    = 8
)

// element is one element of meta.xml: its text, or the elements in it.
type element struct {
	name  string
	text  []byte
	inner []*element
}

func badMeta() error {
	return &Refusal{"The backup's meta.xml could not be read as CyberPanel writes it. Make the backup again on the old server and upload it unchanged."}
}

// parseMeta reads meta.xml as CyberPanel's writer makes it: one root, plain
// elements and their text. A document type, an entity of its own, an
// attribute or a namespace is none of that and is refused, so nothing is
// ever expanded or fetched. Errors never carry the file's text: it holds
// password hashes.
func parseMeta(data []byte) (*element, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	var root *element
	var open []*element
	count := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, badMeta()
		}
		switch t := token.(type) {
		case xml.StartElement:
			if count++; count > maxElements || len(open) >= maxDepth || len(t.Attr) > 0 || t.Name.Space != "" {
				return nil, badMeta()
			}
			e := &element{name: t.Name.Local}
			switch {
			case len(open) > 0:
				parent := open[len(open)-1]
				if len(bytes.TrimSpace(parent.text)) > 0 {
					return nil, badMeta()
				}
				parent.text = nil
				parent.inner = append(parent.inner, e)
			case root != nil || e.name != "metaFile":
				return nil, badMeta()
			default:
				root = e
			}
			open = append(open, e)
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.CharData:
			switch {
			case len(open) > 0 && len(open[len(open)-1].inner) == 0:
				e := open[len(open)-1]
				e.text = append(e.text, t...)
			case len(bytes.TrimSpace(t)) > 0:
				return nil, badMeta()
			}
		case xml.Directive:
			return nil, badMeta()
		case xml.ProcInst:
			if t.Target != "xml" || root != nil {
				return nil, badMeta()
			}
		}
	}
	if root == nil || len(open) > 0 {
		return nil, badMeta()
	}
	return root, nil
}

// all are the elements of that name in e. A nil e has none.
func (e *element) all(name string) []*element {
	if e == nil {
		return nil
	}
	var out []*element
	for _, c := range e.inner {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

// one is the element of that name in e, nil when there is none. A second one
// is refused: nothing says which of the two the old server meant.
func (e *element) one(name string) (*element, error) {
	switch found := e.all(name); len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}
	return nil, badMeta()
}

// values are the texts of the named elements of e, each at most one, "" for
// one that is not there.
func (e *element) values(names ...string) ([]string, error) {
	out := make([]string, len(names))
	for i, name := range names {
		c, err := e.one(name)
		if err != nil {
			return nil, err
		}
		if c == nil {
			continue
		}
		if len(c.inner) > 0 {
			return nil, badMeta()
		}
		out[i] = strings.TrimSpace(string(c.text))
	}
	return out, nil
}

// list is the elements named item in the one element named group.
func (e *element) list(group, item string) ([]*element, error) {
	g, err := e.one(group)
	if err != nil {
		return nil, err
	}
	return g.all(item), nil
}
