// Package env reads Treehouse's environment variables: TH_<NAME>, or the
// ONET_<NAME> it was called before the rename.
package env

import "os"

// Get returns TH_<name>, else ONET_<name>, else "".
func Get(name string) string {
	if v := os.Getenv("TH_" + name); v != "" {
		return v
	}
	return os.Getenv("ONET_" + name)
}
