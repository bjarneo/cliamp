package ui

import (
	"image/color"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/theme"
)

// Shared ink indices, float32 math helpers, beat/spectrum input state, and
// Braille canvas renderer for the visualizers ported from Music.

const (
	mvInkGround     uint8 = 0
	mvInkDim        uint8 = 1
	mvInkMid        uint8 = 2
	mvInkLit        uint8 = 3
	mvInkHover      uint8 = 4
	mvInkCrest      uint8 = 5
	mvInkFG         uint8 = 6
	mvInkFGDim      uint8 = 7
	mvInkRed        uint8 = 8
	mvInkOrange     uint8 = 9
	mvInkYellow     uint8 = 10
	mvInkGreen      uint8 = 11
	mvInkCyan       uint8 = 12
	mvInkBlue       uint8 = 13
	mvInkMagenta    uint8 = 14
	mvInkRedDim     uint8 = 16
	mvInkOrangeDim  uint8 = 17
	mvInkYellowDim  uint8 = 18
	mvInkGreenDim   uint8 = 19
	mvInkCyanDim    uint8 = 20
	mvInkBlueDim    uint8 = 21
	mvInkMagentaDim uint8 = 22
	mvInkCount            = 23

	mvBandsCount = 32
	mvTau        = float32(6.2831855)
)

var mvHues = [7]uint8{
	mvInkRed, mvInkOrange, mvInkYellow, mvInkGreen, mvInkCyan, mvInkBlue, mvInkMagenta,
}

func mvInkDimOf(hue uint8) uint8 {
	if hue >= mvInkRed && hue <= mvInkMagenta {
		return hue + 8
	}
	return hue
}

// mvInkPriority ranks inks when 8 subpixels share one 2x4 Braille cell so
// highlights and bright lines always win over dim trails and haze.
var mvInkPriority = [mvInkCount]uint8{
	mvInkGround:     0,
	mvInkDim:        1,
	mvInkFGDim:      1,
	mvInkRedDim:     2,
	mvInkOrangeDim:  2,
	mvInkYellowDim:  2,
	mvInkGreenDim:   2,
	mvInkCyanDim:    2,
	mvInkBlueDim:    2,
	mvInkMagentaDim: 2,
	mvInkMid:        3,
	mvInkLit:        4,
	mvInkRed:        5,
	mvInkOrange:     5,
	mvInkYellow:     5,
	mvInkGreen:      5,
	mvInkCyan:       5,
	mvInkBlue:       5,
	mvInkMagenta:    5,
	mvInkHover:      6,
	mvInkFG:         7,
	mvInkCrest:      8,
}

// musicVisANSI caches foreground ANSI escape sequences for each ink index.
// ApplyThemeColors rebuilds it through refreshMusicVisANSI.
var (
	musicVisANSI        [mvInkCount]styleANSI
	musicVisLightGround bool
)

