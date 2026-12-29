package visual

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func makeTestPNG(t *testing.T, path string, w, h int, fill color.RGBA, changed bool) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := fill
			if changed && x < w/2 {
				c = color.RGBA{R: 255, G: 255, B: 0, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	if err := savePNG(path, img); err != nil {
		t.Fatal(err)
	}
}

func TestCompareOrUpdate(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "baselines", "home.png")
	actual := filepath.Join(dir, "actual.png")
	diff := filepath.Join(dir, "diffs", "home.diff.png")

	makeTestPNG(t, actual, 10, 10, color.RGBA{R: 20, G: 40, B: 60, A: 255}, false)

	// First run creates baseline.
	res, err := CompareOrUpdate(base, actual, diff, 0.01, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.CreatedBaseline || !res.Matched {
		t.Fatalf("expected baseline creation and match, got %+v", res)
	}

	// Identical image matches with 0 diff ratio.
	res, err = CompareOrUpdate(base, actual, diff, 0.01, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Matched || res.DiffRatio != 0 || res.DiffPixels != 0 {
		t.Fatalf("expected exact match, got %+v", res)
	}

	// Changed image fails threshold and writes diff PNG.
	makeTestPNG(t, actual, 10, 10, color.RGBA{R: 20, G: 40, B: 60, A: 255}, true)
	res, err = CompareOrUpdate(base, actual, diff, 0.01, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched || res.DiffRatio <= 0.4 {
		t.Fatalf("expected visual mismatch (~0.5 ratio), got %+v", res)
	}
	if _, err := os.Stat(diff); err != nil {
		t.Fatalf("expected diff PNG written at %s: %v", diff, err)
	}

	// Update baseline overwrites and passes.
	res, err = CompareOrUpdate(base, actual, diff, 0.01, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.CreatedBaseline || !res.Matched {
		t.Fatalf("expected baseline update, got %+v", res)
	}

	// Dimension mismatch fails cleanly.
	makeTestPNG(t, actual, 12, 10, color.RGBA{R: 20, G: 40, B: 60, A: 255}, false)
	res, err = CompareOrUpdate(base, actual, diff, 0.01, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched || !res.DimensionChange {
		t.Fatalf("expected dimension mismatch failure, got %+v", res)
	}
}
