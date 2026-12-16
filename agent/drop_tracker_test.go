//go:build windows

package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func drawSyntheticCard(frame *image.NRGBA, dt *DropTracker, id string, cx, cy int) {
	entry := dt.byID[id]
	for y := cy; y < cy+80; y++ {
		for x := cx; x < cx+80; x++ {
			if y == cy || y == cy+79 || x == cx || x == cx+79 {
				frame.SetNRGBA(x, y, color.NRGBA{150, 155, 165, 255})
			} else {
				frame.SetNRGBA(x, y, color.NRGBA{40, 48, 68, 255})
			}
		}
	}
	// Draw dark quantity bar underneath (cy+80..cy+99).
	for y := cy + 80; y < cy+99 && y < frame.Bounds().Max.Y; y++ {
		for x := cx; x < cx+80; x++ {
			frame.SetNRGBA(x, y, color.NRGBA{35, 38, 42, 255})
		}
	}
	tileX := entry.Col * dt.tileSize
	tileY := entry.Row * dt.tileSize
	for dy := 1; dy < 79; dy++ {
		sy := tileY + dy*dt.tileSize/80
		for dx := 1; dx < 79; dx++ {
			sx := tileX + dx*dt.tileSize/80
			off := (sy-dt.atlas.Rect.Min.Y)*dt.atlas.Stride + (sx-dt.atlas.Rect.Min.X)*4
			sr, sg, sb, sa := dt.atlas.Pix[off], dt.atlas.Pix[off+1], dt.atlas.Pix[off+2], dt.atlas.Pix[off+3]
			if sa == 0 {
				continue
			}
			bg := frame.NRGBAAt(cx+dx, cy+dy)
			a := float64(sa) / 255.0
			nr := uint8(float64(sr)*a + float64(bg.R)*(1-a))
			ng := uint8(float64(sg)*a + float64(bg.G)*(1-a))
			nb := uint8(float64(sb)*a + float64(bg.B)*(1-a))
			frame.SetNRGBA(cx+dx, cy+dy, color.NRGBA{nr, ng, nb, 255})
		}
	}
}

