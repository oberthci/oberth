//go:build !unix

package sourceplugin

import "os"

func socketPathFits(string) bool { return false }

func socketOwnedByCurrentUser(os.FileInfo) bool { return false }
