package report

import "syscall"

func osVersion() string {
	v, _ := syscall.Sysctl("kern.osproductversion")
	return v
}
