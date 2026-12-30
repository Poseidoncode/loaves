// SPDX-License-Identifier: Unlicense OR MIT

// Package env reads the environment variables that tune Loaves.
package env

import "os"

// Get returns the value of LOAVES_name, or, when that isn't set, of
// GIO_name, the name the variable had in Gio, so that scripts written
// for Gio keep working.
func Get(name string) string {
	if v, ok := os.LookupEnv("LOAVES_" + name); ok {
		return v
	}
	return os.Getenv("GIO_" + name)
}
