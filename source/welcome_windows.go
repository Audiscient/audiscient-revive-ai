//go:build windows

package main

// Draw the introductory card at the same DPI as the native buttons.
func drawWelcome(d *drawControl) bool {
	dc, b := d.dc, d.area
	fillArea(dc, b, night)
	rounded(dc, b, surface, rgb(45, 69, 83), 22)
	mid := b.Bottom / 2
	left := unit(32)
	textArea(dc, rect{left, mid - unit(59), b.Right - unit(230), mid - unit(36)}, "LOCAL FILES    /    READ-ONLY SCAN", ui.smallFont, mint, 32)
	textArea(dc, rect{left, mid - unit(37), b.Right - unit(230), mid + unit(3)}, "Check your Codex files", ui.titleFont, ink, 32)
	textArea(dc, rect{left, mid + unit(11), b.Right - unit(230), b.Bottom - unit(3)}, "Scan first. Repair only the checked copies.\nYou decide what goes back into Codex.", ui.baseFont, dim, 16)
	x := b.Right - unit(154)
	box := func(a, c, e, f int) rect { return rect{x + unit(a), mid + unit(c), x + unit(e), mid + unit(f)} }
	pt := func(a, c int) point { return point{x + unit(a), mid + unit(c)} }
	rounded(dc, box(-105, -44, 59, 49), rgb(24, 53, 65), rgb(50, 104, 116), 16)
	rounded(dc, box(-75, -61, 36, 21), raised, rgb(93, 145, 165), 14)
	for i, n := range []int{16, -1, 11} {
		y := -45 + i*11
		lineDC(dc, cyan, 2, pt(-56, y), pt(n, y))
	}
	rounded(dc, box(-106, -9, 62, 57), rgb(22, 69, 75), rgb(60, 139, 140), 14)
	for i := 0; i < 3; i++ {
		lineDC(dc, mint, 2, pt(-85, 13+8*i), pt(-48-i*7, 13+8*i))
	}
	rounded(dc, box(12, -26, 96, 58), sea, rgb(60, 139, 140), 24)
	lineDC(dc, mint, 3, pt(54, -14), pt(82, -3), pt(81, 15), pt(76, 28), pt(66, 39), pt(54, 46), pt(42, 39), pt(32, 28), pt(27, 15), pt(26, -3), pt(54, -14))
	lineDC(dc, mint, 3, pt(41, 13), pt(51, 22), pt(68, 5))
	return true
}
