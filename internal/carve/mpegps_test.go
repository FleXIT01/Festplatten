package carve

import "testing"

func TestMPEGPSEchteDateien(t *testing.T) {
	mpg := ffmpegDatei(t, "a.mpg", "-c:v", "mpeg1video", "-c:a", "mp2", "-f", "mpeg") // MPEG-1
	cam := ffmpegDatei(t, "b.mpg", "-c:v", "mpeg2video", "-c:a", "mp2", "-f", "svcd") // MPEG-2
	vob := ffmpegDatei(t, "c.vob", "-c:v", "mpeg2video", "-c:a", "ac3", "-f", "dvd")  // DVD
	exaktGefunden(t, []string{"mpg", "mpg", "vob"}, mpg, cam, vob)
	// zwei Aufnahmen direkt hintereinander bleiben zwei Dateien (die Uhr beginnt von vorn)
	exaktGefunden(t, []string{"mpg", "mpg"}, cam[:len(cam)/2048*2048], cam)
}

func TestMPEGPSKeineFehltreffer(t *testing.T) { keineFehltreffer(t, "mpg") }
