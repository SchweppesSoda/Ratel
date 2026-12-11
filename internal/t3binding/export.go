package t3binding

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf16"
)

// The saved manifest is read by both implementations. Preserve the producer's
// field order and ASCII JSON spelling, including non-BMP filesystem names.
func exportManifest(m object) ([]byte, error) {
	type native struct {
		Thread   string   `json:"thread_id"`
		Engine   string   `json:"engine"`
		Root     string   `json:"root"`
		Agent    string   `json:"agent_dir,omitempty"`
		Binary   string   `json:"codex_binary,omitempty"`
		Instance string   `json:"provider_instance_id,omitempty"`
		ACP      []string `json:"acp_runtime_binaries,omitempty"`
		Layout   string   `json:"native_layout,omitempty"`
		CLI      string   `json:"cli_binary,omitempty"`
		Home     string   `json:"cli_user_home,omitempty"`
	}
	type desktop struct {
		Root     string   `json:"root"`
		Binaries []string `json:"runtime_binaries"`
	}
	type manifest struct {
		Schema      string    `json:"schema_version"`
		Root        string    `json:"profile_root"`
		Environment string    `json:"environment_id"`
		Binaries    []string  `json:"runtime_binaries"`
		Stores      []native  `json:"native_stores"`
		Desktops    []desktop `json:"desktop_profiles"`
	}
	var projection manifest
	raw, e := json.Marshal(m)
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(raw, &projection); e != nil {
		return nil, e
	}
	var utf bytes.Buffer
	enc := json.NewEncoder(&utf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if e = enc.Encode(projection); e != nil {
		return nil, e
	}
	var ascii bytes.Buffer
	for _, r := range utf.String() {
		switch {
		case r < 127:
			ascii.WriteByte(byte(r))
		case r < 0x10000:
			fmt.Fprintf(&ascii, "\\u%04x", r)
		default:
			a, b := utf16.EncodeRune(r)
			fmt.Fprintf(&ascii, "\\u%04x\\u%04x", a, b)
		}
	}
	return ascii.Bytes(), nil
}
