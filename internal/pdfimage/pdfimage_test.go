package pdfimage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type pic struct {
	page       int
	w, h       int     // pixels
	ptsW, ptsH float64 // as printed
	c          color.RGBA
}

var (
	red  = color.RGBA{200, 30, 30, 255}
	blue = color.RGBA{30, 30, 200, 255}
)

// makePDF writes a two-page Letter PDF with the given JPEGs on it.
func makePDF(t *testing.T, pics ...pic) string {
	t.Helper()
	const pages = 2
	objs := make([]string, 2+2*pages+len(pics))
	objs[0] = "<< /Type /Catalog /Pages 2 0 R >>"
	objs[1] = "<< /Type /Pages /Count 2 /Kids [3 0 R 4 0 R] >>"
	for p := 1; p <= pages; p++ {
		res, content := "", ""
		for i, im := range pics {
			if im.page == p {
				res += fmt.Sprintf("/I%d %d 0 R ", i, 3+2*pages+i)
				content += fmt.Sprintf("q %g 0 0 %g 0 0 cm /I%d Do Q\n", im.ptsW, im.ptsH, i)
			}
		}
		objs[1+p] = fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /XObject << %s>> >> >>", 2+pages+p, res)
		objs[1+pages+p] = fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)
	}
	for i, im := range pics {
		img := image.NewRGBA(image.Rect(0, 0, im.w, im.h))
		draw.Draw(img, img.Bounds(), image.NewUniform(im.c), image.Point{}, draw.Src)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
		objs[2+2*pages+i] = fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream", im.w, im.h, b.Len(), b.String())
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, o := range objs {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	path := filepath.Join(t.TempDir(), "r.pdf")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCover(t *testing.T) {
	if _, err := exec.LookPath("pdfimages"); err != nil {
		t.Skip("poppler-utils isn't installed")
	}
	headshot := pic{1, 96, 96, 30, 30, blue}
	sharpHeadshot := pic{1, 600, 600, 30, 30, blue}
	small := pic{1, 300, 300, 100, 100, blue}
	banner := pic{1, 1200, 250, 600, 125, blue}
	scan := pic{1, 1224, 1584, 612, 792, blue}
	dish := pic{1, 900, 600, 300, 200, red}
	dish2 := dish
	dish2.page = 2
	cases := []struct {
		name string
		pics []pic
		want bool
	}{
		{"no images", nil, false},
		{"only a headshot", []pic{headshot}, false},
		{"high-resolution headshot", []pic{sharpHeadshot}, false},
		{"banner", []pic{banner}, false},
		{"scanned page", []pic{scan}, false},
		{"dish after others", []pic{headshot, small, banner, dish}, true},
		{"dish on page 2", []pic{headshot, small, dish2}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := Cover(context.Background(), makePDF(t, c.pics...))
			if err != nil {
				t.Fatal(err)
			}
			if !c.want {
				if data != nil {
					t.Error("found a photo")
				}
				return
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			r, _, b, _ := img.At(10, 10).RGBA()
			if img.Bounds().Dx() != 900 || img.Bounds().Dy() != 600 || r < b {
				t.Errorf("wrong image: %v", img.Bounds())
			}
		})
	}
}

func TestParseList(t *testing.T) {
	got := parseList(`page   num  type   width height color comp bpc  enc interp  object ID x-ppi y-ppi size ratio
--------------------------------------------------------------------------------------------
   1     0 image      96    96  rgb     3   8  image  no        12  0   230   230 12.1K  45%
   1     1 smask      96    96  gray    1   8  image  no        12  0   230   230  500B 5.4%
   2     2 image     720   360  icc     3   8  jpeg   no   [inline]     144   144  100K  13%
`)
	if len(got) != 3 || got[1].width != 0 || got[2].num != 2 || got[2].w != 360 || got[2].h != 180 {
		t.Errorf("%+v", got)
	}
}
