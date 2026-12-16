//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

const (
	dropMatchSize     = 24
	dropMinScore      = 0.78
	dropRefineLow     = 0.45
	dropRefineHigh    = 0.90
	dropGridCanonical = 720
)

type dropCatalogFile struct {
	SchemaVersion int                `json:"schema_version"`
	TileSize      int                `json:"tile_size"`
	Cols          int                `json:"cols"`
	Rows          int                `json:"rows"`
	Count         int                `json:"count"`
	Items         []dropCatalogEntry `json:"items"`
}

type dropCatalogEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Cat     string `json:"cat"`
	Rar     string `json:"rar"`
	Col     int    `json:"col"`
	Row     int    `json:"row"`
	Aliases []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"aliases,omitempty"`
}

type dropTemplate struct {
	entry dropCatalogEntry
	idxs  []uint16
	unit  []float32
	lab   [3]float32
}

// DailyDropReport is the generic, game-agnostic daily statistics JSON schema
// written to data/drops/YYYY-MM-DD.json (designed for direct future MXU native UI ingestion).
type DailyDropReport struct {
	SchemaVersion int                        `json:"schema_version"`
	Date          string                     `json:"date"`
	UpdatedAt     string                     `json:"updated_at"`
	TotalBattles  int                        `json:"total_battles"`
	Stages        map[string]*StageDropStats `json:"stages"`
}

type StageDropStats struct {
	Stage   string                   `json:"stage"`
	Task    string                   `json:"task"`
	Battles int                      `json:"battles"`
	Items   map[string]*ItemDropStat `json:"items"`
}

type ItemDropStat struct {
	ItemID      string `json:"item_id"`
	Name        string `json:"name"`
	Rarity      string `json:"rarity"`
	Category    string `json:"category"`
	Count       int    `json:"count"`
	DropBattles int    `json:"drop_battles"`
	Icon        string `json:"icon"`
}

type RecognizedDrop struct {
	ItemID   string
	Name     string
	Rarity   string
	Category string
	Quantity int
	Score    float64
	Rect     image.Rectangle
	Unknown  bool
}

type DropTracker struct {
	root string

	loadOnce  sync.Once
	loadErr   error
	tileSize  int
	atlas     *image.NRGBA
	templates []dropTemplate
	byID      map[string]dropCatalogEntry

	mu sync.Mutex
}

func newDropTracker(root string) *DropTracker {
	return &DropTracker{root: root}
}

func (dt *DropTracker) logf(format string, args ...any) {
	logDir := filepath.Join(dt.root, "debug")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "met_drops.log")
	msg := fmt.Sprintf("[%s] [Drops] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.WriteString(msg)
		_ = f.Close()
	}
}

func (dt *DropTracker) dropDir() string {
	return filepath.Join(dt.root, "data", "drops")
}

func (dt *DropTracker) iconsDir() string {
	return filepath.Join(dt.dropDir(), "icons")
}

func (dt *DropTracker) ensureLoaded() error {
	dt.loadOnce.Do(func() {
		dropResDir := filepath.Join(dt.root, "resource", "base", "drop")
		catPath := filepath.Join(dropResDir, "catalog.json")
		atlasPath := filepath.Join(dropResDir, "icons_atlas.png")

		rawCat, err := os.ReadFile(catPath)
		if err != nil {
			dt.loadErr = fmt.Errorf("read catalog.json: %w", err)
			return
		}
		var cat dropCatalogFile
		if err := json.Unmarshal(rawCat, &cat); err != nil {
			dt.loadErr = fmt.Errorf("parse catalog.json: %w", err)
			return
		}
		if cat.TileSize <= 0 {
			dt.loadErr = fmt.Errorf("invalid tile_size %d", cat.TileSize)
			return
		}

		f, err := os.Open(atlasPath)
		if err != nil {
			dt.loadErr = fmt.Errorf("open icons_atlas.png: %w", err)
			return
		}
		defer f.Close()
		decoded, err := png.Decode(f)
		if err != nil {
			dt.loadErr = fmt.Errorf("decode icons_atlas.png: %w", err)
			return
		}

		// Normalize atlas to *image.NRGBA for fast direct pixel reads and slicing.
		b := decoded.Bounds()
		nrgba, ok := decoded.(*image.NRGBA)
		if !ok {
			nrgba = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			draw.Draw(nrgba, nrgba.Bounds(), decoded, b.Min, draw.Src)
		}
		dt.atlas = nrgba
		dt.tileSize = cat.TileSize
		dt.byID = make(map[string]dropCatalogEntry, len(cat.Items))
		dt.templates = make([]dropTemplate, 0, len(cat.Items))

		for _, entry := range cat.Items {
			dt.byID[entry.ID] = entry
			tileRect := image.Rect(
				entry.Col*cat.TileSize,
				entry.Row*cat.TileSize,
				(entry.Col+1)*cat.TileSize,
				(entry.Row+1)*cat.TileSize,
			)
			if !tileRect.In(nrgba.Bounds()) {
				continue
			}
			tpl, ok := buildDropTemplate(nrgba, tileRect, entry)
			if ok {
				dt.templates = append(dt.templates, tpl)
			}
		}
		dt.logf("已加载掉落图标库：%d 个视觉模板（tile=%dpx）", len(dt.templates), dt.tileSize)
	})
	return dt.loadErr
}

func srgbToLinear(c float64) float64 {
	c /= 255.0
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func rgbToLab(r, g, b float64) [3]float32 {
	rl := srgbToLinear(r)
	gl := srgbToLinear(g)
	bl := srgbToLinear(b)
	x := (rl*0.4124564 + gl*0.3575761 + bl*0.1804375) / 0.95047
	y := rl*0.2126729 + gl*0.7151522 + bl*0.0721750
	z := (rl*0.0193339 + gl*0.1191920 + bl*0.9503041) / 1.08883
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116.0
	}
	fx, fy, fz := f(x), f(y), f(z)
	return [3]float32{
		float32(116.0*fy - 16.0),
		float32(500.0 * (fx - fy)),
		float32(200.0 * (fy - fz)),
	}
}

func buildDropTemplate(atlas *image.NRGBA, tileRect image.Rectangle, entry dropCatalogEntry) (dropTemplate, bool) {
	// Box-downscale tileRect to dropMatchSize x dropMatchSize RGBA.
	rgba := resizeBoxRGBA(atlas, tileRect, dropMatchSize)
	idxs := make([]uint16, 0, dropMatchSize*dropMatchSize)
	vals := make([]float64, 0, dropMatchSize*dropMatchSize*3)
	var sumR, sumG, sumB float64

	const badgeCut = 8 // Mask top-left 33%x33% corner where bonus/UP circular badge can appear.
	isEcho := entry.Cat == "echo"
	for y := 1; y < dropMatchSize-1; y++ {
		for x := 1; x < dropMatchSize-1; x++ {
			if x < badgeCut && y < badgeCut {
				continue
			}
			// Echo (回响) drop cards carry an overlaid "ECHO" watermark in the bottom-right corner.
			if isEcho && x >= 10 && y >= 16 {
				continue
			}
			off := (y*dropMatchSize + x) * 4
			a := rgba[off+3]
			if a < 180 {
				continue
			}
			r, g, b := float64(rgba[off]), float64(rgba[off+1]), float64(rgba[off+2])
			idxs = append(idxs, uint16(y*dropMatchSize+x))
			vals = append(vals, r, g, b)
			sumR += r
			sumG += g
			sumB += b
		}
	}
	n := len(idxs)
	if n < 15 {
		return dropTemplate{}, false
	}

	var mean float64
	for _, v := range vals {
		mean += v
	}
	mean /= float64(len(vals))

	var sq float64
	for i := range vals {
		vals[i] -= mean
		sq += vals[i] * vals[i]
	}
	norm := math.Sqrt(sq)
	if norm < 1e-6 {
		return dropTemplate{}, false
	}

	unit := make([]float32, len(vals))
	invNorm := 1.0 / norm
	for i, v := range vals {
		unit[i] = float32(v * invNorm)
	}

	return dropTemplate{
		entry: entry,
		idxs:  idxs,
		unit:  unit,
		lab:   rgbToLab(sumR/float64(n), sumG/float64(n), sumB/float64(n)),
	}, true
}

func resizeBoxRGBA(img *image.NRGBA, rect image.Rectangle, sz int) []uint8 {
	out := make([]uint8, sz*sz*4)
	w := rect.Dx()
	h := rect.Dy()
	if w <= 0 || h <= 0 {
		return out
	}
	for dy := 0; dy < sz; dy++ {
		sy0 := rect.Min.Y + (dy*h)/sz
		sy1 := rect.Min.Y + ((dy+1)*h)/sz
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > rect.Max.Y {
			sy1 = rect.Max.Y
		}
		for dx := 0; dx < sz; dx++ {
			sx0 := rect.Min.X + (dx*w)/sz
			sx1 := rect.Min.X + ((dx+1)*w)/sz
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > rect.Max.X {
				sx1 = rect.Max.X
			}
			var sr, sg, sb, sa, cnt int
			for y := sy0; y < sy1; y++ {
				rowOff := (y - img.Rect.Min.Y) * img.Stride
				for x := sx0; x < sx1; x++ {
					off := rowOff + (x-img.Rect.Min.X)*4
					sr += int(img.Pix[off])
					sg += int(img.Pix[off+1])
					sb += int(img.Pix[off+2])
					sa += int(img.Pix[off+3])
					cnt++
				}
			}
			if cnt > 0 {
				o := (dy*sz + dx) * 4
				out[o] = uint8(sr / cnt)
				out[o+1] = uint8(sg / cnt)
				out[o+2] = uint8(sb / cnt)
				out[o+3] = uint8(sa / cnt)
			}
		}
	}
	return out
}

func pixelRGB8(img image.Image, x, y int) (uint8, uint8, uint8) {
	switch im := img.(type) {
	case *image.NRGBA:
		off := (y-im.Rect.Min.Y)*im.Stride + (x-im.Rect.Min.X)*4
		return im.Pix[off], im.Pix[off+1], im.Pix[off+2]
	case *image.RGBA:
		off := (y-im.Rect.Min.Y)*im.Stride + (x-im.Rect.Min.X)*4
		return im.Pix[off], im.Pix[off+1], im.Pix[off+2]
	default:
		r, g, b, _ := img.At(x, y).RGBA()
		return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
	}
}

func resizeBoxRGB(img image.Image, rect image.Rectangle, sz int) []float32 {
	out := make([]float32, sz*sz*3)
	b := img.Bounds()
	w := rect.Dx()
	h := rect.Dy()
	if w <= 0 || h <= 0 {
		return out
	}
	for dy := 0; dy < sz; dy++ {
		sy0 := rect.Min.Y + (dy*h)/sz
		sy1 := rect.Min.Y + ((dy+1)*h)/sz
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy0 < b.Min.Y {
			sy0 = b.Min.Y
		}
		if sy1 > b.Max.Y {
			sy1 = b.Max.Y
		}
		for dx := 0; dx < sz; dx++ {
			sx0 := rect.Min.X + (dx*w)/sz
			sx1 := rect.Min.X + ((dx+1)*w)/sz
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx0 < b.Min.X {
				sx0 = b.Min.X
			}
			if sx1 > b.Max.X {
				sx1 = b.Max.X
			}
			var sr, sg, sb, cnt int
			for y := sy0; y < sy1; y++ {
				for x := sx0; x < sx1; x++ {
					r, g, bl := pixelRGB8(img, x, y)
					sr += int(r)
					sg += int(g)
					sb += int(bl)
					cnt++
				}
			}
			if cnt > 0 {
				inv := float32(1.0 / float64(cnt))
				o := (dy*sz + dx) * 3
				out[o] = float32(sr) * inv
				out[o+1] = float32(sg) * inv
				out[o+2] = float32(sb) * inv
			}
		}
	}
	return out
}

func meanRowLum(img image.Image, x0, x1, y int) float64 {
	b := img.Bounds()
	if y < b.Min.Y || y >= b.Max.Y {
		return 0
	}
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if x1 <= x0 {
		return 0
	}
	var sum float64
	for x := x0; x < x1; x++ {
		r, g, bl := pixelRGB8(img, x, y)
		sum += (float64(r) + float64(g) + float64(bl)) / 3.0
	}
	return sum / float64(x1-x0)
}

func isDropCellOccupied(img image.Image, rect image.Rectangle) bool {
	b := img.Bounds()
	if !rect.In(b) {
		return false
	}
	// Check top frame line (bright thin horizontal border of item card).
	tx0 := rect.Min.X + rect.Dx()*15/100
	tx1 := rect.Max.X - rect.Dx()*15/100
	borderMax := 0.0
	for dy := -1; dy <= 1; dy++ {
		lum := meanRowLum(img, tx0, tx1, rect.Min.Y+dy)
		if lum > borderMax {
			borderMax = lum
		}
	}
	if borderMax >= 78.0 {
		return true
	}

	// Fallback: check interior brightness & contrast (empty settlement backdrop is flat dark brown ~23).
	ix0 := rect.Min.X + rect.Dx()*18/100
	ix1 := rect.Max.X - rect.Dx()*18/100
	iy0 := rect.Min.Y + rect.Dy()*18/100
	iy1 := rect.Max.Y - rect.Dy()*18/100
	var sum, sumSq float64
	cnt := 0
	for y := iy0; y < iy1; y += 2 {
		for x := ix0; x < ix1; x += 2 {
			r, g, bl := pixelRGB8(img, x, y)
			lum := (float64(r) + float64(g) + float64(bl)) / 3.0
			sum += lum
			sumSq += lum * lum
			cnt++
		}
	}
	if cnt == 0 {
		return false
	}
	mean := sum / float64(cnt)
	variance := sumSq/float64(cnt) - mean*mean
	if variance < 0 {
		variance = 0
	}
	return mean >= 48.0 && math.Sqrt(variance) >= 18.0
}

func meanColLum(img image.Image, x, y0, y1 int) float64 {
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X {
		return 0
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if y1 <= y0 {
		return 0
	}
	var sum float64
	for y := y0; y < y1; y++ {
		r, g, bl := pixelRGB8(img, x, y)
		sum += (float64(r) + float64(g) + float64(bl)) / 3.0
	}
	return sum / float64(y1-y0)
}

func findRowTopBorder(img image.Image, scanX0, scanX1, yStart, yEnd, cellH int) (int, bool) {
	b := img.Bounds()
	bestY := -1
	bestScore := 0.0
	for y := yStart; y <= yEnd; y++ {
		if y-3 < b.Min.Y || y+cellH+12 >= b.Max.Y {
			continue
		}
		topCur := meanRowLum(img, scanX0, scanX1, y)
		topAbove := meanRowLum(img, scanX0, scanX1, y-3)
		topJump := topCur - topAbove
		if topCur < 72.0 || topAbove > 68.0 || topJump < 22.0 {
			continue
		}
		// Verify matching bottom card border at y+cellH-1 (±1px) dropping into the dark quantity bar.
		bestBotJump := 0.0
		for _, hOff := range [3]int{-1, 0, 1} {
			by := y + cellH - 1 + hOff
			botEdge := meanRowLum(img, scanX0, scanX1, by)
			botBar := meanRowLum(img, scanX0, scanX1, by+3)
			bj := botEdge - botBar
			if botEdge >= 72.0 && botBar <= 75.0 && bj > bestBotJump {
				bestBotJump = bj
			}
		}
		if bestBotJump < 20.0 {
			continue
		}
		// Verify the solid dark quantity bar beneath the card (y+cellH+4..y+cellH+12).
		barMid := meanRowLum(img, scanX0, scanX1, y+cellH+8)
		if barMid > 85.0 {
			continue
		}
		score := topJump + bestBotJump
		if score > bestScore {
			bestScore = score
			bestY = y
		}
	}
	return bestY, bestY >= 0
}

func snapCellX(img image.Image, cx, cy, cellW, cellH int) int {
	b := img.Bounds()
	y0 := cy + cellH*20/100
	y1 := cy + cellH*80/100
	bestX := cx
	bestJump := 0.0
	for dx := -3; dx <= 3; dx++ {
		x := cx + dx
		if x-3 < b.Min.X || x+cellW > b.Max.X {
			continue
		}
		cur := meanColLum(img, x, y0, y1)
		left := meanColLum(img, x-3, y0, y1)
		jump := cur - left
		if cur >= 72.0 && left <= 65.0 && jump >= 22.0 && jump > bestJump {
			bestJump = jump
			bestX = x
		}
	}
	return bestX
}

// detectDropCells locates occupied drop item icon boxes on the 720p "战斗结算" screen.
// Independently detects Row 0 (y in 450..518, supporting both y0=466 and y0=496 layouts)
// and Row 1 (y in y0+106..y0+168, supporting both standard +120 and "+ EXTRA +" +150 rows),
// while staying strictly below the "信赖度增加" character portraits above y=450.
func detectDropCells(img image.Image) []image.Rectangle {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w < 320 || h < 240 {
		return nil
	}
	sx := func(v int) int { return b.Min.X + (v*w+640)/1280 }
	sy := func(v int) int { return b.Min.Y + (v*h+360)/720 }

	cellW := sx(80) - b.Min.X
	cellH := sy(80) - b.Min.Y
	x0 := sx(78)
	colX := func(c int) int {
		return x0 + int(math.Round(float64(c)*113.7*float64(w)/1280.0))
	}

	scanX0 := sx(90)
	scanX1 := sx(150)

	// 1. Locate Row 0 independently in y ∈ [450..518].
	rowYs := make([]int, 0, 2)
	if y0, ok := findRowTopBorder(img, scanX0, scanX1, sy(450), sy(518), cellH); ok {
		rowYs = append(rowYs, y0)
	} else {
		// Fallback to canonical 466 or 496 only if Col 0 actually has an occupied card.
		for _, cand := range [2]int{sy(466), sy(496)} {
			if isDropCellOccupied(img, image.Rect(x0, cand, x0+cellW, cand+cellH)) {
				rowYs = append(rowYs, cand)
				break
			}
		}
	}
	if len(rowYs) == 0 {
		return nil
	}

	// 2. Locate Row 1 independently in y ∈ [y0+106 .. min(y0+168, maxY-cellH-14)]
	//    so both standard (+120) and "+ EXTRA +" (+150) rows align pixel-accurately.
	y1Start := rowYs[0] + sy(106) - b.Min.Y
	y1End := rowYs[0] + sy(168) - b.Min.Y
	if maxY := b.Max.Y - cellH - (sy(14) - b.Min.Y); y1End > maxY {
		y1End = maxY
	}
	if y1Start <= y1End {
		if y1, ok := findRowTopBorder(img, scanX0, scanX1, y1Start, y1End, cellH); ok {
			rowYs = append(rowYs, y1)
		} else {
			// Fallback to canonical +120 only when its top border confirms a genuine card (not "+ EXTRA +" banner).
			cand1 := rowYs[0] + (sy(120) - b.Min.Y)
			if cand1+cellH <= b.Max.Y {
				topLum := meanRowLum(img, scanX0, scanX1, cand1)
				topAbove := meanRowLum(img, scanX0, scanX1, cand1-3)
				if topLum >= 78.0 && topLum-topAbove >= 20.0 && isDropCellOccupied(img, image.Rect(x0, cand1, x0+cellW, cand1+cellH)) {
					rowYs = append(rowYs, cand1)
				}
			}
		}
	}

	var cells []image.Rectangle
	for _, cy := range rowYs {
		if cy+cellH > b.Max.Y {
			continue
		}
		for c := 0; c < 4; c++ {
			cx := snapCellX(img, colX(c), cy, cellW, cellH)
			rect := image.Rect(cx, cy, cx+cellW, cy+cellH)
			if !isDropCellOccupied(img, rect) {
				break
			}
			cells = append(cells, rect)
		}
	}
	return cells
}

func scoreTemplate(sampleRGB []float32, tpl *dropTemplate) float64 {
	n := len(tpl.idxs)
	if n == 0 {
		return 0
	}
	var sum, sr, sg, sb float64
	for _, idx := range tpl.idxs {
		o := int(idx) * 3
		r := float64(sampleRGB[o])
		g := float64(sampleRGB[o+1])
		b := float64(sampleRGB[o+2])
		sum += r + g + b
		sr += r
		sg += g
		sb += b
	}
	mean := sum / float64(n*3)

	var dot, sSq float64
	u := tpl.unit
	for i, idx := range tpl.idxs {
		o := int(idx) * 3
		dr := float64(sampleRGB[o]) - mean
		dg := float64(sampleRGB[o+1]) - mean
		db := float64(sampleRGB[o+2]) - mean
		uBase := i * 3
		dot += dr*float64(u[uBase]) + dg*float64(u[uBase+1]) + db*float64(u[uBase+2])
		sSq += dr*dr + dg*dg + db*db
	}
	if sSq < 1e-6 {
		return 0
	}
	zncc := dot / math.Sqrt(sSq)
	sLab := rgbToLab(sr/float64(n), sg/float64(n), sb/float64(n))
	dL := float64(sLab[0] - tpl.lab[0])
	dA := float64(sLab[1] - tpl.lab[1])
	dB := float64(sLab[2] - tpl.lab[2])
	dE := math.Sqrt(dL*dL + dA*dA + dB*dB)
	colSim := 1.0 - dE/80.0
	if colSim < 0 {
		colSim = 0
	}
	return 0.85*zncc + 0.15*colSim
}

func unknownIconHash(img image.Image, rect image.Rectangle) string {
	// Perceptual average hash on the inner 60% of the card (avoids borders and top-left badge).
	ix0 := rect.Min.X + rect.Dx()*25/100
	iy0 := rect.Min.Y + rect.Dy()*25/100
	ix1 := rect.Max.X - rect.Dx()*15/100
	iy1 := rect.Max.Y - rect.Dy()*15/100
	sm := resizeBoxRGB(img, image.Rect(ix0, iy0, ix1, iy1), 8)
	var grays [64]float64
	var mean float64
	for i := 0; i < 64; i++ {
		g := (float64(sm[i*3]) + float64(sm[i*3+1]) + float64(sm[i*3+2])) / 3.0
		grays[i] = g
		mean += g
	}
	mean /= 64.0
	var bits uint64
	for i := 0; i < 64; i++ {
		if grays[i] >= mean {
			bits |= 1 << uint(i)
		}
	}
	return fmt.Sprintf("unk_%08x", uint32(bits^(bits>>32)))
}

func (dt *DropTracker) matchCell(img image.Image, rect image.Rectangle) RecognizedDrop {
	sample := resizeBoxRGB(img, rect, dropMatchSize)

	type scored struct {
		idx   int
		score float64
	}
	bestIdx := -1
	bestScore := -1.0
	topK := make([]scored, 0, 25)

	for i := range dt.templates {
		sc := scoreTemplate(sample, &dt.templates[i])
		if sc > bestScore {
			bestScore = sc
			bestIdx = i
		}
		if len(topK) < 25 {
			topK = append(topK, scored{idx: i, score: sc})
		} else {
			minPos := 0
			for j := 1; j < len(topK); j++ {
				if topK[j].score < topK[minPos].score {
					minPos = j
				}
			}
			if sc > topK[minPos].score {
				topK[minPos] = scored{idx: i, score: sc}
			}
		}
	}

	// 2D micro-shift refinement (covers ±2px diagonal drift on sharp shards & vertical offset on coin icons).
	if bestScore >= dropRefineLow && bestScore < dropRefineHigh {
		b := img.Bounds()
		shifts := [11][2]int{
			{-2, -2}, {0, -2}, {2, -2},
			{-2, 0}, {2, 0},
			{-2, 2}, {0, 2}, {2, 2},
			{0, -4}, {0, -6}, {0, -8},
		}
		for _, sh := range shifts {
			r2 := rect.Add(image.Pt(sh[0], sh[1])).Intersect(b)
			if r2.Dx() < rect.Dx()*3/4 || r2.Dy() < rect.Dy()*3/4 {
				continue
			}
			s2 := resizeBoxRGB(img, r2, dropMatchSize)
			for _, cand := range topK {
				sc := scoreTemplate(s2, &dt.templates[cand.idx])
				if sc > bestScore {
					bestScore = sc
					bestIdx = cand.idx
				}
			}
		}
	}

	if bestIdx >= 0 && bestScore >= dropMinScore {
		e := dt.templates[bestIdx].entry
		return RecognizedDrop{
			ItemID:   e.ID,
			Name:     e.Name,
			Rarity:   e.Rar,
			Category: e.Cat,
			Quantity: 1,
			Score:    bestScore,
			Rect:     rect,
		}
	}

	uid := unknownIconHash(img, rect)
	return RecognizedDrop{
		ItemID:   uid,
		Name:     fmt.Sprintf("未收录道具 #%s", strings.TrimPrefix(uid, "unk_")),
		Rarity:   "N",
		Category: "unknown",
		Quantity: 1,
		Score:    bestScore,
		Rect:     rect,
		Unknown:  true,
	}
}

func (dt *DropTracker) RecognizeFrame(img image.Image) ([]RecognizedDrop, error) {
	if err := dt.ensureLoaded(); err != nil {
		return nil, err
	}
	cells := detectDropCells(img)
	if len(cells) == 0 {
		return nil, nil
	}
	res := make([]RecognizedDrop, 0, len(cells))
	for _, rect := range cells {
		res = append(res, dt.matchCell(img, rect))
	}
	return res, nil
}

func readDropCellQuantity(ctx *maa.Context, img image.Image, rect image.Rectangle) int {
	if ctx == nil || img == nil {
		return 1
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	// Convert rect into 720p coordinates for MaaFramework OCR ROI.
	// Tighten horizontal margins (+6 / -12) so vertical card frame lines cannot be misread as "1".
	rx := (rect.Min.X - b.Min.X) * 1280 / w
	ry := (rect.Max.Y - b.Min.Y) * 720 / h
	rw := rect.Dx() * 1280 / w
	rx += 6
	rw -= 12
	ry += 1
	if rx < 0 {
		rx = 0
	}
	if rx+rw > 1280 {
		rw = 1280 - rx
	}
	rh := 22
	if ry+rh > 720 {
		rh = 720 - ry
	}
	if rw <= 4 || rh <= 4 {
		return 1
	}

	override := map[string]any{
		"Battle_Drop_CellQty": map[string]any{
			"recognition": map[string]any{
				"type": "OCR",
				"param": map[string]any{
					"roi": []int{rx, ry, rw, rh},
				},
			},
		},
	}
	rec, err := ctx.RunRecognition("Battle_Drop_CellQty", img, override)
	if err != nil || rec == nil || strings.TrimSpace(rec.DetailJson) == "" {
		return 1
	}
	raw := joinOCRText(rec.DetailJson, 0.30)
	digits := extractDigits(raw)
	if digits == "" {
		return 1
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 || n > 999999 {
		return 1
	}
	return n
}

func (dt *DropTracker) ensureItemIconSaved(itemID string, unknownImg image.Image, unknownRect image.Rectangle) string {
	rel := "icons/" + itemID + ".png"
	abs := filepath.Join(dt.iconsDir(), itemID+".png")
	if _, err := os.Stat(abs); err == nil {
		return rel
	}
	_ = os.MkdirAll(dt.iconsDir(), 0o755)

	if entry, ok := dt.byID[itemID]; ok && dt.atlas != nil {
		tileRect := image.Rect(
			entry.Col*dt.tileSize,
			entry.Row*dt.tileSize,
			(entry.Col+1)*dt.tileSize,
			(entry.Row+1)*dt.tileSize,
		)
		if tileRect.In(dt.atlas.Bounds()) {
			dst := image.NewNRGBA(image.Rect(0, 0, dt.tileSize, dt.tileSize))
			draw.Draw(dst, dst.Bounds(), dt.atlas, tileRect.Min, draw.Src)
			if err := writePNGFile(abs, dst); err == nil {
				return rel
			}
		}
	}

	// Unknown item fallback: crop directly from settlement screenshot.
	if unknownImg != nil && !unknownRect.Empty() && unknownRect.In(unknownImg.Bounds()) {
		dst := image.NewNRGBA(image.Rect(0, 0, unknownRect.Dx(), unknownRect.Dy()))
		draw.Draw(dst, dst.Bounds(), unknownImg, unknownRect.Min, draw.Src)
		if err := writePNGFile(abs, dst); err == nil {
			return rel
		}
	}
	return rel
}

func writePNGFile(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return atomicWriteFile(path, buf.Bytes())
}

func atomicWriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, 0o644)
	}
	return nil
}

func (dt *DropTracker) loadDailyReportLocked(dateStr string) *DailyDropReport {
	path := filepath.Join(dt.dropDir(), dateStr+".json")
	raw, err := os.ReadFile(path)
	if err == nil {
		var rep DailyDropReport
		if jErr := json.Unmarshal(raw, &rep); jErr == nil && rep.Date != "" {
			if rep.Stages == nil {
				rep.Stages = make(map[string]*StageDropStats)
			}
			for _, st := range rep.Stages {
				if st.Items == nil {
					st.Items = make(map[string]*ItemDropStat)
				}
			}
			return &rep
		}
	}
	return &DailyDropReport{
		SchemaVersion: 1,
		Date:          dateStr,
		UpdatedAt:     time.Now().Format(time.RFC3339),
		TotalBattles:  0,
		Stages:        make(map[string]*StageDropStats),
	}
}

func (dt *DropTracker) saveDailyReportLocked(rep *DailyDropReport) error {
	rep.SchemaVersion = 1
	rep.UpdatedAt = time.Now().Format(time.RFC3339)
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(dt.dropDir(), rep.Date+".json")
	return atomicWriteFile(path, data)
}

// RecordSettlementWithRetry waits briefly for the settlement drop-card pop-in animation
// to finish (when "战斗结算" title appears earlier than the drop grid), then scans and records drops.
func (dt *DropTracker) RecordSettlementWithRetry(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, img image.Image, taskLabel, stageName string) string {
	if dt == nil || img == nil {
		return ""
	}
	if err := dt.ensureLoaded(); err != nil {
		dt.logf("掉落图库未就绪（跳过本次掉落统计）: %v", err)
		return ""
	}

	evalFrame := func(frame image.Image) (known int, total int, avgScore float64) {
		drops, err := dt.RecognizeFrame(frame)
		if err != nil || len(drops) == 0 {
			return 0, 0, 0
		}
		var sum float64
		for _, d := range drops {
			if !d.Unknown {
				known++
				sum += d.Score
			}
		}
		if known > 0 {
			avgScore = sum / float64(known)
		}
		return known, len(drops), avgScore
	}

	bestImg := img
	bestKnown, bestTotal, bestAvg := evalFrame(img)

	// If initial rising-edge frame already has clean settled drop cards (all known & high confidence)
	// AND "继续" is already visible (animation completed), scan immediately with zero delay.
	continueReady := false
	if ctx != nil {
		if cRec, cErr := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", img); cErr == nil && cRec != nil && cRec.Hit {
			continueReady = true
		}
	}

	if ctrl != nil && !(continueReady && bestTotal > 0 && bestKnown == bestTotal && bestAvg >= 0.86) {
		prevTotal := bestTotal
		for attempt := 0; attempt < 4; attempt++ {
			if tasker != nil && !sleepInterruptible(tasker, 450*time.Millisecond) {
				break
			}
			fresh := captureFrame(ctrl)
			if fresh == nil {
				continue
			}
			// Make sure we haven't already left the settlement screen.
			if ctx != nil {
				if sRec, sErr := ctx.RunRecognition("Battle_Coop_Auto_Settlement", fresh); sErr == nil && sRec != nil && !sRec.Hit {
					break
				}
			}
			k, tot, avg := evalFrame(fresh)
			if k > bestKnown || (k == bestKnown && (tot > bestTotal || (tot == bestTotal && avg > bestAvg))) {
				bestImg = fresh
				bestKnown, bestTotal, bestAvg = k, tot, avg
			}
			if ctx != nil {
				if cRec, cErr := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", fresh); cErr == nil && cRec != nil && cRec.Hit {
					continueReady = true
				}
			}
			if tot > 0 && k == tot && avg >= 0.86 && (continueReady || tot == prevTotal) {
				break
			}
			prevTotal = tot
		}
	}

	return dt.RecordSettlement(ctx, bestImg, taskLabel, stageName)
}

// RecordSettlement recognizes all drop cells on a 720p "战斗结算" frame, persists them into
// data/drops/YYYY-MM-DD.json, refreshes data/drops/report.html, and returns a concise summary string.
func (dt *DropTracker) RecordSettlement(ctx *maa.Context, img image.Image, taskLabel, stageName string) string {
	if dt == nil || img == nil {
		return ""
	}
	if err := dt.ensureLoaded(); err != nil {
		dt.logf("掉落图库未就绪（跳过本次掉落统计）: %v", err)
		return ""
	}

	drops, err := dt.RecognizeFrame(img)
	if err != nil {
		dt.logf("识别掉落失败: %v", err)
		return ""
	}
	for i := range drops {
		drops[i].Quantity = readDropCellQuantity(ctx, img, drops[i].Rect)
	}

	normStage := normalizeStageKey(stageName)
	if normStage == "" {
		normStage = normalizeStageKey(taskLabel)
	}
	if normStage == "" {
		normStage = "未知关卡"
	}
	if strings.TrimSpace(taskLabel) == "" {
		taskLabel = "战斗"
	}

	// Merge duplicate item IDs within the same battle so drop_battles increments at most once per battle.
	type mergedItem struct {
		drop  RecognizedDrop
		total int
	}
	mergedOrder := make([]string, 0, len(drops))
	merged := make(map[string]*mergedItem, len(drops))
	for _, d := range drops {
		if m, exists := merged[d.ItemID]; exists {
			m.total += d.Quantity
		} else {
			mergedOrder = append(mergedOrder, d.ItemID)
			merged[d.ItemID] = &mergedItem{drop: d, total: d.Quantity}
		}
	}

	now := time.Now()
	dateStr := now.Format("2006-01-02")

	dt.mu.Lock()
	rep := dt.loadDailyReportLocked(dateStr)
	rep.TotalBattles++
	st, ok := rep.Stages[normStage]
	if !ok {
		st = &StageDropStats{
			Stage: normStage,
			Task:  taskLabel,
			Items: make(map[string]*ItemDropStat),
		}
		rep.Stages[normStage] = st
	}
	st.Battles++
	if st.Task == "" {
		st.Task = taskLabel
	}
	for _, id := range mergedOrder {
		m := merged[id]
		iconRel := dt.ensureItemIconSaved(id, img, m.drop.Rect)
		cur, exists := st.Items[id]
		if !exists {
			cur = &ItemDropStat{
				ItemID:   id,
				Name:     m.drop.Name,
				Rarity:   m.drop.Rarity,
				Category: m.drop.Category,
				Icon:     iconRel,
			}
			st.Items[id] = cur
		} else {
			// Refresh display name/rarity if previously unknown and now known.
			if cur.Name == "" || strings.HasPrefix(cur.Name, "未收录道具") {
				cur.Name = m.drop.Name
				cur.Rarity = m.drop.Rarity
				cur.Category = m.drop.Category
			}
			if cur.Icon == "" {
				cur.Icon = iconRel
			}
		}
		cur.Count += m.total
		cur.DropBattles++
	}
	if err := dt.saveDailyReportLocked(rep); err != nil {
		dt.logf("保存每日掉落 JSON 失败: %v", err)
	}
	if _, err := dt.generateHTMLReportLocked(); err != nil {
		dt.logf("生成 HTML 掉落日报失败: %v", err)
	}
	dt.mu.Unlock()

	if len(mergedOrder) == 0 {
		dt.logf("[%s | %s] 未检测到掉落格（仅计入场次）", taskLabel, normStage)
		return ""
	}
	parts := make([]string, 0, len(mergedOrder))
	logParts := make([]string, 0, len(mergedOrder))
	for _, id := range mergedOrder {
		m := merged[id]
		parts = append(parts, fmt.Sprintf("%s×%d", m.drop.Name, m.total))
		logParts = append(logParts, fmt.Sprintf("%s(%s)×%d[%.2f]", m.drop.Name, id, m.total, m.drop.Score))
	}
	dt.logf("[%s | %s] 掉落: %s", taskLabel, normStage, strings.Join(logParts, ", "))
	return "🎁 " + strings.Join(parts, "、")
}

// ListDailyReports loads all YYYY-MM-DD.json reports sorted newest first.
func (dt *DropTracker) ListDailyReports() []*DailyDropReport {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.listDailyReportsLocked()
}

func (dt *DropTracker) listDailyReportsLocked() []*DailyDropReport {
	entries, err := os.ReadDir(dt.dropDir())
	if err != nil {
		return nil
	}
	var reports []*DailyDropReport
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		if len(name) != 10 || name[4] != '-' || name[7] != '-' {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(dt.dropDir(), e.Name()))
		if rErr != nil {
			continue
		}
		var rep DailyDropReport
		if jErr := json.Unmarshal(raw, &rep); jErr == nil && rep.Date != "" {
			if rep.Stages == nil {
				rep.Stages = make(map[string]*StageDropStats)
			}
			reports = append(reports, &rep)
		}
	}
	sort.Slice(reports, func(i, j int) bool {
		return reports[i].Date > reports[j].Date
	})
	return reports
}
