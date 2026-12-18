package records

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// SessionHealth resolves the provider's owner and collects the same physical
// catalog and frontend evidence used by its native session planner.
func SessionHealth(engine string, opts map[string][]string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	var owner string
	var failures []doc
	switch engine {
	case "pi":
		owner, _, err = piRoots(opts, home)
		if err == nil {
			_, failures = piCatalog(opts, home)
		}
	case "claude":
		owner, err = pathFor(first(arg(opts, "claude_config_dir"), os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), home)
		if err == nil {
			_, failures = claudeCatalog(opts, home)
		}
	default:
		return "", errors.New("unsupported session provider")
	}
	if err != nil {
		return "", err
	}
	if len(failures) != 0 {
		issues := []string{}
		for _, f := range failures {
			if s := stringAt(f, "message"); s != "" {
				issues = append(issues, s)
			}
		}
		return canonical(owner), errors.New(strings.Join(issues, "; "))
	}
	return canonical(owner), providerGuard(opts, home)
}
