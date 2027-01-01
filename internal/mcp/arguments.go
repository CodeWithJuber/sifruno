package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Argument is one argument of a tool: a text of 1 to Max characters, or a
// whole number from Min to Max. The schema a client gets and the check of what
// it sends both come from here, so they cannot differ.
type Argument struct {
	Name, Description string
	Whole             bool
	Min, Max          int
	Required          bool
}

// Values are a call's arguments after the check.
type Values map[string]any

// Text is the argument's text, or "" when it was not given.
func (v Values) Text(name string) string { s, _ := v[name].(string); return s }

// Whole is the argument's number, or other when it was not given.
func (v Values) Whole(name string, other int) int {
	if n, given := v[name].(int); given {
		return n
	}
	return other
}

func inputSchema(arguments []Argument) object {
	schema := object{"type": "object", "additionalProperties": false}
	if len(arguments) == 0 {
		return schema
	}
	properties, required := object{}, []string{}
	for _, a := range arguments {
		if a.Whole {
			properties[a.Name] = object{"type": "integer", "description": a.Description, "minimum": a.Min, "maximum": a.Max}
		} else {
			properties[a.Name] = object{"type": "string", "description": a.Description, "minLength": 1, "maxLength": a.Max}
		}
		if a.Required {
			required = append(required, a.Name)
		}
	}
	schema["properties"] = properties
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func readArguments(arguments []Argument, given json.RawMessage) (Values, error) {
	var sent raw
	// Some clients send null for none.
	if string(given) == "null" {
		given = nil
	}
	if len(given) > 0 && (json.Unmarshal(given, &sent) != nil || sent == nil) {
		return nil, &Refusal{"The arguments must be one object."}
	}
	for name := range sent {
		if !slices.ContainsFunc(arguments, func(a Argument) bool { return a.Name == name }) {
			if len(arguments) == 0 {
				return nil, &Refusal{"This tool takes no arguments."}
			}
			names := make([]string, len(arguments))
			for i, a := range arguments {
				names[i] = a.Name
			}
			return nil, &Refusal{"This tool takes only these arguments: " + strings.Join(names, ", ") + "."}
		}
	}
	out := Values{}
	for _, a := range arguments {
		value, found := sent[a.Name]
		if !found {
			if a.Required {
				return nil, &Refusal{"The argument " + a.Name + " is missing."}
			}
			continue
		}
		if a.Whole {
			var n *int
			if json.Unmarshal(value, &n) != nil || n == nil || *n < a.Min || *n > a.Max {
				return nil, &Refusal{fmt.Sprintf("%s must be a whole number from %d to %d.", a.Name, a.Min, a.Max)}
			}
			out[a.Name] = *n
			continue
		}
		text, ok := readText(value)
		if !ok || text == "" || utf8.RuneCountInString(text) > a.Max {
			return nil, &Refusal{fmt.Sprintf("%s must be a text of 1 to %d characters.", a.Name, a.Max)}
		}
		out[a.Name] = text
	}
	return out, nil
}
