package frontrecords

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestOfflineDirectoryCheckpoint(t *testing.T) {
	for _, schema := range []string{offlineSchema, t3OfflineSchema} {
		t.Run(schema, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "profile")
			dir := filepath.Join(root, "agents")
			if schema == t3OfflineSchema {
				dir = t3Data(root)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			objects, times := doc{}, doc{}
			for _, path := range []string{root, dir} {
				info, _, err := offlineStat(path, true, true, 0)
				if err != nil {
					t.Fatal(err)
				}
				objects[path] = info
				st, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				times[path] = json.Number(strconv.FormatInt(st.ModTime().UnixNano(), 10))
			}
			proof := doc{"profile": root, "objects": objects}
			if schema == offlineSchema {
				proof["registry"] = dir
			}
			dirs := offlineDirectories(doc{"schema_version": schema, "proof": proof})
			j := legacy.BatchJournal{State: doc{"mutation_started": true}, Events: []doc{
				{"event": "mutation_started", "action_id": "selected", "directory_write_times_ns": times},
			}}
			tx, err := hostfs.StartFileTransaction()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Close()
			stop := errors.New("checkpoint unavailable")
			err = freezeOfflineDirectory(tx, proof, dir, "selected", func(id, stage string, modified bool) error {
				if id != "selected" || stage != "mutation_started" || modified {
					t.Fatalf("unexpected checkpoint %q %q %t", id, stage, modified)
				}
				return stop
			})
			tx.Close()
			if !errors.Is(err, stop) || j.DirectoryClockChanged("selected", dirs) {
				t.Fatalf("lease started before checkpoint: %v", err)
			}
			earlier := time.Now().Add(-time.Hour)
			if err = os.Chtimes(dir, earlier, earlier); err != nil {
				t.Fatal(err)
			}
			if !j.DirectoryClockChanged("selected", dirs) || j.DirectoryClockChanged("other", dirs) {
				t.Fatal("clock change must match the original action")
			}
			if err = os.Rename(root, root+"-held"); err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if j.DirectoryClockChanged("selected", dirs) {
				t.Fatal("replacement directories attributed to original operation")
			}
		})
	}
}
