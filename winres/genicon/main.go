// genicon draws the app icon (winres/app.ico). Run from the repo root:
//
//	go run ./winres/genicon
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const size = 256

func main() {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bgTop := color.RGBA{0x3a, 0x1f, 0x14, 0xff}
	bgBottom := color.RGBA{0x17, 0x0d, 0x09, 0xff}
	gold := color.RGBA{0xe0, 0xa8, 0x3c, 0xff}
	bone := color.RGBA{0xee, 0xe6, 0xd6, 0xff}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			a := roundedRectCoverage(float64(x)+0.5, float64(y)+0.5, 8, 8, size-8, size-8, 44)
			if a == 0 {
				continue
			}
			t := float64(y) / size
			c := lerp(bgTop, bgBottom, t)
			// Gold rim.
			inner := roundedRectCoverage(float64(x)+0.5, float64(y)+0.5, 18, 18, size-18, size-18, 34)
			c = lerp(gold, c, inner)
			blend(img, x, y, c, a)
		}
	}

	// Two arrows: top one pointing right, bottom one pointing left.
	arrow(img, 62, 104, 194, bone, true)
	arrow(img, 62, 158, 194, gold, false)

	if err := writeICO("winres/app.ico", img, []int{16, 20, 24, 32, 40, 48, 64, 256}); err != nil {
		panic(err)
	}
}

// writeICO stores PNG-compressed downscaled copies of img in one .ico file.
func writeICO(path string, img *image.RGBA, sizes []int) error {
	var images [][]byte
	for _, s := range sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, downscale(img, s)); err != nil {
			return err
		}
		images = append(images, buf.Bytes())
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0
		}
		out.Write([]byte{dim, dim, 0, 0})
		binary.Write(&out, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&out, binary.LittleEndian, [2]uint32{uint32(len(images[i])), uint32(offset)})
		offset += len(images[i])
	}
	for _, b := range images {
		out.Write(b)
	}
	return os.WriteFile(path, out.Bytes(), 0644)
}

// downscale box-filters src (premultiplying by alpha) to an n x n image.
func downscale(src *image.RGBA, n int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	scale := float64(size) / float64(n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var r, g, b, a, cnt float64
			for sy := int(float64(y) * scale); sy < int(float64(y+1)*scale); sy++ {
				for sx := int(float64(x) * scale); sx < int(float64(x+1)*scale); sx++ {
					o := src.PixOffset(sx, sy)
					pa := float64(src.Pix[o+3]) / 255
					r += float64(src.Pix[o]) * pa
					g += float64(src.Pix[o+1]) * pa
					b += float64(src.Pix[o+2]) * pa
					a += pa
					cnt++
				}
			}
			o := dst.PixOffset(x, y)
			if a > 0 {
				dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2] = uint8(r/a), uint8(g/a), uint8(b/a)
			}
			dst.Pix[o+3] = uint8(a / cnt * 255)
		}
	}
	return dst
}

func arrow(img *image.RGBA, x0, y, x1 int, c color.RGBA, right bool) {
	const shaft, head = 9.0, 30.0
	for py := y - 40; py <= y+40; py++ {
		for px := x0 - 4; px <= x1+4; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			dy := math.Abs(fy - float64(y))
			var cov float64
			// Distance along the arrow measured from its tip.
			var fromTip float64
			if right {
				fromTip = float64(x1) - fx
			} else {
				fromTip = fx - float64(x0)
			}
			if fromTip < 0 {
				continue
			}
			if fromTip < head*1.5 {
				// Triangle head: half-width shrinks to 0 at the tip.
				half := fromTip / 1.5
				cov = clamp(half - dy + 0.5)
			}
			if fromTip >= head*0.6 && fromTip <= float64(x1-x0) {
				cov = math.Max(cov, clamp(shaft-dy+0.5))
			}
			if cov > 0 {
				blend(img, px, py, c, cov)
			}
		}
	}
}

func roundedRectCoverage(x, y, l, t, r, b, rad float64) float64 {
	cx := math.Max(l+rad, math.Min(x, r-rad))
	cy := math.Max(t+rad, math.Min(y, b-rad))
	d := math.Hypot(x-cx, y-cy)
	return clamp(rad - d + 0.5)
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func lerp(a, b color.RGBA, t float64) color.RGBA {
	m := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{m(a.R, b.R), m(a.G, b.G), m(a.B, b.B), 0xff}
}

func blend(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	dst := img.PixOffset(x, y)
	da := float64(img.Pix[dst+3]) / 255
	outA := a + da*(1-a)
	if outA == 0 {
		return
	}
	mix := func(s, d uint8) uint8 {
		return uint8((float64(s)*a + float64(d)*da*(1-a)) / outA)
	}
	img.Pix[dst+0] = mix(c.R, img.Pix[dst+0])
	img.Pix[dst+1] = mix(c.G, img.Pix[dst+1])
	img.Pix[dst+2] = mix(c.B, img.Pix[dst+2])
	img.Pix[dst+3] = uint8(outA * 255)
}
