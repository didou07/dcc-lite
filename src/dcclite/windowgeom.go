package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	defaultWinW, defaultWinH = 1280, 820
	minWinW, minWinH         = 960, 620
	maxWinSize               = 16384
	noWinPos                 = -1 << 31
)

type windowGeom struct {
	X   int  `json:"x"`
	Y   int  `json:"y"`
	W   int  `json:"w"`
	H   int  `json:"h"`
	Max bool `json:"max,omitempty"`
}

func windowGeomPath(dataDir string) string { return filepath.Join(dataDir, "window.json") }

func defaultWindowGeom() windowGeom {
	return windowGeom{X: noWinPos, Y: noWinPos, W: defaultWinW, H: defaultWinH}
}

func (g windowGeom) sane() bool {
	return g.W >= minWinW && g.H >= minWinH && g.W <= maxWinSize && g.H <= maxWinSize
}

func loadWindowGeom(dataDir string) windowGeom {
	var g windowGeom
	raw, err := os.ReadFile(windowGeomPath(dataDir))
	if err != nil || json.Unmarshal(raw, &g) != nil || !g.sane() {
		return defaultWindowGeom()
	}
	return g
}

func saveWindowGeom(dataDir string, g windowGeom) {
	if !g.sane() {
		return
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return
	}
	tmp := windowGeomPath(dataDir) + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, windowGeomPath(dataDir))
	}
}
