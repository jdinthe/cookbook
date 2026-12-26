package photo

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// sample is w×h with a red top-left corner, so orientation can be checked.
func sample(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/4 && y < h/4 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// withOrientation inserts an EXIF APP1 segment with the orientation tag.
func withOrientation(jpg []byte, o uint16) []byte {
	tiff := make([]byte, 8+2+12+4)
	copy(tiff, "MM")
	binary.BigEndian.PutUint16(tiff[2:], 42)
	binary.BigEndian.PutUint32(tiff[4:], 8)
	binary.BigEndian.PutUint16(tiff[8:], 1)
	binary.BigEndian.PutUint16(tiff[10:], 0x0112)
	binary.BigEndian.PutUint16(tiff[12:], 3)
	binary.BigEndian.PutUint32(tiff[14:], 1)
	binary.BigEndian.PutUint16(tiff[18:], o)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, jpg[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r > 0xC000 && g < 0x4000 && b < 0x4000
}

func TestProcessResizesAndOrients(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sample(3000, 2000), nil); err != nil {
		t.Fatal(err)
	}
	// Orientation 6: the camera was turned; the upright photo is portrait,
	// and the red corner ends up top-right.
	res, err := Process(withOrientation(buf.Bytes(), 6))
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 1333 || res.Height != 2000 {
		t.Errorf("size %dx%d, want 1333x2000", res.Width, res.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(res.Full))
	if err != nil {
		t.Fatal(err)
	}
	if !isRed(img.At(res.Width-20, 20)) || isRed(img.At(20, 20)) {
		t.Error("orientation 6 not applied")
	}
	if bytes.Contains(res.Full, []byte("Exif")) {
		t.Error("EXIF kept")
	}
	th, _ := jpeg.Decode(bytes.NewReader(res.Thumb))
	if b := th.Bounds(); b.Dy() != ThumbSize {
		t.Errorf("thumb %v", b)
	}
}

func TestProcessSmallPNG(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, sample(400, 300))
	res, err := Process(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 400 || res.Height != 300 {
		t.Errorf("small photo resized: %dx%d", res.Width, res.Height)
	}
}

func TestProcessRejects(t *testing.T) {
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00")...)
	if _, err := Process(heic); err != ErrHEIC {
		t.Errorf("heic: %v", err)
	}
	if _, err := Process([]byte("%PDF-1.7 not a photo")); err != ErrFormat {
		t.Errorf("pdf: %v", err)
	}
}

func TestAllOrientations(t *testing.T) {
	// Where the red corner (top-left of the stored pixels) ends up.
	want := map[int][2]bool{ // {right, bottom}
		1: {false, false}, 2: {true, false}, 3: {true, true}, 4: {false, true},
		5: {false, false}, 6: {true, false}, 7: {true, true}, 8: {false, true},
	}
	for o, w := range want {
		img := orientRGBA(sample(40, 20), o)
		b := img.Bounds()
		x, y := 2, 2
		if w[0] {
			x = b.Dx() - 3
		}
		if w[1] {
			y = b.Dy() - 3
		}
		if !isRed(img.At(x, y)) {
			t.Errorf("orientation %d: red corner not at right=%v bottom=%v", o, w[0], w[1])
		}
	}
}