func TestDropTrackerAtlasAndSyntheticSettlement(t *testing.T) {
	repoAssets, err := filepath.Abs(filepath.Join("..", "assets"))
	if err != nil {
		t.Fatalf("resolve assets dir: %v", err)
	}
	tmpRoot := t.TempDir()

	dstDropDir := filepath.Join(tmpRoot, "resource", "base", "drop")
	if err := os.MkdirAll(dstDropDir, 0o755); err != nil {
		t.Fatalf("mkdir drop dir: %v", err)
	}
	for _, fn := range []string{"catalog.json", "icons_atlas.png"} {
		data, rErr := os.ReadFile(filepath.Join(repoAssets, "resource", "base", "drop", fn))
		if rErr != nil {
			t.Fatalf("read %s: %v", fn, rErr)
		}
		if wErr := os.WriteFile(filepath.Join(dstDropDir, fn), data, 0o644); wErr != nil {
			t.Fatalf("write %s: %v", fn, wErr)
		}
	}

	dt := newDropTracker(tmpRoot)
	t0 := time.Now()
	if err := dt.ensureLoaded(); err != nil {
		t.Fatalf("ensureLoaded failed: %v", err)
	}
	t.Logf("Loaded %d templates in %v", len(dt.templates), time.Since(t0))
	if len(dt.templates) < 1500 {
		t.Fatalf("expected >= 1500 templates (items + echoes), got %d", len(dt.templates))
	}

	// Test 1: Synthetic settlement with Row 0 at y=466 AND "+ EXTRA +" Row 1 at y=616 (+150px gap).
	frame := image.NewNRGBA(image.Rect(0, 0, 1280, 720))
	draw.Draw(frame, frame.Bounds(), &image.Uniform{color.NRGBA{23, 21, 20, 255}}, image.Point{}, draw.Src)
	drawSyntheticCard(frame, dt, "700440", 78, 466)
	drawSyntheticCard(frame, dt, "700455", 192, 466)
	drawSyntheticCard(frame, dt, "700465", 306, 466)
	drawSyntheticCard(frame, dt, "echo_132027", 78, 616)

	tMatch := time.Now()
	drops, err := dt.RecognizeFrame(frame)
	if err != nil {
		t.Fatalf("RecognizeFrame failed: %v", err)
	}
	t.Logf("Matched %d cells (including +EXTRA+ row & Echo) in %v", len(drops), time.Since(tMatch))
	wantIDs := []string{"700440", "700455", "700465", "echo_132027"}
	if len(drops) != len(wantIDs) {
		t.Fatalf("expected %d drops, got %d: %+v", len(wantIDs), len(drops), drops)
	}
	for i, want := range wantIDs {
		if drops[i].ItemID != want {
			t.Errorf("cell %d: want %s, got %s (%s, score=%.4f)", i, want, drops[i].ItemID, drops[i].Name, drops[i].Score)
		}
	}

	// Verify persistence + HTML report generation.
	summary := dt.RecordSettlement(nil, frame, "特异点讨伐战", "真理之影讨伐战[真源]")
	if !strings.Contains(summary, "追索之勋章") || !strings.Contains(summary, "辉煌阿尔法Ⅱ型") {
		t.Fatalf("unexpected summary: %q", summary)
	}
	repHTMLPath := filepath.Join(tmpRoot, "data", "drops", "report.html")
	htmlRaw, err := os.ReadFile(repHTMLPath)
	if err != nil {
		t.Fatalf("read report.html: %v", err)
	}
	htmlStr := string(htmlRaw)
	if !strings.Contains(htmlStr, "真理之影讨伐战[真源]") || !strings.Contains(htmlStr, "data:image/png;base64,") {
		t.Fatalf("report.html missing expected stage name or base64 icons")
	}

	// Optional real-screenshot regression test (y0=498 layout).
	if realShot := os.Getenv("MET_TEST_SETTLEMENT_PNG"); realShot != "" {
		f, err := os.Open(realShot)
		if err != nil {
			t.Fatalf("open real screenshot %s: %v", realShot, err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatalf("decode real screenshot: %v", err)
		}
		tReal := time.Now()
		realDrops, err := dt.RecognizeFrame(img)
		if err != nil {
			t.Fatalf("RecognizeFrame(real) failed: %v", err)
		}
		t.Logf("Real screenshot matched %d cells in %v:", len(realDrops), time.Since(tReal))
		for i, d := range realDrops {
			t.Logf("  #%d: %s %s [%s] score=%.4f rect=%v", i, d.ItemID, d.Name, d.Rarity, d.Score, d.Rect)
		}
		wantReal := []string{"700440", "700445", "700455", "700465", "700475"}
		if len(realDrops) != len(wantReal) {
			t.Fatalf("real screenshot: want %d drops, got %d", len(wantReal), len(realDrops))
		}
		for i, w := range wantReal {
			if realDrops[i].ItemID != w {
				t.Errorf("real cell %d: want %s, got %s (%s, score=%.4f)", i, w, realDrops[i].ItemID, realDrops[i].Name, realDrops[i].Score)
			}
		}
	}

	// Optional regression test against previously missed real 80x80 crops (Lost Soul, Star Key, Niode, Echoes).
	if unkDir := os.Getenv("MET_TEST_UNK_DIR"); unkDir != "" {
		cases := []struct {
			file   string
			wantID string
		}{
			{"unk_651d0285.png", "770015"},
			{"unk_f0fcf079.png", "700503"},
			{"unk_3c14b0c0.png", "701308"},
			{"unk_36e4e563.png", "echo_132027"},
			{"unk_12212321.png", "echo_132028"},
		}
		for _, tc := range cases {
			p := filepath.Join(unkDir, tc.file)
			f, err := os.Open(p)
			if err != nil {
				t.Fatalf("open %s: %v", p, err)
			}
			im, err := png.Decode(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("decode %s: %v", p, err)
			}
			got := dt.matchCell(im, im.Bounds())
			t.Logf("  %s -> %s %s [%s] score=%.4f", tc.file, got.ItemID, got.Name, got.Rarity, got.Score)
			if got.ItemID != tc.wantID {
				t.Errorf("%s: want %s, got %s (%s, score=%.4f)", tc.file, tc.wantID, got.ItemID, got.Name, got.Score)
			}
		}
	}
}
