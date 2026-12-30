//go:build !darwin || !cgo

// Package testdevice makes audio devices that come and go, for tests.
package testdevice

// New makes none here.
func New(string) (remove func(), ok bool) { return func() {}, false }
