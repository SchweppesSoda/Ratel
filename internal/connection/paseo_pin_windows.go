package connection

import (
	"os"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// The product and its daemon locator cannot be overwritten or replaced between
// hashing and the end of the exact-ID request.
func pinPaseoFile(path string) (*os.File, error) {
	return hostfs.OpenReadLease(path)
}
