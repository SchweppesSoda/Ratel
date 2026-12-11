package native

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Independent sources stay reserved until the frontend commit. For an
// embedded home, the second release drops its path fence just before the
// containing profile is sealed. Name reservations stay in the shared TxF.
func guardJointTransaction(z writeProof, tx *hostfs.FileTransaction) (func(), func(), error) {
	if err := z.validateSource(nil); err != nil {
		return nil, nil, err
	}
	paths := append([]string{}, z.protected...)
	var releaseHome func()
	if tx != nil {
		relative, err := filepath.Rel(z.frontend.profile, z.root)
		if z.frontend.client != "cindy" || err != nil || !filepath.IsLocal(relative) || relative == "." {
			return nil, nil, unproven
		}
		releaseHome, err = hostfs.FenceDirectory(z.root)
		if err != nil {
			return nil, nil, err
		}
	}
	// The Desktop transaction already holds the JSON, catalog and ownership names.
	if z.frontend.client != "native" {
		for _, name := range append(desktopSources(), ".orca-managed-home", "sqlite") {
			if name == ".orca-managed-home" && z.frontend.ownsOrcaMarker(z.root) {
				continue
			}
			path := filepath.Join(z.root, name)
			if tx == nil {
				paths = append(paths, path)
			} else if err := tx.Reserve(path); err != nil {
				// A separate TxF resource below the profile would prevent
				// its final membership lease even after native completion.
				releaseHome()
				return nil, nil, err
			}
		}
	}
	release, err := reserveJointSources(paths)
	return release, releaseHome, err
}

func reserveJointSources(paths []string) (func(), error) {
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		return nil, err
	}
	held := map[string]func(){}
	release := func() {
		tx.Close()
		for _, close := range held {
			close()
		}
	}
	reserved := map[string]bool{}
	reserve := func(path string) error {
		for {
			parent := filepath.Dir(path)
			if parent == path {
				return unproven
			}
			if _, e := os.Lstat(parent); errors.Is(e, os.ErrNotExist) {
				path = parent
				continue
			} else if e != nil {
				return e
			}
			if held[parent] == nil {
				close, e := hostfs.FenceDirectory(parent)
				if e != nil {
					return e
				}
				held[parent] = close
			}
			key := legacy.PathSpelling(path)
			if reserved[key] {
				return nil
			}
			reserved[key] = true
			return tx.Reserve(path)
		}
	}
	for _, path := range paths {
		if err = reserve(path); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}
