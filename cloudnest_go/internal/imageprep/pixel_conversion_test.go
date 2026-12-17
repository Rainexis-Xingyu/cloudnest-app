package imageprep

import (
	"context"
	"image"
	"image/color"
	"testing"
)

func TestPreparedPixelsMatchStandardColorModelAcrossAlphaAndSubimages(t *testing.T) {
	// Cover every alpha/channel value, including hidden RGB in transparent
	// NRGBA pixels and non-premultiplied byte combinations in RGBA storage.
	// Subimages retain both a non-zero origin and a wider backing stride.
	rgba := image.NewRGBA(image.Rect(0, 0, 264, 268))
	nrgba := image.NewNRGBA(rgba.Rect)
	rgba64 := image.NewRGBA64(rgba.Rect)
	nrgba64 := image.NewNRGBA64(rgba.Rect)
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			r, g, b, a := byte(x), byte(255-x), byte(x^y), byte(y)
			rgba.SetRGBA(x+3, y+5, color.RGBA{R: r, G: g, B: b, A: a})
			nrgba.SetNRGBA(x+3, y+5, color.NRGBA{R: r, G: g, B: b, A: a})
			r16, g16, b16, a16 := uint16(x)*0x101, uint16(y)*0x101, uint16(x)<<8|uint16(y), uint16(y)<<8|uint16(x)
			rgba64.SetRGBA64(x+3, y+5, color.RGBA64{R: r16, G: g16, B: b16, A: a16})
			nrgba64.SetNRGBA64(x+3, y+5, color.NRGBA64{R: r16, G: g16, B: b16, A: a16})
		}
	}
	crop := image.Rect(3, 5, 259, 261)
	for _, src := range []image.Image{rgba.SubImage(crop), nrgba.SubImage(crop), rgba64.SubImage(crop), nrgba64.SubImage(crop)} {
		out, err := orientAndResize(context.Background(), src, 1, 1600)
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < 256; y++ {
			for x := 0; x < 256; x++ {
				want := color.NRGBAModel.Convert(src.At(x+3, y+5)).(color.NRGBA)
				if got := out.(*image.NRGBA).NRGBAAt(x, y); got != want {
					t.Fatalf("%T pixel (%d,%d): got %v, want %v", src, x, y, got, want)
				}
			}
		}
	}
}

func BenchmarkOpaquePNGResampling(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 2048, 1536))
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := orientAndResize(context.Background(), src, 1, 1600); err != nil {
			b.Fatal(err)
		}
	}
}
