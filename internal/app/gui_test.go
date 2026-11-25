package app

import (
	"encoding/json"
	"testing"

	"github.com/flexit01/festplatten/internal/part"
)

// Eine Partitionstabelle ohne Partitionen muss als leere Liste ankommen, nicht als null –
// sonst bricht die Oberfläche ab („d.table.parts is not iterable“).
func TestPartRowsEmptyIsList(t *testing.T) {
	for _, tb := range []*part.Table{{Kind: "GPT"}, {Kind: "MBR", Partitions: nil}} {
		b, err := json.Marshal(partRows(tb))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != "[]" {
			t.Fatalf("%s: %s statt []", tb.Kind, b)
		}
	}
}
