//go:build !darwin || !cgo

package desktop

func schemeOwner(string) string           { return "" }
func ownBundle() string                   { return "" }
func setSchemeOwner(string, string) error { return nil }
