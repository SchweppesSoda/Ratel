package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

func (d *t3data) bind(ctx context.Context, tx *sql.Tx, source string, m *explicitManifest) error {
	if d.peers != 0 {
		return errors.New("t3code_peer_environment_closure_unqualified")
	}
	engines := map[string]string{}
	for id, s := range m.stores {
		engines[id] = s.engine
	}
	handles, e := t3binding.ExplicitReferences(ctx, tx, m.root, engines, m.agy.rows, m.agy.settings)
	if e != nil {
		if strings.HasPrefix(e.Error(), "t3code_") || strings.HasPrefix(e.Error(), "antigravity_cli_") {
			return e
		}
		return errors.New("t3code_explicit_reference_unqualified: " + e.Error())
	}
	profile, e := legacy.PhysicalPath(m.root)
	if e != nil {
		return e
	}
	d.refs = map[string][]doc{}
	for id, values := range handles {
		s := m.stores[id]
		driver := s.engine
		if driver == "claude" {
			driver = "claudeAgent"
		}
		for _, value := range values {
			nativeID, path := value, ""
			if s.engine == "pi" {
				nativeID, path = "", value
			}
			key, e := s.record("t3code", nativeID, path, "")
			if e != nil {
				return e
			}
			binding := sha(python([]any{profile, []string{id, driver, value}, key}, true))
			d.refs[id] = append(d.refs[id], qualifiedReference("t3code", source, id, driver, "provider-native", value, binding, key))
		}
	}
	return nil
}

func (m *explicitManifest) paseoReferences(rows []paseo.Row) (map[string][]doc, error) {
	profile, e := legacy.PhysicalPath(m.root)
	if e != nil {
		return nil, e
	}
	out := map[string][]doc{}
	for _, row := range rows {
		s, ok := m.stores[row.ID]
		if !ok || s.engine != row.Provider {
			return nil, errors.New("paseo_agent_native_root_unbound")
		}
		if s.engine == "antigravity" {
			if e := m.agy.paseoLaunch(row); e != nil {
				return nil, e
			}
		}
		names := map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR", "pi": "PI_CODING_AGENT_DIR"}
		expected := s.root
		if s.engine == "pi" {
			expected = s.agent
		}
		if override, given := row.LaunchPaths[names[s.engine]]; given {
			p, e := legacy.PhysicalPath(override)
			want, werr := legacy.PhysicalPath(expected)
			if hostfs.Local(override) == "" || e != nil || werr != nil || want != p {
				return nil, errors.New("paseo_launch_environment_binding_conflict")
			}
		}
		var ids, paths []string
		for _, h := range row.References {
			if h.Provider != s.engine {
				return nil, errors.New("paseo_agent_handle_conflict")
			}
			switch h.Kind {
			case "id":
				if !slices.Contains(ids, h.Value) {
					ids = append(ids, h.Value)
				}
			case "path":
				if !slices.Contains(paths, h.Value) {
					paths = append(paths, h.Value)
				}
			default:
				return nil, errors.New("paseo_agent_handle_conflict")
			}
		}
		if len(row.References) == 0 {
			continue
		}
		if len(ids) > 1 || len(paths) > 1 || (s.engine == "pi") != (len(paths) == 1) {
			return nil, errors.New("paseo_agent_handle_conflict")
		}
		var id, path string
		if len(ids) == 1 {
			id = ids[0]
		}
		if len(paths) == 1 {
			path = paths[0]
		}
		record, e := s.record("paseo", id, path, row.Cwd)
		if e != nil {
			return nil, e
		}
		rel, e := filepath.Rel(m.root, row.SourcePath)
		if e != nil || !filepath.IsLocal(rel) {
			return nil, errors.New("paseo_agent_source_unverified")
		}
		for _, h := range row.References {
			key := string(python([]any{"paseo", profile, filepath.ToSlash(rel), row.ID, h.Locator, record}, true))
			out[row.ID] = append(out[row.ID], qualifiedReference("paseo", row.SourcePath, row.ID, row.Provider, h.Locator, h.Value, key, record))
		}
	}
	return out, nil
}
