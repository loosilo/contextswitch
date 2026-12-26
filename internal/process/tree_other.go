//go:build !darwin && !linux

package process

func processes() map[int]int { return nil }

func arguments(int) string { return "" }

func program(int) string { return "" }
