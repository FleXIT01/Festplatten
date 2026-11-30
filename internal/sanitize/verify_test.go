package sanitize

import (
	"math"
	"testing"
)

func TestCoverageConfidence(t *testing.T) {
	// 0 Stichproben → keine Aussage möglich (f = 1).
	if CoverageConfidence(0, 0.99) != 1 {
		t.Fatal("n=0 muss f=1 liefern")
	}
	// Monoton fallend: mehr Stichproben → kleinere obere Schranke.
	prev := 1.0
	for _, n := range []int{10, 100, 1000, 10000} {
		f := CoverageConfidence(n, 0.99)
		if f <= 0 || f >= 1 {
			t.Fatalf("n=%d: f=%v außerhalb (0,1)", n, f)
		}
		if f >= prev {
			t.Fatalf("n=%d: f=%v nicht kleiner als vorher %v", n, f, prev)
		}
		prev = f
	}
	// Bekannter Wert: (1-f)^n = 1-conf  ⇒  f = 1 - (1-conf)^(1/n).
	// n=459, conf=0.99 → f ≈ 0.01 (Faustregel „4,6/n ~ 99%" grob).
	got := CoverageConfidence(459, 0.99)
	want := 1 - math.Pow(0.01, 1.0/459.0)
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("Formel weicht ab: got=%v want=%v", got, want)
	}
	if got > 0.02 {
		t.Fatalf("459 Stichproben sollten < 2%% Restanteil bei 99%% ergeben, got=%v", got)
	}
}
