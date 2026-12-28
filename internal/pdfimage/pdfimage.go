// Package pdfimage finds the dish photo in a recipe PDF, using pdfimages and
// pdfinfo from poppler-utils.
package pdfimage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	minPixels = 200        // short side: author headshots in NYT printouts are about 100
	minPoints = 90         // short side as printed (1¼ inches), for high-resolution headshots and icons
	maxAspect = 3          // longer than this is a banner or a rule
	scanShare = 0.8        // an image covering this much of the page is a scan of the page
	maxPixels = 80_000_000 // same limit as photo uploads
)

// ErrNoTools is returned when poppler-utils isn't installed.
var ErrNoTools = errors.New("pdfimages and pdfinfo (poppler-utils) aren't installed")

// placed is an image as it appears on a page.
type placed struct {
	page, num     int // num counts every image in the PDF, from 0
	width, height int // pixels
	w, h          float64
}

func (p placed) area() float64 { return p.w * p.h }

type size struct{ w, h float64 }

// Cover returns the PDF's most prominent photo as a PNG, or nil if it has
// none worth using.
func Cover(ctx context.Context, path string) ([]byte, error) {
	for _, tool := range []string{"pdfimages", "pdfinfo"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, ErrNoTools
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	list, err := run(ctx, "pdfimages", "-list", path)
	if err != nil {
		return nil, err
	}
	images := parseList(list)
	if len(images) == 0 {
		return nil, nil
	}
	info, err := run(ctx, "pdfinfo", "-f", "1", "-l", "-1", path)
	if err != nil {
		return nil, err
	}
	best, ok := choose(images, parsePages(info))
	if !ok {
		return nil, nil
	}

	dir, err := os.MkdirTemp("", "cookbook-pdf-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// Only the photo's page is extracted, and its files are numbered from 0.
	first := best.num
	for _, im := range images {
		if im.page == best.page {
			first = min(first, im.num)
		}
	}
	page := strconv.Itoa(best.page)
	if _, err := run(ctx, "pdfimages", "-png", "-f", page, "-l", page, path, filepath.Join(dir, "i")); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, fmt.Sprintf("i-%03d.png", best.num-first)))
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
				return "", fmt.Errorf("%s: %w: %.300s", name, err, msg)
			}
		}
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

// parseList reads the table printed by pdfimages -list. Masks are kept with
// a zero size, since they count in the numbering.
func parseList(out string) []placed {
	var list []placed
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 14 {
			continue
		}
		page, err1 := strconv.Atoi(f[0])
		num, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue // the heading
		}
		p := placed{page: page, num: num}
		if f[2] == "image" {
			p.width, _ = strconv.Atoi(f[3])
			p.height, _ = strconv.Atoi(f[4])
			// Counted from the end: inline images have one column fewer.
			xppi, _ := strconv.ParseFloat(f[len(f)-4], 64)
			yppi, _ := strconv.ParseFloat(f[len(f)-3], 64)
			if xppi > 0 && yppi > 0 {
				p.w, p.h = float64(p.width)/xppi*72, float64(p.height)/yppi*72
			}
		}
		list = append(list, p)
	}
	return list
}

var pageSize = regexp.MustCompile(`(?m)^Page\s+(\d+) size:\s+([\d.]+) x ([\d.]+) pts`)

func parsePages(out string) map[int]size {
	pages := map[int]size{}
	for _, m := range pageSize.FindAllStringSubmatch(out, -1) {
		n, _ := strconv.Atoi(m[1])
		w, _ := strconv.ParseFloat(m[2], 64)
		h, _ := strconv.ParseFloat(m[3], 64)
		pages[n] = size{w, h}
	}
	return pages
}

// choose picks the image printed largest, leaving out headshots, icons,
// banners and scanned pages.
func choose(images []placed, pages map[int]size) (placed, bool) {
	var best placed
	found := false
	for _, im := range images {
		if min(im.width, im.height) < minPixels || min(im.w, im.h) < minPoints || im.width*im.height > maxPixels {
			continue
		}
		if max(im.w, im.h) > maxAspect*min(im.w, im.h) {
			continue
		}
		if p, ok := pages[im.page]; ok && im.area() >= scanShare*p.w*p.h {
			continue
		}
		if !found || im.area() > best.area() {
			best, found = im, true
		}
	}
	return best, found
}
