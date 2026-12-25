package disk

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

func TestSaysFull(t *testing.T) {
	for _, n := range fullErrors {
		e := &os.PathError{Op: "write", Path: "x", Err: n}
		if !IsFull(e) || !SaysFull(e) || !SaysFull(fmt.Errorf("Schreibfehler: %v", e)) {
			t.Errorf("%v nicht erkannt", n)
		}
	}
	if SaysFull(nil) || SaysFull(errors.New("Lesefehler")) || SaysFull(os.ErrPermission) {
		t.Error("falsch erkannt")
	}
}
