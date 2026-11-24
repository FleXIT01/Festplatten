// Befehl fpt – Festplatten-Toolkit.
package main

import (
	"os"

	"github.com/flexit01/festplatten/internal/app"
)

func main() {
	os.Exit(app.Run(os.Args[1:]))
}
