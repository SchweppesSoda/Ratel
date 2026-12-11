// Package remote implements the lam.remote-records.v1 transport.
package remote

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

const (
	protocol   = "lam.remote-records.v1"
	diagnostic = "lam.remote-doctor.v1"
	localOwner = "@local"
	maxRequest = 64 << 10
	maxReply   = 16 << 20
)

var (
	hostPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)
	hashPattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	opPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	taskPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	versionPattern = regexp.MustCompile(`^[0-9][A-Za-z0-9.!+_-]{0,79}$`)
)

func str(v any) string            { s, _ := v.(string); return s }
func has(q object, k string) bool { _, ok := q[k]; return ok }
func oneOf(value string, names ...string) bool {
	for _, n := range names {
		if n == value {
			return true
		}
	}
	return false
}
func cleanString(s string) bool { return strings.IndexFunc(s, func(r rune) bool { return r < 32 }) < 0 }
func plainText(v any) bool      { s, ok := v.(string); return ok && cleanString(s) }

// CPython uses sorted keys and literal UTF-8, including U+2028/2029.
func canonical(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if i+6 <= len(raw) {
				switch string(raw[i+1 : i+6]) {
				case "u2028":
					out = append(out, "\u2028"...)
					i += 5
					continue
				case "u2029":
					out = append(out, "\u2029"...)
					i += 5
					continue
				}
			}
			out = append(out, raw[i], raw[i+1])
			i++
			continue
		}
		out = append(out, raw[i])
	}
	return out, nil
}

