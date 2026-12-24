package app

import "testing"

// TestMenuActions: Zu jedem Menütext gehört genau eine Funktion.
func TestMenuActions(t *testing.T) {
	if len(menuActions) != len(menuItems) {
		t.Fatalf("%d Funktionen für %d Menüpunkte", len(menuActions), len(menuItems))
	}
	for i, f := range menuActions {
		if f == nil {
			t.Errorf("Menüpunkt %d (%s) hat keine Funktion", i+1, menuItems[i])
		}
	}
}
