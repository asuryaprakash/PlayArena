package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

func renderIconPNG(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	radius := float64(size) * 0.22
	half := float64(size-1) / 2.0

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// Rounded rectangle alpha
			dx := math.Max(0, math.Abs(float64(x)-half)-(half-radius))
			dy := math.Max(0, math.Abs(float64(y)-half)-(half-radius))
			dist := math.Hypot(dx, dy)
			if dist > radius+0.8 {
				continue
			}

			nx := float64(x) / float64(size)
			ny := float64(y) / float64(size)

			// Gradient deep ocean -> bright sky
			r := uint8(14 + (1-ny)*22)
			g := uint8(116 + (1-ny)*65)
			b := uint8(210 + (1-ny)*35)

			// Pool wave stripe
			waveY := 0.62 + 0.06*math.Sin(nx*math.Pi*2.5)
			if ny > waveY && ny < waveY+0.11 {
				r, g, b = 224, 247, 255
			} else if ny >= waveY+0.11 {
				r, g, b = 2, 132, 199
			}

			// Warm golden play-sun circle in top-left/center
			sunDist := math.Hypot(nx-0.5, ny-0.33)
			if sunDist < 0.16 {
				r, g, b = 250, 204, 21
			}

			alpha := uint8(255)
			if dist > radius-0.5 {
				alpha = uint8(math.Max(0, math.Min(255, (radius+0.8-dist)*200)))
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: alpha})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func main() {
	outPath := "installer/assets/playarena.ico"
	if len(os.Args) > 1 {
		outPath = os.Args[1]
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		log.Fatal(err)
	}

	sizes := []int{64, 48, 32, 16}
	pngs := make([][]byte, len(sizes))
	for i, s := range sizes {
		pngs[i] = renderIconPNG(s)
	}

	var out bytes.Buffer
	// ICONDIR: reserved(0), type(1=ico), count
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, s := range sizes {
		w := uint8(s)
		if s >= 256 {
			w = 0
		}
		_ = out.WriteByte(w)
		_ = out.WriteByte(w)
		_ = out.WriteByte(0) // color count
		_ = out.WriteByte(0) // reserved
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))
		_ = binary.Write(&out, binary.LittleEndian, uint16(32))
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(pngs[i])))
		_ = binary.Write(&out, binary.LittleEndian, offset)
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		_, _ = out.Write(p)
	}
	if err := os.WriteFile(outPath, out.Bytes(), 0644); err != nil {
		log.Fatal(err)
	}
}
