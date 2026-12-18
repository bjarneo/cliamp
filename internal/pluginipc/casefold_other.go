//go:build !darwin

package pluginipc

func darwinCaseFoldAt(string) (bool, bool) { return false, false }
