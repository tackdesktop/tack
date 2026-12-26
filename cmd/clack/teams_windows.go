package main

func lockDir(string) (func(), error) { return func() {}, nil }

func alert(string) {}
