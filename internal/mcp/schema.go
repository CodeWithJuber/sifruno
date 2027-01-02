package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

var timeType = reflect.TypeFor[time.Time]()

// Schema is the JSON Schema of a tool's answer, read from the struct that
// holds it: json gives a field's name and omitempty or omitzero that it may be
// left out, doc says what it is.
func Schema(answer any) json.RawMessage {
	text, err := json.Marshal(schemaOf(reflect.TypeOf(answer)))
	if err != nil {
		panic(err)
	}
	return text
}

func schemaOf(t reflect.Type) object {
	if t == timeType {
		return object{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return schemaOf(t.Elem())
	case reflect.Bool:
		return object{"type": "boolean"}
	case reflect.String:
		return object{"type": "string"}
	case reflect.Float64:
		return object{"type": "number"}
	case reflect.Int, reflect.Int64, reflect.Uint64:
		return object{"type": "integer"}
	case reflect.Slice:
		return object{"type": "array", "items": schemaOf(t.Elem())}
	case reflect.Struct:
		properties, required := object{}, []string{}
		for i := range t.NumField() {
			field := t.Field(i)
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "" {
				panic("mcp: " + t.Name() + "." + field.Name + " has no name")
			}
			property := schemaOf(field.Type)
			if doc := field.Tag.Get("doc"); doc != "" {
				property["description"] = doc
			}
			properties[name] = property
			if !strings.Contains(options, "omit") {
				required = append(required, name)
			}
		}
		return object{"type": "object", "additionalProperties": false, "properties": properties, "required": required}
	}
	panic("mcp: no schema for " + t.String())
}
