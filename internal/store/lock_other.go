//go:build !unix

package store

import "os"

// lockFile is a no-op where flock isn't available: Exclusive doesn't protect
// against a second process there.
func lockFile(string) (*os.File, error) { return nil, nil }
