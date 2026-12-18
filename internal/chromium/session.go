package chromium

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
)

// SessionStorageMember bounds the reader before validating the full image.
func SessionStorageMember(name string) bool {
	return levelFile.MatchString(name) && !strings.HasSuffix(name, ".ldb") && !strings.HasSuffix(name, ".sst")
}

// SessionStorageBootstrap recognizes a whole LevelDB generation with exactly
// one write: Chromium's initial version key. No other logs, tables, namespace
// maps or deleted values can fit this image. Never promote a partial replay.
func SessionStorageBootstrap(dir string, files map[string][]byte) bool {
	b, ok := initialLog(dir, files, false)
	if !ok {
		return false
	}
	batch := binary.LittleEndian.AppendUint64(nil, 1)
	batch = binary.LittleEndian.AppendUint32(batch, 1)
	return bytes.Equal(b, levelRecord(append(batch, "\x01\x07version\x011"...)))
}

// ReplicaGeneration checks the physical boundary of an unflushed LevelDB
// generation. Validate FULL records, sequence, lengths and checksums. Do not
// deserialize keys, authorization documents or plugin code. This cannot
// certify logical absence and is only used for independent renderers.
func ReplicaGeneration(files map[string][]byte, indexed bool) bool {
	log, ok := initialLog("", files, indexed)
	if _, locked := files["LOCK"]; !ok || !locked || len(log) == 0 {
		return false
	}
	seq := uint64(1)
	for offset := 0; len(log) > 0; {
		left := 32768 - offset%32768
		if left < 7 {
			if len(log) < left || !bytes.Equal(log[:left], make([]byte, left)) {
				return false
			}
			log = log[left:]
			offset += left
			continue
		}
		if len(log) < 7 {
			return false
		}
		size := int(binary.LittleEndian.Uint16(log[4:])) + 7
		if size > left || size > len(log) || size < 19 || !bytes.Equal(log[:size], levelRecord(log[7:size])) {
			return false
		}
		body := log[7:size]
		count := binary.LittleEndian.Uint32(body[8:])
		if binary.LittleEndian.Uint64(body) != seq || count == 0 {
			return false
		}
		seq += uint64(count)
		body = body[12:]
		for range count {
			if len(body) == 0 || body[0] > 1 {
				return false
			}
			parts := 1 + int(body[0])
			body = body[1:]
			for range parts {
				n, k := binary.Uvarint(body)
				if k <= 0 || n > uint64(len(body)-k) {
					return false
				}
				body = body[k+int(n):]
			}
		}
		if len(body) != 0 {
			return false
		}
		log = log[size:]
		offset += size
	}
	return true
}

func initialLog(dir string, files map[string][]byte, indexed bool) ([]byte, bool) {
	current := string(files["CURRENT"])
	manifest, ok := strings.CutSuffix(current, "\n")
	if !ok || len(files) < 3 || len(files) > 6 {
		return nil, false
	}
	var log string
	for name, b := range files {
		switch name {
		case "CURRENT", manifest:
		case "LOG", "LOG.old":
			if _, ok := files["LOG"]; !ok {
				return nil, false
			}
			if _, ok := files["LOCK"]; !ok {
				return nil, false
			}
		case "LOCK":
			if len(b) != 0 {
				return nil, false
			}
		default:
			if log != "" {
				return nil, false
			}
			log = name
		}
	}
	number := func(name, prefix, suffix string) uint64 {
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix), 10, 63)
		if err != nil || name != fmt.Sprintf("%s%06d%s", prefix, n, suffix) {
			return 0
		}
		return n
	}
	m, n := number(manifest, "MANIFEST-", ""), number(log, "", ".log")
	if m == 0 || n <= m {
		return nil, false
	}
	// Info logs are diagnostics. A numbered .log remains recovery data.
	// Accept only the three reuse notices for this same generation.
	for _, name := range []string{"LOG", "LOG.old"} {
		if raw, found := files[name]; dir != "" && found && !reuseNotices(raw, dir, manifest, log, n) {
			return nil, false
		}
	}

	// VersionSet writes a comparator snapshot followed by a VersionEdit
	// (log number, previous log, next file number and last sequence).
	snapshot := levelRecord([]byte("\x01\x1aleveldb.BytewiseComparator"))
	if indexed {
		snapshot = levelRecord([]byte("\x01\x08idb_cmp1"))
	}
	edit := binary.AppendUvarint([]byte{2}, n)
	edit = binary.AppendUvarint(append(edit, 9, 0, 3), n+1)
	edit = append(edit, 4, 0)
	if !bytes.Equal(files[manifest], append(snapshot, levelRecord(edit)...)) {
		return nil, false
	}
	return files[log], true
}

var logHeader = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}/[0-9]{2}-[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{6} [0-9]{1,10} `)

func reuseNotices(raw []byte, dir, manifest, log string, number uint64) bool {
	lines := strings.Split(string(raw), "\n")
	if len(lines) != 4 || lines[3] != "" {
		return false
	}
	for i, want := range []string{"Reusing MANIFEST " + dir + "/" + manifest, fmt.Sprintf("Recovering log #%d", number), "Reusing old log " + dir + "/" + log + " "} {
		header := logHeader.FindString(lines[i])
		if header == "" || lines[i] != header+want {
			return false
		}
	}
	return true
}

// A single FULL record fits in the first block. Compare headers and masked
// CRCs too, so a torn, fragmented or appended record cannot certify a store.
func levelRecord(payload []byte) []byte {
	b := append(make([]byte, 7), payload...)
	b[6] = 1
	crc := crc32.Checksum(b[6:], crc32.MakeTable(crc32.Castagnoli))
	binary.LittleEndian.PutUint32(b, bits.RotateLeft32(crc, 17)+0xa282ead8)
	binary.LittleEndian.PutUint16(b[4:], uint16(len(payload)))
	return b
}
