//go:build !unix

package sqlite

import "os"

// lockFile is a no-op where flock isn't available: the lease doesn't protect
// against a second process there.
func lockFile(string) (*os.File, error) { return nil, nil }
