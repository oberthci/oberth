//go:build !linux

package gitcache

import "os"

func syncMirrorRefs(*os.File) error { return refuse("process platform") }
