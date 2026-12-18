package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// PublishOfflinePlan publishes the default approval and any exported copy
// together. Older single-frontend plans also accept a child before publication.
func PublishOfflinePlan(canonical, requested string, p doc, accept func() error) error {
	if !hashOK(p, "plan_sha256") || !local(canonical) || !local(requested) {
		return errors.New("invalid offline approval or destination")
	}
	destinations := []string{canonical}
	if !strings.EqualFold(canonical, requested) {
		if hostfs.NewProbe().Entry(requested).Status != "missing" {
			return errors.New("paseo_offline_output_already_exists_or_unverified")
		}
		release, e := hostfs.FenceDirectory(filepath.Dir(requested))
		if e != nil {
			return e
		}
		defer release()
		destinations = append(destinations, requested)
	}
	manager := filepath.Dir(filepath.Dir(canonical))
	release, e := hostfs.FenceDirectory(filepath.Dir(manager))
	if e != nil {
		return e
	}
	defer release()
	for _, dir := range []string{manager, filepath.Dir(canonical)} {
		if e = os.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return e
		}
		done, err := hostfs.FenceDirectory(dir)
		if err != nil {
			return err
		}
		defer done()
	}
	raw, e := CanonicalJSON(p)
	if e != nil {
		return e
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return e
	}
	defer tx.Close()
	for _, path := range destinations {
		file, err := tx.NewPrivateFile(path)
		if err != nil {
			return err
		}
		_, err = file.Write(append(raw, '\n'))
		if err == nil {
			err = file.Sync()
		}
		closed := file.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	}
	if accept != nil {
		if e = accept(); e != nil {
			return e
		}
	}
	return tx.Commit()
}
