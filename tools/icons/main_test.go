package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestTheLogoBecomesAnIcoAndPNGs(t *testing.T) {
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
}
