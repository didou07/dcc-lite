package main

import "testing"

func TestWindowGeomRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := loadWindowGeom(dir); got != defaultWindowGeom() {
		t.Fatalf("missing file should give defaults, got %+v", got)
	}
	want := windowGeom{X: 40, Y: -20, W: 1100, H: 700, Max: true}
	saveWindowGeom(dir, want)
	if got := loadWindowGeom(dir); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestWindowGeomRejectsBadSize(t *testing.T) {
	dir := t.TempDir()
	saveWindowGeom(dir, windowGeom{W: 100, H: 100})
	if got := loadWindowGeom(dir); got != defaultWindowGeom() {
		t.Fatalf("tiny window should not be saved, got %+v", got)
	}
}
