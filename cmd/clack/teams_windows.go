package main

import "time"

func lockDir(string, time.Duration) (func(), error) { return func() {}, nil }

func alert(string) {}
