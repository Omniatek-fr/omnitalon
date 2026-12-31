package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestTheLogoBecomesIconsAndPNGs(t *testing.T) {
	out := t.TempDir()
	if err := run("../../installer/assets/omnitalon.svg", out); err != nil {
		t.Fatal(err)
	}
	ico, err := os.ReadFile(filepath.Join(out, "omnitalon.ico"))
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint16(ico[2:]) != 1 || binary.LittleEndian.Uint16(ico[4:]) != 7 {
		t.Fatal("not an icon of 7 images")
	}
	// The last entry is 256 wide (written 0) and points at a PNG of that size.
	e := ico[6+16*6:]
	size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
	img, err := png.Decode(bytes.NewReader(ico[off : off+size]))
	if err != nil || e[0] != 0 || img.Bounds().Dx() != 256 {
		t.Fatalf("%v %v", err, img.Bounds())
	}
	// The orange notch is at the middle, the corner of the square is transparent.
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatal("the corner should be transparent")
	}
	if r, g, b, _ := img.At(128, 90).RGBA(); r>>8 != 0xeb || g>>8 != 0x68 || b>>8 != 0x34 {
		t.Fatalf("notch colour %x %x %x", r>>8, g>>8, b>>8)
	}

	// The .icns: every length leads to the next entry, up to the end, and each entry is a PNG of its size.
	icns, err := os.ReadFile(filepath.Join(out, "omnitalon.icns"))
	if err != nil || string(icns[:4]) != "icns" || int(binary.BigEndian.Uint32(icns[4:])) != len(icns) {
		t.Fatalf("not an icns: %v", err)
	}
	rest := icns[8:]
	for _, want := range icnsTypes {
		n := binary.BigEndian.Uint32(rest[4:])
		config, err := png.DecodeConfig(bytes.NewReader(rest[8:n]))
		if err != nil || string(rest[:4]) != want.name || config.Width != want.px {
			t.Fatalf("%s: %q %d %v", want.name, rest[:4], config.Width, err)
		}
		rest = rest[n:]
	}
	if len(rest) != 0 {
		t.Fatalf("%d bytes after the last entry", len(rest))
	}
}