func digest(v any) string {
	b, err := canonical(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func strictValue(d *json.Decoder, depth int) (any, error) {
	if depth > 256 {
		return nil, errors.New("remote_json_nesting_limit")
	}
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		obj := object{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			k, ok := key.(string)
			if !ok || has(obj, k) {
				return nil, errors.New("duplicate_json_key")
			}
			obj[k], err = strictValue(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return obj, err
	case json.Delim('['):
		values := []any{}
		for d.More() {
			item, err := strictValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			values = append(values, item)
		}
		_, err = d.Token()
		return values, err
	default:
		return tok, nil
	}
}

func decode(data []byte) (object, error) {
	if !utf8.Valid(data) || !validUnicodeEscapes(data) {
		return nil, errors.New("remote_json_invalid_utf8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	value, err := strictValue(d, 0)
	if err != nil {
		return nil, errors.New("remote_json_invalid")
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("remote_json_invalid")
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("remote_request_invalid")
	}
	return obj, nil
}

// Refuse unmatched surrogate escapes: Go would replace them by U+FFFD
// before request hashing, making two different wire locators identical.
func validUnicodeEscapes(raw []byte) bool {
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		if i+5 > len(raw) {
			return false
		}
		u, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if u >= 0xdc00 && u <= 0xdfff {
			return false
		}
		if u < 0xd800 || u > 0xdbff {
			continue
		}
		if i+7 > len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		lo, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if e != nil || lo < 0xdc00 || lo > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}

func validate(q object, executor bool) error {
	verb, client, dest := str(q["verb"]), str(q["client"]), str(q["destination"])
	keys := []string{"protocol", "verb", "client", "root", "destination"}
	if has(q, "offline_joint") {
		keys = append(keys, "offline_joint")
		if q["offline_joint"] != jointGuard || executor || dest == localOwner || !oneOf(client, "native", "t3code", "paseo", "orca") ||
			!oneOf(verb, "plan", "status", "verify", "apply") || has(q, "record_ids") || has(q, "cindy_hosted") || has(q, "provider_only") ||
			has(q, "controller_approval") && !oneOf(client, "orca", "native") {
			return errors.New("remote_joint_scope_invalid")
		}
		if verb == "plan" {
			if q["frontend_only"] != false || str(q["codex_bin"]) == "" || oneOf(client, "t3code", "paseo") != (str(q["bindings"]) != "") {
				return errors.New("remote_joint_binding_required")
			}
			if client == "native" {
				keys = append(keys, "cindy_task")
				if !taskPattern.MatchString(str(q["cindy_task"])) {
					return errors.New("remote_joint_cindy_task_required")
				}
			}
		}
	}
	if has(q, "cindy_hosted") {
		keys = append(keys, "cindy_hosted")
		h, _ := q["cindy_hosted"].(map[string]any)
		sel := "task_id"
		if executor && has(h, "host_session_id") {
			sel = "host_session_id"
		}
		if verb != "plan" || !oneOf(client, "pi", "native", "claude") || len(h) != 3 || !has(h, "profile") || !plainText(h["profile"]) || !taskPattern.MatchString(str(h[sel])) || !hashPattern.MatchString(str(h["controller_device"])) {
			return errors.New("cindy_hosted_request_invalid")
		}
	}
	if has(q, "pi_agent_dir") {
		keys = append(keys, "pi_agent_dir")
		if client != "pi" || str(q["pi_agent_dir"]) == "" || !plainText(q["pi_agent_dir"]) {
			return errors.New("remote_pi_agent_directory_invalid")
		}
	}
	if verb != "records" && verb != "doctor" {
		keys = append(keys, "owner")
	}
	if has(q, "record_ids") {
		// The singular and tree wire shapes are disjoint. Old workers cannot
		// silently treat a tree request as a request for one of its leaves.
		if client != "native" || !oneOf(verb, "plan", "apply", "verify") || executor || has(q, "cindy_hosted") ||
			has(q, "controller_approval") || q["frontend_only"] == true || len(nativeTreeIDs(q["record_ids"])) < 2 {
			return errors.New("remote_exact_native_tree_required")
		}
		keys = append(keys, "record_ids")
	} else if verb == "plan" {
		keys = append(keys, "record_id")
	}
	if verb == "plan" {
		keys = append(keys, "frontend_only", "bindings", "codex_bin")
		if has(q, "provider_only") {
			if q["provider_only"] != true || !oneOf(client, "t3code", "paseo") || q["frontend_only"] == true {
				return errors.New("remote_provider_only_scope_invalid")
			}
			keys = append(keys, "provider_only")
		}
	}
	if oneOf(verb, "apply", "status", "verify") {
		keys = append(keys, "operation_id", "approval")
	}
	if verb == "apply" {
		keys = append(keys, "clients_closed")
		if has(q, "controller_approval") {
			keys = append(keys, "controller_approval")
		}
	}
	local := dest == localOwner && verb != "doctor" && (oneOf(client, "native", "pi", "claude", "t3code", "paseo") || client == "orca" && verb == "records") && !has(q, "controller_approval") && !has(q, "cindy_hosted")
	root := str(q["root"])
	if len(q) != len(keys) || q["protocol"] != protocol || !oneOf(verb, "records", "doctor", "plan", "apply", "status", "verify") || !oneOf(client, "cindy", "t3code", "paseo", "orca", "native", "pi", "claude") || !local && !hostPattern.MatchString(dest) || root == "" || utf8.RuneCountInString(root) > 32767 || !cleanString(root) {
		return errors.New("remote_request_invalid")
	}
	for _, k := range keys {
		if !has(q, k) {
			return errors.New("remote_request_invalid")
		}
	}
	for _, k := range []string{"owner", "approval", "controller_approval"} {
		if has(q, k) && !hashPattern.MatchString(str(q[k])) {
			return errors.New("remote_binding_invalid")
		}
	}
	for _, k := range []string{"clients_closed", "frontend_only"} {
		if has(q, k) {
			if _, ok := q[k].(bool); !ok {
				return errors.New("remote_scope_invalid")
			}
		}
	}
	if has(q, "operation_id") && !opPattern.MatchString(str(q["operation_id"])) {
		return errors.New("Invalid operation ID")
	}
	if client == "cindy" && !oneOf(verb, "records", "doctor") {
		return errors.New("select_the_provider_on_its_execution_host")
	}
	if verb == "plan" {
		if b := q["bindings"]; b != nil && (!oneOf(client, "t3code", "paseo") || q["frontend_only"] == true || str(b) == "" || !plainText(b)) {
			return errors.New("remote_binding_manifest_invalid")
		}
		if b := q["codex_bin"]; b != nil && (!oneOf(client, "native", "orca") && q["provider_only"] != true && !has(q, "offline_joint") || !plainText(b)) {
			return errors.New("remote_codex_binary_invalid")
		}
		id := str(q["record_id"])
		if !has(q, "record_ids") && (id == "" || strings.TrimSpace(id) != id || utf8.RuneCountInString(id) > 512 || !cleanString(id)) {
			return errors.New("remote_exact_record_id_required")
		}
	}
	return nil
}
