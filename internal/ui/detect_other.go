//go:build !windows && !darwin

package ui

func systemLocale() string { return "" }
