//go:build !linux

package main

func productCommand([]string) (bool, error) { return false, nil }
