//go:build !windows && !darwin

package backup

func bootSession() string { return "" }
