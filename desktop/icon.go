package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Routing fan-out glyph: one entry node on the left routed to three service
// nodes on the right — the proxy's whole job. Positions are canvas fractions.
var (
	glyphEntry = [3]float64{0.20, 0.50, 4.2} // x, y, radius(px)
	glyphNodes = [][3]float64{
		{0.80, 0.255, 3.1},
		{0.825, 0.50, 3.1},
		{0.80, 0.745, 3.1},
	}
)

func segDist(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := math.Max(0, math.Min(1, ((px-x1)*dx+(py-y1)*dy)/l2))
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

// makeIcon renders the glyph in col as a 44px PNG (22pt @2x), anti-aliased.
func makeIcon(col color.NRGBA) []byte {
	const s = 44
	const stroke = 1.7 // connecting-line half-width, px
	ex, ey := glyphEntry[0]*s, glyphEntry[1]*s
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			var cov float64
			for sy := 0; sy < 3; sy++ {
				for sx := 0; sx < 3; sx++ {
					px := float64(x) + (float64(sx)+0.5)/3
					py := float64(y) + (float64(sy)+0.5)/3
					hit := math.Hypot(px-ex, py-ey) <= glyphEntry[2]
					for _, n := range glyphNodes {
						nx, ny := n[0]*s, n[1]*s
						if math.Hypot(px-nx, py-ny) <= n[2] || segDist(px, py, ex, ey, nx, ny) <= stroke {
							hit = true
							break
						}
					}
					if hit {
						cov++
					}
				}
			}
			if cov > 0 {
				c := col
				c.A = uint8(float64(col.A) * cov / 9)
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

var (
	iconIdle    = makeIcon(color.NRGBA{R: 0, G: 0, B: 0, A: 255})     // template (system-tinted)
	iconRunning = makeIcon(color.NRGBA{R: 52, G: 199, B: 89, A: 255}) // green
)

// Status dots for the menu's first row: 12pt images drawn at 2x.
var (
	dotGreen = makeDot(color.NRGBA{R: 52, G: 199, B: 89, A: 255})
	dotAmber = makeDot(color.NRGBA{R: 255, G: 159, B: 10, A: 255})
	dotRed   = makeDot(color.NRGBA{R: 255, G: 69, B: 58, A: 255})
	dotGray  = makeDot(color.NRGBA{R: 142, G: 142, B: 147, A: 255})
)

// makeDot is a filled circle, anti-aliased, as a 24px PNG marked 144 dpi so
// macOS shows it at 12pt, sharp on a Retina screen.
func makeDot(col color.NRGBA) []byte {
	const s, r = 24, 6.5
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			var cov float64
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					px, py := float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4
					if math.Hypot(px-s/2, py-s/2) <= r {
						cov++
					}
				}
			}
			if cov > 0 {
				c := col
				c.A = uint8(float64(col.A) * cov / 16)
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return retina(b.Bytes())
}

// retina adds a pHYs chunk of 144 dpi after the PNG's header chunk: macOS sizes
// an image by its dpi, so a 2x image shows at half its pixels.
func retina(p []byte) []byte {
	const ihdrEnd = 8 + 4 + 4 + 13 + 4 // signature, then IHDR's length, type, data, CRC
	data := make([]byte, 9)
	binary.BigEndian.PutUint32(data[0:], 5669) // pixels per metre: 144 dpi
	binary.BigEndian.PutUint32(data[4:], 5669)
	data[8] = 1 // the unit is the metre
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(chunk, "pHYs"...)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return append(append(append([]byte{}, p[:ihdrEnd]...), chunk...), p[ihdrEnd:]...)
}
