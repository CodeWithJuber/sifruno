//go:build !linux

package panelstate

// freeBytes is not known here; server copies need a Linux server anyway.
func freeBytes(string) (uint64, error) { return minFree, nil }
