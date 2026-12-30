package sysrepair

import (
	"os"
	"testing"
	"time"
)

// TestRepairMounted repariert das unter FPT_REPARIEREN eingehängte Testsystem; danach wird es in einer VM gestartet.
func TestRepairMounted(t *testing.T) {
	root := os.Getenv("FPT_REPARIEREN")
	if root == "" || root == "/" {
		t.Skip("FPT_REPARIEREN nicht gesetzt")
	}
	res, err := RepairDebian(root, Options{Arch: "amd64", Now: time.Now(), Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Remains {
		t.Errorf("danach noch kaputt: %s", r)
	}
}
