// Command icons turns the SVG of the program into the files each system wants, with no tool outside Go: a .ico that
// holds PNG images of several sizes, a .icns for macOS, and PNG files.
//
//	go run ./tools/icons installer/assets/omnitalon.svg installer/assets
//
// It reads only what the logo uses: rect (with rx), circle and polygon, filled with #rrggbb, in a square viewBox.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type shape struct {
	kind                      string
	x, y, w, h, rx, cx, cy, r float64
	pts                       [][2]float64
	fill                      color.NRGBA
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: icons <file.svg> <output folder>")
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		log.Fatal("icons: ", err)
	}
}

func run(svg, out string) error {
	data, err := os.ReadFile(svg)
	if err != nil {
		return err
	}
	size, shapes, err := parse(data)
	if err != nil {
		return err
	}
	base := strings.TrimSuffix(filepath.Base(svg), ".svg")
	var ico [][]byte
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	for _, s := range sizes {
		b, err := encode(render(shapes, size, s))
		if err != nil {
			return err
		}
		ico = append(ico, b)
	}
	if err := os.WriteFile(filepath.Join(out, base+".ico"), buildICO(sizes, ico), 0o644); err != nil {
		return err
	}
	images := map[int][]byte{}
	for _, t := range icnsTypes {
		if images[t.px] == nil {
			if images[t.px], err = encode(render(shapes, size, t.px)); err != nil {
				return err
			}
		}
	}
	if err := os.WriteFile(filepath.Join(out, base+".icns"), buildICNS(images), 0o644); err != nil {
		return err
	}
	for _, s := range []int{256, 512} {
		b, err := encode(render(shapes, size, s))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-%d.png", base, s)), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func encode(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	err := enc.Encode(&b, img)
	return b.Bytes(), err
}

// buildICO writes an ICO whose images are PNG (Windows Vista and later read them).
func buildICO(sizes []int, images [][]byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := byte(s)
		if s >= 256 {
			dim = 0
		}
		b.Write([]byte{dim, dim, 0, 0})
		binary.Write(&b, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&b, binary.LittleEndian, [2]uint32{uint32(len(images[i])), uint32(offset)})
		offset += len(images[i])
	}
	for _, img := range images {
		b.Write(img)
	}
	return b.Bytes()
}

// icnsTypes are the entries of a .icns that hold a PNG, with their real width: ic11 is 16 points on a Retina screen, and
// so on up to ic10, 512 points on one.
var icnsTypes = []struct {
	name string
	px   int
}{{"ic11", 32}, {"ic12", 64}, {"ic07", 128}, {"ic13", 256}, {"ic08", 256}, {"ic14", 512}, {"ic09", 512}, {"ic10", 1024}}

// buildICNS writes "icns" and the total length, then each entry: its type, its length with these 8 bytes, its PNG.
func buildICNS(images map[int][]byte) []byte {
	var b bytes.Buffer
	for _, t := range icnsTypes {
		b.WriteString(t.name)
		binary.Write(&b, binary.BigEndian, uint32(8+len(images[t.px])))
		b.Write(images[t.px])
	}
	head := binary.BigEndian.AppendUint32([]byte("icns"), uint32(8+b.Len()))
	return append(head, b.Bytes()...)
}

func parse(data []byte) (float64, []shape, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var size float64
	var shapes []shape
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		attr := map[string]string{}
		for _, a := range el.Attr {
			attr[a.Name.Local] = a.Value
		}
		num := func(k string) float64 { v, _ := strconv.ParseFloat(attr[k], 64); return v }
		switch el.Name.Local {
		case "svg":
			f := strings.Fields(attr["viewBox"])
			if len(f) != 4 || f[0] != "0" || f[1] != "0" || f[2] != f[3] {
				return 0, nil, errors.New("the viewBox must be a square from 0 0")
			}
			size, _ = strconv.ParseFloat(f[2], 64)
		case "rect", "circle", "polygon":
			c, err := hex(attr["fill"])
			if err != nil {
				return 0, nil, err
			}
			s := shape{kind: el.Name.Local, fill: c, x: num("x"), y: num("y"), w: num("width"), h: num("height"), rx: num("rx"),
				cx: num("cx"), cy: num("cy"), r: num("r")}
			if s.kind == "polygon" {
				for _, p := range strings.Fields(attr["points"]) {
					xs, ys, _ := strings.Cut(p, ",")
					x, e1 := strconv.ParseFloat(xs, 64)
					y, e2 := strconv.ParseFloat(ys, 64)
					if e1 != nil || e2 != nil {
						return 0, nil, errors.New("bad point " + p)
					}
					s.pts = append(s.pts, [2]float64{x, y})
				}
			}
			shapes = append(shapes, s)
		}
	}
	if size == 0 || len(shapes) == 0 {
		return 0, nil, errors.New("no viewBox or no shape")
	}
	return size, shapes, nil
}

func hex(s string) (color.NRGBA, error) {
	if len(s) != 7 || s[0] != '#' {
		return color.NRGBA{}, errors.New("fill must be #rrggbb, got " + s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, err
}

func (s shape) covers(x, y float64) bool {
	switch s.kind {
	case "circle":
		return math.Hypot(x-s.cx, y-s.cy) <= s.r
	case "polygon":
		in := false
		for i, j := 0, len(s.pts)-1; i < len(s.pts); j, i = i, i+1 {
			a, b := s.pts[i], s.pts[j]
			if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
				in = !in
			}
		}
		return in
	}
	if x < s.x || x > s.x+s.w || y < s.y || y > s.y+s.h {
		return false
	}
	// The corners are quarter circles of radius rx.
	cx, cy := math.Min(math.Max(x, s.x+s.rx), s.x+s.w-s.rx), math.Min(math.Max(y, s.y+s.rx), s.y+s.h-s.rx)
	return math.Hypot(x-cx, y-cy) <= s.rx+1e-9 || s.rx == 0
}

// render draws the shapes in order, each pixel from 4 x 4 samples.
func render(shapes []shape, view float64, px int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	const n = 4
	scale := view / float64(px)
	for py := range px {
		for pxl := range px {
			var r, g, b, a float64
			for sy := range n {
				for sx := range n {
					x := (float64(pxl) + (float64(sx)+0.5)/n) * scale
					y := (float64(py) + (float64(sy)+0.5)/n) * scale
					var top *color.NRGBA
					for i := len(shapes) - 1; i >= 0; i-- {
						if shapes[i].covers(x, y) {
							top = &shapes[i].fill
							break
						}
					}
					if top != nil {
						r, g, b, a = r+float64(top.R), g+float64(top.G), b+float64(top.B), a+1
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(pxl, py, color.NRGBA{uint8(r/a + 0.5), uint8(g/a + 0.5), uint8(b/a + 0.5), uint8(a/(n*n)*255 + 0.5)})
			}
		}
	}
	return img
}
