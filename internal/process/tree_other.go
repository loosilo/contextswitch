//go:build !darwin && !linux

package process

func processes() map[int]int { return nil }

func gone(int) bool { return true }

func still(int) bool { return true }

func arguments(int) string { return "" }

func environment(int) []string { return nil }

func program(int) string { return "" }