func refreshMusicVisANSI(t theme.Theme) {
	if t.IsDefault() {
		musicVisLightGround = false
		if terminalBG != nil {
			r, g, b := rgb8(terminalBG)
			musicVisLightGround = relativeLuminance(r, g, b) > 0.5
		}
		colors := [mvInkCount]color.Color{
			mvInkDim:        ColorDim,
			mvInkMid:        SpectrumLow,
			mvInkLit:        ColorAccent,
			mvInkHover:      SpectrumMid,
			mvInkCrest:      ColorText,
			mvInkFG:         ColorText,
			mvInkFGDim:      ColorDim,
			mvInkRed:        lipgloss.ANSIColor(9),
			mvInkOrange:     lipgloss.ANSIColor(3),
			mvInkYellow:     lipgloss.ANSIColor(11),
			mvInkGreen:      lipgloss.ANSIColor(10),
			mvInkCyan:       lipgloss.ANSIColor(14),
			mvInkBlue:       lipgloss.ANSIColor(12),
			mvInkMagenta:    lipgloss.ANSIColor(13),
			mvInkRedDim:     lipgloss.ANSIColor(1),
			mvInkOrangeDim:  lipgloss.ANSIColor(3),
			mvInkYellowDim:  lipgloss.ANSIColor(3),
			mvInkGreenDim:   lipgloss.ANSIColor(2),
			mvInkCyanDim:    lipgloss.ANSIColor(6),
			mvInkBlueDim:    lipgloss.ANSIColor(4),
			mvInkMagentaDim: lipgloss.ANSIColor(5),
		}
		musicVisANSI[mvInkGround] = styleANSI{}
		for i := 1; i < mvInkCount; i++ {
			if colors[i] != nil {
				musicVisANSI[i] = foregroundANSI(colors[i])
			} else {
				musicVisANSI[i] = styleANSI{}
			}
		}
		return
	}

	p := PaletteFor(t)
	bg := p.Background
	if bg == nil {
		bg = color.RGBA{R: 0x14, G: 0x14, B: 0x1c, A: 0xff}
	}
	bgR, bgG, bgB := rgb8(bg)
	musicVisLightGround = relativeLuminance(bgR, bgG, bgB) > 0.5

	red := p.Error
	yellow := p.Warning
	green := p.Playing
	accent := p.Accent
	brightFG := p.Text
	dimFG := p.Dim

	orange := blendColor(red, yellow, 0.5)
	var cyan, blue, magenta color.Color
	if musicVisLightGround {
		cyan = blendColor(color.RGBA{R: 0x0b, G: 0x7a, B: 0x88, A: 0xff}, green, 0.25)
		blue = blendColor(color.RGBA{R: 0x24, G: 0x56, B: 0xb8, A: 0xff}, accent, 0.25)
		magenta = blendColor(color.RGBA{R: 0x8f, G: 0x2d, B: 0x99, A: 0xff}, red, 0.25)
	} else {
		cyan = blendColor(color.RGBA{R: 0x4d, G: 0xd0, B: 0xe1, A: 0xff}, green, 0.25)
		blue = blendColor(color.RGBA{R: 0x64, G: 0xa2, B: 0xff, A: 0xff}, accent, 0.25)
		magenta = blendColor(color.RGBA{R: 0xd9, G: 0x78, B: 0xff, A: 0xff}, red, 0.25)
	}

	colors := [mvInkCount]color.Color{
		mvInkDim:        blendColor(accent, bg, 0.55),
		mvInkMid:        blendColor(accent, bg, 0.25),
		mvInkLit:        accent,
		mvInkHover:      blendColor(accent, brightFG, 0.45),
		mvInkCrest:      brightFG,
		mvInkFG:         brightFG,
		mvInkFGDim:      dimFG,
		mvInkRed:        red,
		mvInkOrange:     orange,
		mvInkYellow:     yellow,
		mvInkGreen:      green,
		mvInkCyan:       cyan,
		mvInkBlue:       blue,
		mvInkMagenta:    magenta,
		mvInkRedDim:     blendColor(red, bg, 0.5),
		mvInkOrangeDim:  blendColor(orange, bg, 0.5),
		mvInkYellowDim:  blendColor(yellow, bg, 0.5),
		mvInkGreenDim:   blendColor(green, bg, 0.5),
		mvInkCyanDim:    blendColor(cyan, bg, 0.5),
		mvInkBlueDim:    blendColor(blue, bg, 0.5),
		mvInkMagentaDim: blendColor(magenta, bg, 0.5),
	}
	musicVisANSI[mvInkGround] = styleANSI{}
	for i := 1; i < mvInkCount; i++ {
		if colors[i] != nil {
			musicVisANSI[i] = foregroundANSI(colors[i])
		} else {
			musicVisANSI[i] = styleANSI{}
		}
	}
}

