//go:build !darwin && !linux

package process

func processes() map[int]process { return nil }

func commandLine(int) string { return "" }
