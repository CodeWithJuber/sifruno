package pleskbackup

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"strings"
)

// Bounds on the shape of backup_info_*.xml, beside maxInfo on its size.
const (
	maxElements = 200000
	maxDepth    = 32
	maxAttrs    = 64
)

// element is one element of backup_info_*.xml: its attributes, its text and
// the elements in it.
type element struct {
	name  string
	attrs map[string]string
	text  []byte
	inner []*element
}

func badInfo() error {
	return &Refusal{"The backup's settings file (backup_info_DATE.xml) could not be read as Plesk writes it. Make the backup again on the old server and upload it unchanged."}
}

// parseInfo reads backup_info_*.xml. A document type is refused, so nothing
// is ever expanded or fetched. The text of a password element is never kept,
// and an error never carries the file's text: it holds passwords and keys.
func parseInfo(data []byte) (*element, error) {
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
			return nil, badInfo()
		}
		switch t := token.(type) {
		case xml.StartElement:
			if count++; count > maxElements || len(open) >= maxDepth || len(t.Attr) > maxAttrs {
				return nil, badInfo()
			}
			e := &element{name: t.Name.Local}
			for _, a := range t.Attr {
				if a.Name.Space != "" || a.Name.Local == "xmlns" {
					continue
				}
				if _, twice := e.attrs[a.Name.Local]; twice {
					return nil, badInfo()
				}
				if e.attrs == nil {
					e.attrs = map[string]string{}
				}
				e.attrs[a.Name.Local] = a.Value
			}
			switch {
			case len(open) > 0:
				parent := open[len(open)-1]
				parent.inner = append(parent.inner, e)
			case root != nil || e.name != "migration-dump":
				return nil, badInfo()
			default:
				root = e
			}
			open = append(open, e)
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.CharData:
			if len(open) == 0 {
				if len(bytes.TrimSpace(t)) > 0 {
					return nil, badInfo()
				}
				continue
			}
			if e := open[len(open)-1]; e.name != "password" {
				e.text = append(e.text, t...)
			}
		case xml.Directive:
			return nil, badInfo()
		}
	}
	if root == nil || len(open) > 0 {
		return nil, badInfo()
	}
	return root, nil
}

// attr is an attribute's value, "" when it is not there. A nil e has none.
func (e *element) attr(name string) string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.attrs[name])
}

// all are the elements of that name in e, down the path ("sites/site"). A
// nil e has none.
func (e *element) all(path string) []*element {
	if e == nil {
		return nil
	}
	name, rest, deeper := strings.Cut(path, "/")
	var out []*element
	for _, c := range e.inner {
		switch {
		case c.name != name:
		case deeper:
			out = append(out, c.all(rest)...)
		default:
			out = append(out, c)
		}
	}
	return out
}

// one is the element at the path in e, nil when there is none. A second one
// is refused: nothing says which of the two Plesk meant.
func (e *element) one(path string) (*element, error) {
	switch found := e.all(path); len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}
	return nil, badInfo()
}

// value is e's text as its encoding attribute says it is written: plain
// or base64. ok is false for any other encoding and for broken base64.
func (e *element) value() (text []byte, ok bool) {
	if e == nil {
		return nil, true
	}
	switch e.attr("encoding") {
	case "", "plain":
		return bytes.TrimSpace(e.text), true
	case "base64":
		out, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(e.text)), ""))
		return bytes.TrimSpace(out), err == nil
	}
	return nil, false
}