func blendColor(a, b color.Color, t float64) color.Color {
	ar, ag, ab := rgb8(a)
	br, bg, bb := rgb8(b)
	mixCh := func(x, y uint8) uint8 {
		v := float64(x)*(1-t) + float64(y)*t + 0.5
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return color.RGBA{R: mixCh(ar, br), G: mixCh(ag, bg), B: mixCh(ab, bb), A: 0xff}
}

// Fast deterministic float32 math matching Music's SDK.

func mvAbs(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func mvClamp(x, lo, hi float32) float32 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func mvFloor(x float32) float32 {
	w := float32(int32(x))
	if w > x {
		return w - 1
	}
	return w
}

func mvFract(x float32) float32 {
	return x - mvFloor(x)
}

func mvSqrt(x float32) float32 {
	if x <= 0 {
		return 0
	}
	y := math.Float32frombits((math.Float32bits(x) >> 1) + 0x1fbd1df5)
	y = 0.5 * (y + x/y)
	return 0.5 * (y + x/y)
}

func mvSin(x float32) float32 {
	turn := x * (1.0 / mvTau)
	turn -= mvFloor(turn + 0.5)
	y := 8.0*turn - 16.0*turn*mvAbs(turn)
	return 0.225*(y*mvAbs(y)-y) + y
}

func mvCos(x float32) float32 {
	return mvSin(x + mvTau*0.25)
}

func mvMix(from, to, t float32) float32 {
	return from + (to-from)*t
}

func mvSmooth(lo, hi, x float32) float32 {
	t := mvClamp((x-lo)/(hi-lo), 0, 1)
	return t * t * (3 - 2*t)
}

func mvHash(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	return x ^ (x >> 16)
}

func mvHash2(a, b uint32) uint32 {
	return mvHash(a ^ (mvHash(b) + 0x9e3779b9))
}

func mvUnit(seed uint32) float32 {
	return float32(mvHash(seed)>>8) / 16777216.0
}

func mvNoise(x float32, seed uint32) float32 {
	cell := mvFloor(x)
	t := x - cell
	at := uint32(int32(cell))
	a := mvUnit(mvHash2(at, seed))
	b := mvUnit(mvHash2(at+1, seed))
	return mvMix(a, b, t*t*(3-2*t))
}

var mvBayerTable [64]float32

func init() {
	for row := range uint32(8) {
		for col := range uint32(8) {
			mixed := col ^ row
			var v uint32
			for bit := range uint32(3) {
				v = (v << 2) | (((mixed >> bit) & 1) << 1) | ((row >> bit) & 1)
			}
			mvBayerTable[(row<<3)|col] = (float32(v) + 0.5) / 64.0
		}
	}
}

func mvBayer(col, row int) float32 {
	return mvBayerTable[((row&7)<<3)|(col&7)]
}

func mvLit(level float32, col, row int) bool {
	return level > mvBayer(col, row)
}

func mvAtan2(y, x float32) float32 {
	return float32(math.Atan2(float64(y), float64(x)))
}

func mvExp(x float32) float32 {
	return float32(math.Exp(float64(x)))
}

// musicVisCanvas is the per-pixel ink buffer drawn by a Music visualizer engine
// and packed into 2x4 Braille cells for terminal rendering.
type musicVisCanvas struct {
	cells []uint8
	cols  int
	rows  int
}

func (c *musicVisCanvas) resize(cols, rows int) bool {
	if cols < 0 {
		cols = 0
	}
	if rows < 0 {
		rows = 0
	}
	need := cols * rows
	if cols == c.cols && rows == c.rows && len(c.cells) == need {
		return false
	}
	if cap(c.cells) >= need {
		c.cells = c.cells[:need]
		clear(c.cells)
	} else {
		c.cells = make([]uint8, need)
	}
	c.cols = cols
	c.rows = rows
	return true
}

func (c *musicVisCanvas) clear(ink uint8) {
	if ink == 0 {
		clear(c.cells)
		return
	}
	for i := range c.cells {
		c.cells[i] = ink
	}
}

func (c *musicVisCanvas) set(col, row int, ink uint8) {
	if col >= 0 && row >= 0 && col < c.cols && row < c.rows {
		c.cells[row*c.cols+col] = ink
	}
}

func (c *musicVisCanvas) get(col, row int) uint8 {
	if col >= 0 && row >= 0 && col < c.cols && row < c.rows {
		return c.cells[row*c.cols+col]
	}
	return mvInkGround
}

func (c *musicVisCanvas) disc(col, row int, radius float32, ink uint8) {
	reach := int(radius) + 1
	r2 := radius * radius
	for dr := -reach; dr <= reach; dr++ {
		for dc := -reach; dc <= reach; dc++ {
			if float32(dc*dc+dr*dr) <= r2 {
				c.set(col+dc, row+dr, ink)
			}
		}
	}
}

// renderBraille packs c.cells (rows*4 by cols*2) into rows lines of cols
// Braille glyphs, choosing the highest-priority ink in each 2x4 cell.
func (c *musicVisCanvas) renderBraille(rows, cols int) string {
	if rows <= 0 || cols <= 0 {
		return strings.Repeat("\n", max(0, rows-1))
	}
	if c.rows < rows*4 || c.cols < cols*2 {
		return strings.Repeat("\n", max(0, rows-1))
	}
	var sb strings.Builder
	sb.Grow(rows * (cols*6 + 16))
	w := styleRunWriter{sb: &sb}
	dotCols := c.cols
	cells := c.cells
	span := cols * 2
	for row := range rows {
		if row > 0 {
			sb.WriteByte('\n')
		}
		activeInk := mvInkGround
		w.switchStyle(styleANSI{})
		baseRow := row * 4 * dotCols
		r0 := cells[baseRow : baseRow+span]
		r1 := cells[baseRow+dotCols : baseRow+dotCols+span]
		r2 := cells[baseRow+2*dotCols : baseRow+2*dotCols+span]
		r3 := cells[baseRow+3*dotCols : baseRow+3*dotCols+span]
		for x := 0; x < span; x += 2 {
			t00, t01 := r0[x], r0[x+1]
			t10, t11 := r1[x], r1[x+1]
			t20, t21 := r2[x], r2[x+1]
			t30, t31 := r3[x], r3[x+1]
			if (t00 | t01 | t10 | t11 | t20 | t21 | t30 | t31) == 0 {
				w.writeBraille(0)
				continue
			}
			var mask byte
			var cellInk uint8
			var bestPrio uint8
			if t00 != 0 {
				mask |= 0x01
				if p := mvInkPrio(t00); p > bestPrio {
					bestPrio, cellInk = p, t00
				}
			}
			if t01 != 0 {
				mask |= 0x08
				if p := mvInkPrio(t01); p > bestPrio {
					bestPrio, cellInk = p, t01
				}
			}
			if t10 != 0 {
				mask |= 0x02
				if p := mvInkPrio(t10); p > bestPrio {
					bestPrio, cellInk = p, t10
				}
			}
			if t11 != 0 {
				mask |= 0x10
				if p := mvInkPrio(t11); p > bestPrio {
					bestPrio, cellInk = p, t11
				}
			}
			if t20 != 0 {
				mask |= 0x04
				if p := mvInkPrio(t20); p > bestPrio {
					bestPrio, cellInk = p, t20
				}
			}
			if t21 != 0 {
				mask |= 0x20
				if p := mvInkPrio(t21); p > bestPrio {
					bestPrio, cellInk = p, t21
				}
			}
			if t30 != 0 {
				mask |= 0x40
				if p := mvInkPrio(t30); p > bestPrio {
					bestPrio, cellInk = p, t30
				}
			}
			if t31 != 0 {
				mask |= 0x80
				if mvInkPrio(t31) > bestPrio {
					cellInk = t31
				}
			}
			if cellInk != activeInk {
				activeInk = cellInk
				if cellInk < mvInkCount {
					w.switchStyle(musicVisANSI[cellInk])
				} else {
					w.switchStyle(styleANSI{})
				}
			}
			w.writeBraille(mask)
		}
		w.flush()
	}
	return sb.String()
}

func mvInkPrio(ink uint8) uint8 {
	if ink < mvInkCount {
		return mvInkPriority[ink]
	}
	return 0
}

// musicVisInput holds one frame's audio and timing snapshot for a Music engine.
type musicVisInput struct {
	playing  bool
	beat     bool
	light    bool
	time     float64
	dt       float32
	pulse    float32
	loudness float32
	cols     int
	rows     int
	bands    int
	levels   [mvBandsCount]float32
	peaks    [mvBandsCount]float32
}

func (in *musicVisInput) levelAt(x float32) float32 {
	if in.bands <= 0 {
		return 0
	}
	at := int(mvClamp(x, 0, 1) * float32(in.bands))
	if at >= in.bands {
		at = in.bands - 1
	}
	return in.levels[at]
}

// mvBandRange averages input levels in the normalized frequency range [lo, hi].
func (in *musicVisInput) bandRange(lo, hi float32) float32 {
	if in.bands <= 0 {
		return 0
	}
	n := in.bands
	from := int(mvClamp(lo, 0, 1) * float32(n))
	to := int(mvClamp(hi, 0, 1)*float32(n) + 0.5)
	if to <= from {
		to = from + 1
	}
	if from >= n {
		from = n - 1
	}
	if to > n {
		to = n
	}
	var sum float32
	for i := from; i < to; i++ {
		sum += in.levels[i]
	}
	return sum / float32(to-from)
}

type musicVisEngine interface {
	resize(cols, rows int)
	draw(in *musicVisInput, canvas *musicVisCanvas)
}

// musicVisDriver adapts a Music visualizer engine to cliamp's visModeDriver.
type musicVisDriver struct {
	newEngine func() musicVisEngine
	engine    musicVisEngine
	canvas    musicVisCanvas
	input     musicVisInput

	lastTick     time.Time
	prevLevels   [mvBandsCount]float32
	fluxMean     float32
	fluxDev      float32
	beatCooldown float32

	drawn     bool
	drawnCols int
	drawnRows int
}

func newMusicVisDriver(factory func() musicVisEngine) func() visModeDriver {
	return func() visModeDriver {
		return &musicVisDriver{
			newEngine: factory,
			fluxMean:  0.04,
			fluxDev:   0.02,
		}
	}
}

func (*musicVisDriver) AnalysisSpec(*Visualizer) VisAnalysisSpec {
	return spectrumAnalysisSpec(mvBandsCount)
}

func (*musicVisDriver) TickInterval(_ *Visualizer, ctx VisTickContext) time.Duration {
	return defaultDriverTickInterval(ctx)
}

func (d *musicVisDriver) OnEnter(*Visualizer) {
	d.engine = d.newEngine()
	d.canvas.resize(0, 0)
	d.input = musicVisInput{}
	d.lastTick = time.Time{}
	clear(d.prevLevels[:])
	d.fluxMean = 0.04
	d.fluxDev = 0.02
	d.beatCooldown = 0
	d.drawn = false
	d.drawnCols = 0
	d.drawnRows = 0
}

func (*musicVisDriver) OnLeave(*Visualizer) {}

func (d *musicVisDriver) syncAudio(v *Visualizer, dt float32, playing bool) {
	bands := v.SmoothedBands()
	n := min(len(bands), mvBandsCount)
	d.input.bands = n
	var sum float32
	var flux float32
	bassLimit := max(1, n/3)
	for i := range n {
		lvl := mvClamp(float32(bands[i]), 0, 1)
		d.input.levels[i] = lvl
		sum += lvl
		if lvl > d.input.peaks[i] {
			d.input.peaks[i] = lvl
		} else if dt > 0 {
			d.input.peaks[i] = max(0, d.input.peaks[i]-dt*0.85)
		}
		if i < bassLimit {
			if diff := lvl - d.prevLevels[i]; diff > 0 {
				flux += diff
			}
		}
		d.prevLevels[i] = lvl
	}
	for i := n; i < mvBandsCount; i++ {
		d.input.levels[i] = 0
		d.input.peaks[i] = 0
		d.prevLevels[i] = 0
	}

	mean := float32(0)
	if n > 0 {
		mean = sum / float32(n)
	}
	if dt > 0 {
		alpha := mvClamp(dt*8, 0, 1)
		d.input.loudness = mvMix(d.input.loudness, mean, alpha)
	} else {
		d.input.loudness = mean
	}

	d.input.beat = false
	if dt > 0 {
		if d.beatCooldown > 0 {
			d.beatCooldown = max(0, d.beatCooldown-dt)
		}
		if playing && n > 0 {
			normFlux := flux / float32(bassLimit)
			thresh := max(d.fluxMean+1.65*d.fluxDev, 0.055)
			if normFlux > thresh && d.beatCooldown <= 0 && mean > 0.06 {
				d.input.beat = true
				d.input.pulse = 1
				d.beatCooldown = 0.25
			}
			d.fluxMean = d.fluxMean*0.92 + normFlux*0.08
			d.fluxDev = d.fluxDev*0.92 + mvAbs(normFlux-d.fluxMean)*0.08
		}
		if !d.input.beat {
			d.input.pulse *= mvExp(-dt * 6.5)
			if d.input.pulse < 0.005 {
				d.input.pulse = 0
			}
		}
	}
}

func (d *musicVisDriver) Tick(v *Visualizer, ctx VisTickContext) {
	defaultDriverTick(v, ctx, d.AnalysisSpec(v))
	if ctx.OverlayActive {
		d.lastTick = time.Time{}
		return
	}
	if !ctx.Now.IsZero() && ctx.Now.Equal(d.lastTick) {
		return
	}
	dt := float32(clampFrameDT(ctx.Now, d.lastTick, TickFast).Seconds())
	if dt > 0.1 {
		dt = 0.1
	}
	d.lastTick = ctx.Now

	playing := ctx.Playing && !ctx.Paused
	d.syncAudio(v, dt, playing)
	d.input.playing = playing
	d.input.light = musicVisLightGround
	d.input.dt = dt
	if playing || dt > 0 {
		d.input.time += float64(dt)
	}

	cols, rows := v.columns(), v.Rows
	if cols <= 0 || rows <= 0 {
		return
	}
	if d.engine == nil {
		d.engine = d.newEngine()
	}
	dotCols, dotRows := cols*2, rows*4
	d.input.cols = dotCols
	d.input.rows = dotRows
	if d.canvas.resize(dotCols, dotRows) {
		d.engine.resize(dotCols, dotRows)
	}
	d.engine.draw(&d.input, &d.canvas)
	d.drawn = true
	d.drawnCols = cols
	d.drawnRows = rows
}

func (d *musicVisDriver) Render(v *Visualizer) string {
	rows, cols := v.Rows, v.columns()
	if rows <= 0 || cols <= 0 {
		return strings.Repeat("\n", max(0, rows-1))
	}
	if !d.drawn || d.drawnCols != cols || d.drawnRows != rows {
		if d.engine == nil {
			d.engine = d.newEngine()
		}
		dotCols, dotRows := cols*2, rows*4
		if d.canvas.resize(dotCols, dotRows) {
			d.engine.resize(dotCols, dotRows)
		}
		d.syncAudio(v, 0, false)
		d.input.cols = dotCols
		d.input.rows = dotRows
		d.input.dt = 0
		d.input.light = musicVisLightGround
		d.engine.draw(&d.input, &d.canvas)
		d.drawn = true
		d.drawnCols = cols
		d.drawnRows = rows
	}
	return d.canvas.renderBraille(rows, cols)
}
