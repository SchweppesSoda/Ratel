// Package connection binds a Claude provider to an explicitly selected Paseo or T3 configuration.
package connection

import (
	"bytes"
	"encoding/json"
	"io"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

type code string

func (c code) Error() string { return string(c) }

const schemaError = code("unknown_config_schema")
const limit = 256 << 10

// A changed config retains the candidate's key order. Both the approved output
// hash and the file a user reviews depend on whitespace and insertion order.
type object struct {
	keys   []string
	values map[string]any
}

func empty() *object { return &object{values: map[string]any{}} }
func (o *object) set(k string, v any) {
	if _, ok := o.values[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.values[k] = v
}
func (o *object) child(k string) (*object, error) {
	if v, ok := o.values[k]; ok {
		child, ok := v.(*object)
		if !ok {
			return nil, schemaError
		}
		return child, nil
	}
	child := empty()
	o.set(k, child)
	return child, nil
}
func parseValue(d *json.Decoder) (any, error) {
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		o := empty()
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			v, e := parseValue(d)
			if e != nil {
				return nil, e
			}
			o.set(k.(string), v)
		}
		_, e = d.Token()
		return o, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := parseValue(d)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	default:
		return t, nil
	}
}
func writeValue(b *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case *object:
		b.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			raw, e := legacy.CanonicalJSON(k)
			if e != nil {
				return e
			}
			b.Write(raw)
			b.WriteByte(':')
			if e = writeValue(b, t.values[k]); e != nil {
				return e
			}
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, el := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if e := writeValue(b, el); e != nil {
				return e
			}
		}
		b.WriteByte(']')
	default:
		raw, e := legacy.CanonicalJSON(v)
		if e != nil {
			return e
		}
		b.Write(raw)
	}
	return nil
}
func state(old, requested string) string {
	if old == "" {
		return "unset"
	}
	if old == requested {
		return "same"
	}
	return "different"
}
func update(o *object, key, value string) (string, error) {
	old, exists := o.values[key]
	s, ok := old.(string)
	if exists && !ok {
		return "", schemaError
	}
	o.set(key, value)
	return state(s, value), nil
}
func enabled(o *object) (bool, error) {
	val, exists := o.values["enabled"]
	if !exists {
		return true, nil
	}
	b, ok := val.(bool)
	if !ok {
		return false, schemaError
	}
	return b, nil
}

type doc = map[string]any

func patchPaseo(root *object, provider, binary, home string) (doc, error) {
	if root.values["version"] != json.Number("1") {
		return nil, schemaError
	}
	agents, e := root.child("agents")
	if e != nil {
		return nil, e
	}
	providers, e := agents.child("providers")
	if e != nil {
		return nil, e
	}
	_, exists := providers.values[provider]
	slot, e := providers.child(provider)
	if e != nil {
		return nil, code("provider_conflict")
	}
	if !exists {
		slot.set("extends", "claude")
		slot.set("label", "Claude (Cindy)")
	}
	if slot.values["extends"] != "claude" {
		return nil, code("provider_conflict")
	}
	label, _ := slot.values["label"].(string)
	if strings.TrimSpace(label) == "" {
		return nil, schemaError
	}
	cmd := []any{binary}
	before := ""
	if val, exists := slot.values["command"]; exists {
		args, ok := val.([]any)
		if !ok || len(args) == 0 {
			return nil, schemaError
		}
		for _, v := range args {
			if _, ok := v.(string); !ok {
				return nil, schemaError
			}
		}
		before = args[0].(string)
		cmd = append(cmd, args[1:]...)
	}
	slot.set("command", cmd)
	env, e := slot.child("env")
	if e != nil {
		return nil, e
	}
	for _, k := range env.keys {
		if runtime.GOOS == "windows" && strings.EqualFold(k, "CLAUDE_CONFIG_DIR") && k != "CLAUDE_CONFIG_DIR" {
			return nil, code("provider_conflict")
		}
	}
	active, e := enabled(slot)
	if e != nil {
		return nil, e
	}
	h, e := update(env, "CLAUDE_CONFIG_DIR", home)
	if e != nil {
		return nil, e
	}
	return doc{"provider_created": !exists, "provider_enabled": active, "command_executable": state(before, binary), "retained_argument_count": len(cmd) - 1, "CLAUDE_CONFIG_DIR": h}, nil
}
func patchT3(root *object, provider, binary, home string) (doc, error) {
	known := len(root.keys) == 0
	for _, k := range root.keys {
		switch k {
		case "version", "providers":
			return nil, schemaError
		case "providerInstances", "defaultRuntimeMode", "enableProviderUpdateChecks", "projectSettingsOverrides", "worktreesDirectory":
			known = true
		}
	}
	if !known {
		return nil, schemaError
	}
	providers, e := root.child("providerInstances")
	if e != nil {
		return nil, e
	}
	_, exists := providers.values[provider]
	slot, e := providers.child(provider)
	if e != nil {
		return nil, code("provider_conflict")
	}
	if !exists {
		slot.set("driver", "claudeAgent")
	}
	if slot.values["driver"] != "claudeAgent" {
		return nil, code("provider_conflict")
	}
	conf, e := slot.child("config")
	if e != nil {
		return nil, e
	}
	a, e := enabled(slot)
	if e != nil {
		return nil, e
	}
	b, e := enabled(conf)
	if e != nil {
		return nil, e
	}
	exe, e := update(conf, "binaryPath", binary)
	if e != nil {
		return nil, e
	}
	h, e := update(conf, "homePath", home)
	if e != nil {
		return nil, e
	}
	return doc{"provider_created": !exists, "provider_enabled": a && b, "binaryPath": exe, "homePath": h}, nil
}
func render(raw []byte, target, provider, binary, home string) ([]byte, doc, error) {
	v, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, nil, code("invalid_config")
	}
	if _, ok := v.(doc); !ok {
		return nil, nil, schemaError
	}
	bom := []byte{0xef, 0xbb, 0xbf}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, bom)))
	d.UseNumber()
	v, e = parseValue(d)
	if e != nil {
		return nil, nil, code("invalid_config")
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, nil, code("invalid_config")
	}
	root := v.(*object)
	var review doc
	if target == "paseo" {
		review, e = patchPaseo(root, provider, binary, home)
	} else {
		review, e = patchT3(root, provider, binary, home)
	}
	if e != nil {
		return nil, nil, e
	}
	if review["provider_created"] == false && ((review["binaryPath"] == "same" && review["homePath"] == "same") || (review["command_executable"] == "same" && review["CLAUDE_CONFIG_DIR"] == "same")) {
		return raw, review, nil
	}
	var compact, pretty bytes.Buffer
	if e = writeValue(&compact, root); e != nil {
		return nil, nil, code("invalid_config")
	}
	if e = json.Indent(&pretty, compact.Bytes(), "", "  "); e != nil {
		return nil, nil, code("invalid_config")
	}
	pretty.WriteByte('\n')
	output := pretty.Bytes()
	if bytes.Contains(raw, []byte("\r\n")) {
		output = bytes.ReplaceAll(output, []byte("\n"), []byte("\r\n"))
	}
	if bytes.HasPrefix(raw, bom) {
		output = append(bom, output...)
	}
	if len(output) > limit {
		return nil, nil, code("config_too_large")
	}
	return output, review, nil
}
