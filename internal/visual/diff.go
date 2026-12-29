package visual

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

// perChannelTolerance ignores tiny anti-aliasing / sub-pixel rendering jitter.
const perChannelTolerance = 8

type DiffResult struct {
	BaselinePath    string
	ActualPath      string
	DiffPath        string
	DiffRatio       float64
	DiffPixels      int
	TotalPixels     int
	Width           int
	Height          int
	Matched         bool
	CreatedBaseline bool
	DimensionChange bool
}

// CompareOrUpdate compares actualPath against baselinePath and writes a highlighted
// diff PNG to diffPath when differences are found. If baselinePath does not exist
// or updateBaseline is true, actualPath is copied to baselinePath.
func CompareOrUpdate(baselinePath, actualPath, diffPath string, threshold float64, updateBaseline bool) (DiffResult, error) {
	res := DiffResult{
		BaselinePath: baselinePath,
		ActualPath:   actualPath,
		DiffPath:     diffPath,
	}

	if updateBaseline || !fileExists(baselinePath) {
		if err := copyFile(actualPath, baselinePath); err != nil {
			return res, fmt.Errorf("save baseline %q: %w", baselinePath, err)
		}
		res.Matched = true
		res.CreatedBaseline = true
		res.DiffPath = ""
		return res, nil
	}

	baseImg, err := loadPNG(baselinePath)
	if err != nil {
		return res, fmt.Errorf("load baseline PNG %q: %w", baselinePath, err)
	}
	actualImg, err := loadPNG(actualPath)
	if err != nil {
		return res, fmt.Errorf("load actual PNG %q: %w", actualPath, err)
	}

	baseB := baseImg.Bounds()
	actB := actualImg.Bounds()
	w := maxInt(baseB.Dx(), actB.Dx())
	h := maxInt(baseB.Dy(), actB.Dy())
	res.Width = w
	res.Height = h
	res.TotalPixels = w * h

	if baseB.Dx() != actB.Dx() || baseB.Dy() != actB.Dy() {
		res.DimensionChange = true
		res.DiffPixels = res.TotalPixels
		res.DiffRatio = 1.0
		res.Matched = false
		_ = writeDiffImage(diffPath, baseImg, actualImg, w, h)
		return res, nil
	}

	diffImg := image.NewRGBA(image.Rect(0, 0, w, h))
	diffPixels := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bc := color.RGBAModel.Convert(baseImg.At(baseB.Min.X+x, baseB.Min.Y+y)).(color.RGBA)
			ac := color.RGBAModel.Convert(actualImg.At(actB.Min.X+x, actB.Min.Y+y)).(color.RGBA)
			if pixelDiffers(bc, ac) {
				diffPixels++
				diffImg.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 100, A: 255})
			} else {
				// Dim matching pixels to subtle grayscale so changes pop clearly.
				lum := uint8(math.Round(0.299*float64(bc.R) + 0.587*float64(bc.G) + 0.114*float64(bc.B)))
				dim := lum / 2
				diffImg.SetRGBA(x, y, color.RGBA{R: dim, G: dim, B: dim, A: 255})
			}
		}
	}

	res.DiffPixels = diffPixels
	if res.TotalPixels > 0 {
		res.DiffRatio = float64(diffPixels) / float64(res.TotalPixels)
	}
	res.Matched = res.DiffRatio <= threshold

	if diffPixels > 0 && diffPath != "" {
		if err := savePNG(diffPath, diffImg); err != nil {
			return res, fmt.Errorf("write diff PNG %q: %w", diffPath, err)
		}
	} else {
		res.DiffPath = ""
	}
	return res, nil
}

func pixelDiffers(a, b color.RGBA) bool {
	return absDiff(a.R, b.R) > perChannelTolerance ||
		absDiff(a.G, b.G) > perChannelTolerance ||
		absDiff(a.B, b.B) > perChannelTolerance ||
		absDiff(a.A, b.A) > perChannelTolerance
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func writeDiffImage(diffPath string, baseImg, actualImg image.Image, w, h int) error {
	if diffPath == "" {
		return nil
	}
	baseB := baseImg.Bounds()
	actB := actualImg.Bounds()
	diffImg := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			inBase := x < baseB.Dx() && y < baseB.Dy()
			inAct := x < actB.Dx() && y < actB.Dy()
			if !inBase || !inAct {
				diffImg.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 100, A: 255})
				continue
			}
			bc := color.RGBAModel.Convert(baseImg.At(baseB.Min.X+x, baseB.Min.Y+y)).(color.RGBA)
			ac := color.RGBAModel.Convert(actualImg.At(actB.Min.X+x, actB.Min.Y+y)).(color.RGBA)
			if pixelDiffers(bc, ac) {
				diffImg.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 100, A: 255})
			} else {
				lum := uint8(math.Round(0.299*float64(bc.R) + 0.587*float64(bc.G) + 0.114*float64(bc.B)))
				dim := lum / 2
				diffImg.SetRGBA(x, y, color.RGBA{R: dim, G: dim, B: dim, A: 255})
			}
		}
	}
	return savePNG(diffPath, diffImg)
}

func loadPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	return img, nil
}

func savePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
