//go:build !windows

package app

// trimProcessMemory is a no-op outside Windows, where debug.FreeOSMemory
// already returns freed heap pages to the OS via madvise.
func trimProcessMemory() {}
