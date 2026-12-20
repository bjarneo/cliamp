package ui

import "math"

// LightSynth implements the VLM/Neon-style vector kaleidoscope synthesizer
// ported from Music: neon polygons, ribbons, wave rings, sprays, square
// tunnels, and moons turning in 2–8-way symmetries with zooming, twisting,
// rainbow-cycling vector echoes and beat hot rings.

const (
	lsSparks     = 72
	lsSquares    = 10
	lsSquareLife = float32(1.5)
	lsSquareGap  = float32(0.4)
	lsSquareSide = float32(0.70710678)
	lsPinch      = float32(0.5)
	lsStar       = float32(0.45)
	lsPoints     = 200
	lsBlendDur   = float32(1.6)
	lsGap        = float32(1.0 / 3.0)
	lsBeatGap    = float32(8.0)
	lsBanks      = 8
	lsEchoes     = 20
	lsEchoStep   = float32(1.0 / 10.0)
	lsQuietEcho  = float32(0.25)
	lsQuietGain  = float32(1.35)
	lsEchoPoints = 416
	lsEchoLines  = 24
	lsUnit       = float32(2048.0)
	lsEchoCells  = float32(48.0)
	lsBent       = 320
	lsPartCells  = float32(3.0)
	lsPart       = float32(0.07)
	lsEchoLight  = float32(0.8)
	lsHotLight   = float32(1.6)
	lsHotDur     = float32(0.4)
	lsTaper      = float32(0.15)
	lsFaint      = float32(0.14)
	lsSolid      = float32(0.45)
	lsThinAge    = float32(0.3)
	lsKeepScale  = float32(2.0)
	lsKeep       = float32(0.4)
	lsFly        = float32(6.0)
	lsTwistEdge  = float32(1.5)
	lsSmallRad   = float32(20.0)
	lsRoomy      = float32(480.0)
	lsHotShare   = float32(0.12)
	lsSpreadX    = float32(0.7548777)
	lsSpreadY    = float32(0.5698403)
	lsHotInk     = mvInkCrest
	lsHotCode    = uint8(15)
	lsShadeShare = float32(0.2)
	lsTurnSteps  = float32(256.0)
	lsHueStep    = lsTurnSteps / 7.0
	lsQuietHues  = float32(1.6)
	lsLoudHues   = float32(9.0)
	lsStiff      = float32(160.0)
	lsDamp       = float32(13.0)

	lsShapePolygon uint8 = 1
	lsShapeRibbon  uint8 = 2
	lsShapeWave    uint8 = 4
	lsShapeSpray   uint8 = 8
	lsShapeTunnel  uint8 = 16
	lsShapeMoons   uint8 = 32
)

var lsInks = [16]uint8{
	mvInkGround,
	mvInkRedDim, mvInkOrangeDim, mvInkYellowDim, mvInkGreenDim, mvInkCyanDim, mvInkBlueDim, mvInkMagentaDim,
	mvInkRed, mvInkOrange, mvInkYellow, mvInkGreen, mvInkCyan, mvInkBlue, mvInkMagenta,
	lsHotInk,
}

type lsBank struct {
	order  uint32
	mirror bool
	shapes uint8
	turn   float32
	zoom   float32
	twist  float32
	petal  float32
	beats  uint32
	sides  uint32
	star   bool
	fa, fb float32
	hue    float32
}

var lsTemplates = [lsBanks]lsBank{
	{order: 6, mirror: true, shapes: lsShapePolygon | lsShapeWave, sides: 3, turn: 0.25, zoom: 0.35, beats: 8, fa: 2, fb: 3},
	{order: 4, mirror: true, shapes: lsShapeRibbon | lsShapeSpray, sides: 4, turn: 0.2, zoom: 0.5, beats: 8, fa: 1, fb: 2},
	{order: 4, mirror: true, shapes: lsShapeTunnel | lsShapePolygon, sides: 4, turn: 0.35, zoom: 0.4, twist: 0.9, beats: 8, fa: 2, fb: 3},
	{order: 8, mirror: true, shapes: lsShapeSpray | lsShapePolygon, sides: 4, star: true, turn: 0.3, zoom: 0.7, petal: 0.25, beats: 8, fa: 2, fb: 3},
	{order: 6, mirror: false, shapes: lsShapeWave | lsShapeRibbon, sides: 4, turn: 0.3, zoom: -0.35, twist: 1.0, beats: 8, fa: 3, fb: 2},
	{order: 2, mirror: true, shapes: lsShapeRibbon | lsShapePolygon, sides: 5, turn: 0.4, zoom: 0.45, beats: 8, fa: 1, fb: 3},
	{order: 8, mirror: true, shapes: lsShapeTunnel | lsShapeWave, sides: 4, turn: 0.2, zoom: 0.3, petal: 0.3, beats: 8, fa: 2, fb: 3},
	{order: 5, mirror: false, shapes: lsShapeMoons | lsShapePolygon | lsShapeSpray, sides: 3, turn: 0.45, zoom: 0.55, twist: 0.6, beats: 8, fa: 2, fb: 3},
}

func lsCorners(order uint32, mirror bool) []uint32 {
	switch order {
	case 2:
		if mirror {
			return []uint32{3, 4, 5, 6}
		}
		return []uint32{3, 5}
	case 4:
		if mirror {
			return []uint32{3, 4, 6}
		}
		return []uint32{3, 6}
	case 5:
		if mirror {
			return []uint32{3, 5}
		}
		return []uint32{3, 4}
	case 6:
		if mirror {
			return []uint32{3, 4, 6}
		}
		return []uint32{3, 4}
	default:
		return []uint32{3}
	}
}

func lsBanksFor(seed uint32) [lsBanks]lsBank {
	list := lsTemplates
	h := seed ^ 0x51a7e5d1
	for i := lsBanks - 1; i >= 1; i-- {
		h = mvHash(h)
		j := int(h % uint32(i+1))
		list[i], list[j] = list[j], list[i]
	}
	for i := range lsBanks {
		r := func(k uint32) float32 { return mvUnit(mvHash2(mvHash2(seed, uint32(i)), k)) }
		if r(1) < 0.5 {
			list[i].turn = -list[i].turn
			list[i].twist = -list[i].twist
		}
		if r(2) < 0.5 {
			list[i].beats = 4
		} else {
			list[i].beats = 8
		}
		list[i].hue = mvFloor(r(3) * 7)
		if list[i].shapes&lsShapeTunnel == 0 && !list[i].star {
			fit := lsCorners(list[i].order, list[i].mirror)
			list[i].sides = fit[min(int(r(4)*float32(len(fit))), len(fit)-1)]
		}
		if r(5) < 0.5 {
			list[i].fa, list[i].fb = list[i].fb, list[i].fa
		}
	}
	return list
}

func lsCode(ink uint8) uint8 {
	if ink >= mvInkRed && ink <= mvInkMagenta {
		return ink
	}
	if ink >= mvInkRedDim && ink <= mvInkMagentaDim {
		return ink - 15
	}
	if ink == lsHotInk {
		return lsHotCode
	}
	return 0
}

func lsCodeRank(c uint8) uint8 {
	switch {
	case c == 0:
		return 0
	case c <= 7:
		return 1
	case c == lsHotCode:
		return 3
	default:
		return 2
	}
}

func lsRank(ink uint8) uint8 {
	switch ink {
	case mvInkGround:
		return 0
	case mvInkFG, mvInkCrest:
		return 3
	case mvInkLit, mvInkHover, mvInkRed, mvInkOrange, mvInkYellow, mvInkGreen, mvInkCyan, mvInkBlue, mvInkMagenta:
		return 2
	default:
		return 1
	}
}

func lsSign(x float32) float32 {
	if x < 0 {
		return -1
	}
	if x > 0 {
		return 1
	}
	return 0
}

func lsWrap(x, period float32) float32 {
	return x - mvFloor(x/period)*period
}

func lsEase(rate, dt float32) float32 {
	return 1 - mvExp(-rate*dt)
}

func lsMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 8 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/8.0)
	}
	return sum / 8.0
}

func lsFollow(v *float32, target, dt, fall float32) {
	if target > *v {
		*v += (target - *v) * lsEase(25, dt)
	} else {
		*v = max(*v-fall*dt, target)
	}
}

func lsHueByte(hue float32) uint8 {
	return uint8(uint32(mvFract(hue/7)*lsTurnSteps + 0.5))
}

func lsByteInk(b uint8) uint8 {
	return mvHues[(int(b)*7)>>8]
}

func lsHueInk(hue float32) uint8 {
	return lsByteInk(lsHueByte(hue))
}

type lsSym struct {
	turns  [8][2]float32
	order  int
	mirror bool
}

func newLSSym(order uint32, mirror bool, phi float32) lsSym {
	o := max(1, min(8, int(order)))
	s := lsSym{order: o, mirror: mirror}
	for k := range o {
		a := phi + mvTau*float32(k)/float32(o)
		s.turns[k] = [2]float32{mvCos(a), mvSin(a)}
	}
	return s
}

func (s *lsSym) copies() int {
	if s.mirror {
		return 2 * s.order
	}
	return s.order
}

func (s *lsSym) apply(j int, p [2]float32) [2]float32 {
	cs := s.turns[j%s.order]
	y := p[1]
	if j >= s.order {
		y = -y
	}
	return [2]float32{cs[0]*p[0] - cs[1]*y, cs[1]*p[0] + cs[0]*y}
}

type lsPen struct {
	hue, level, echo        float32
	closed, pulse, glow, ld bool
}

type lsSpark struct {
	r, a, v, w, age, life, hue float32
	order                      uint32
	mirror                     bool
}

type lsSquare struct {
	age, turn, spin, hue float32
	order                uint32
	mirror               bool
}

type lsDrift struct {
	dt, zoom, twist, petal, fade, fly float32
}

func lsPetal(x, y float32, order uint32) float32 {
	r2 := x*x + y*y
	if r2 < 1e-6 {
		return 0
	}
	re, im := x, y
	for k := uint32(1); k < order; k++ {
		re, im = re*x-im*y, re*y+im*x
	}
	size := float32(1)
	for range order / 2 {
		size *= r2
	}
	if order%2 == 1 {
		size *= mvSqrt(r2)
	}
	return re / size
}

type lsEchoLine struct {
	start, end, inner uint16
	hue, level, order uint8
	mirror, closed    bool
	wire, lead        bool
}

type lsEcho struct {
	light, age         float32
	hot, odd           bool
	zoom, twist, petal float32
	clock              uint8
	lines              [lsEchoLines]lsEchoLine
	count              int
	pts                [lsEchoPoints][2]int16
	used               int
}

func lsDistOrigin(a, b [2]float32) float32 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	t := float32(0)
	if l2 > 0 {
		t = mvClamp(-(a[0]*dx+a[1]*dy)/l2, 0, 1)
	}
	x, y := a[0]+t*dx, a[1]+t*dy
	return mvSqrt(x*x + y*y)
}

func lsStepOf(v float32) int16 {
	return int16(mvClamp(v*lsUnit, -32000, 32000))
}

func (e *lsEcho) push(pts [][2]float32, pen lsPen, sym *lsSym) {
	level := uint8(mvClamp(pen.level*pen.echo, 0, 1) * 255)
	if level < 8 || len(pts) < 2 || e.count >= lsEchoLines || e.used+len(pts) > lsEchoPoints {
		return
	}
	start := e.used
	for i, p := range pts {
		e.pts[start+i] = [2]int16{lsStepOf(p[0]), lsStepOf(p[1])}
	}
	inner := float32(math.MaxFloat32)
	for i := 0; i+1 < len(pts); i++ {
		inner = min(inner, lsDistOrigin(pts[i], pts[i+1]))
	}
	if pen.closed {
		inner = min(inner, lsDistOrigin(pts[len(pts)-1], pts[0]))
	}
	e.used += len(pts)
	e.lines[e.count] = lsEchoLine{
		start:  uint16(start),
		end:    uint16(e.used),
		inner:  uint16(mvClamp(inner*lsUnit, 0, 65535)),
		hue:    lsHueByte(pen.hue),
		level:  level,
		order:  uint8(sym.order),
		mirror: sym.mirror,
		closed: pen.closed,
		wire:   !pen.glow,
		lead:   pen.ld,
	}
	e.count++
}

func (e *lsEcho) young() bool { return e.hot && e.light > 0 && e.age < lsHotDur }

func lsClip(a, b [2]float32, pad, cols, rows float32) ([2]float32, [2]float32, bool) {
	lo, right, bot := -pad, cols+pad, rows+pad
	if (a[0] < lo && b[0] < lo) || (a[1] < lo && b[1] < lo) || (a[0] > right && b[0] > right) || (a[1] > bot && b[1] > bot) {
		return a, b, false
	}
	inside := func(p [2]float32) bool { return p[0] >= lo && p[0] <= right && p[1] >= lo && p[1] <= bot }
	if inside(a) && inside(b) {
		return a, b, true
	}
	dx, dy := b[0]-a[0], b[1]-a[1]
	t0, t1 := float32(0), float32(1)
	edges := [4][2]float32{{-dx, a[0] + pad}, {dx, cols + pad - a[0]}, {-dy, a[1] + pad}, {dy, rows + pad - a[1]}}
	for _, pq := range edges {
		p, q := pq[0], pq[1]
		if p == 0 {
			if q < 0 {
				return a, b, false
			}
		} else if p < 0 {
			t0 = max(t0, q/p)
		} else {
			t1 = min(t1, q/p)
		}
	}
	if t0 > t1 {
		return a, b, false
	}
	na, nb := a, b
	if t0 > 0 {
		na = [2]float32{a[0] + t0*dx, a[1] + t0*dy}
	}
	if t1 < 1 {
		nb = [2]float32{a[0] + t1*dx, a[1] + t1*dy}
	}
	return na, nb, true
}

func lsPolygon(out [][2]float32, sides uint32, inner, r, cx, cy, turn float32) int {
	star := inner < 1
	corners := int(sides)
	if star {
		corners *= 2
	}
	corners = min(corners, len(out))
	for k := range corners {
		a := turn + mvTau*float32(k)/float32(corners)
		rr := r
		if star && k%2 == 1 {
			rr = r * inner
		}
		out[k] = [2]float32{cx + rr*mvCos(a), cy + rr*mvSin(a)}
	}
	return corners
}

type lsStyle struct {
	hue   uint8
	level float32
	hot   bool
	glow  bool
}

func (s *lsStyle) core(col, row int) uint8 {
	l := s.level
	if s.hot {
		return lsHotInk
	}
	if l >= 0.65 || (l >= 0.45 && mvLit((l-0.45)/0.2, col, row)) {
		return s.hue
	}
	if l >= 0.2 || mvLit(l/0.2, col, row) {
		return mvInkDimOf(s.hue)
	}
	return mvInkGround
}

func (s *lsStyle) glows() bool { return s.glow && s.level >= 0.5 }

func (s *lsStyle) glowPart() float32 {
	if s.glows() {
		return mvClamp((s.level-0.5)/0.2, 0, 1)
	}
	return 0
}

type lsNeon struct {
	cells       []uint8
	cols, rows  int
	cx, cy, r   float32
	core        int
	pulse       float32
	sparse      float32
	glowing     bool
	crowded     bool
	counting    bool
	hasSqueeze  bool
	squeezeSide float32
	squeezeKeep float32
	markedMid   uint32
	markedSide  uint32
}

func (n *lsNeon) at(p [2]float32) [2]float32 {
	return [2]float32{n.cx + n.r*p[0], n.cy + n.r*p[1]}
}

func (n *lsNeon) near() float32 {
	step := (1 + 5/n.r) / n.r
	return step * step
}

func (n *lsNeon) put(col, row int, ink uint8) {
	if col < 0 || row < 0 || col >= n.cols || row >= n.rows || ink == mvInkGround {
		return
	}
	idx := row*n.cols + col
	c := n.cells[idx]
	if lsRank(ink) >= lsCodeRank(c&15) {
		n.cells[idx] = (c & 0xf0) | lsCode(ink)
	}
}

func (n *lsNeon) set(col, row int, ink, mark uint8) {
	if col < 0 || row < 0 || col >= n.cols || row >= n.rows {
		return
	}
	idx := row*n.cols + col
	c := n.cells[idx]
	last, now := c&0xf0, c&15
	if !n.counting {
		n.cells[idx] = last | lsCode(ink)
	} else if mark == 1 && now != 1 {
		if now == 2 {
			n.markedSide--
		}
		n.markedMid++
		n.cells[idx] = last | 1
	} else if now == 0 {
		n.markedSide++
		n.cells[idx] = last | 2
	}
}

func (n *lsNeon) thin(a, b [2]float32, ink uint8, density, keep float32, width int, edge float32) {
	a, b, ok := lsClip(a, b, float32(width), float32(n.cols), float32(n.rows))
	if !ok {
		return
	}
	dx, dy := b[0]-a[0], b[1]-a[1]
	steps := int(min(float32(4095), max(mvAbs(dx), mvAbs(dy)))) + 1
	sx, sy := dx/float32(steps), dy/float32(steps)
	x, y := a[0], a[1]
	if width == 1 {
		for range steps + 1 {
			col, row := int(mvFloor(x)), int(mvFloor(y))
			kept := keep >= 1 || mvFract(lsSpreadX*float32(col)+lsSpreadY*float32(row)) < keep
			if kept && (density >= 1 || mvLit(density, col, row)) {
				n.set(col, row, ink, 1)
			}
			x += sx
			y += sy
		}
		return
	}
	lo, hi := -(width-1)/2, width/2
	side := density * edge
	for range steps + 1 {
		c, r := int(mvFloor(x)), int(mvFloor(y))
		for row := r + lo; row <= r+hi; row++ {
			for col := c + lo; col <= c+hi; col++ {
				mid := row == r && col == c
				part := side
				mark := uint8(2)
				if mid {
					part = density
					mark = 1
				}
				if part >= 1 || mvLit(part, col, row) {
					n.set(col, row, ink, mark)
				}
			}
		}
		x += sx
		y += sy
	}
}

func (n *lsNeon) line(a, b [2]float32, st *lsStyle) {
	if n.glowing && !st.glows() {
		return
	}
	a, b, ok := lsClip(a, b, 4, float32(n.cols), float32(n.rows))
	if !ok {
		return
	}
	dx, dy := b[0]-a[0], b[1]-a[1]
	steps := int(min(float32(4095), max(mvAbs(dx), mvAbs(dy)))) + 1
	sx, sy := dx/float32(steps), dy/float32(steps)
	x, y := a[0], a[1]
	lo, hi := -(n.core-1)/2, n.core/2
	glow := lsCode(mvInkDimOf(st.hue))
	part := st.glowPart()
	for range steps + 1 {
		c, r := int(mvFloor(x)), int(mvFloor(y))
		if n.glowing {
			for row := max(0, r+lo-1); row < min(n.rows, r+hi+2); row++ {
				for col := max(0, c+lo-1); col < min(n.cols, c+hi+2); col++ {
					if part >= 1 || mvLit(part, col, row) {
						idx := row*n.cols + col
						n.cells[idx] = (n.cells[idx] & 0xf0) | glow
					}
				}
			}
		} else {
			for dr := lo; dr <= hi; dr++ {
				for dc := lo; dc <= hi; dc++ {
					n.put(c+dc, r+dr, st.core(c+dc, r+dr))
				}
			}
		}
		x += sx
		y += sy
	}
}

func (n *lsNeon) stroke(pts [][2]float32, pen lsPen, sym *lsSym) {
	if pen.level < 0.03 || len(pts) < 2 {
		return
	}
	hot := pen.pulse && pen.ld && (pen.glow || !n.crowded) && n.pulse*pen.level > 0.45
	st := lsStyle{hue: lsHueInk(pen.hue), level: pen.level, hot: hot, glow: pen.glow}
	if n.glowing && !st.glows() {
		return
	}
	var keep [lsPoints][2]float32
	near := n.near()
	count := min(len(pts), lsPoints)
	m := 0
	for i := range count {
		p := pts[i]
		if m > 0 && i+1 < count {
			dx, dy := p[0]-keep[m-1][0], p[1]-keep[m-1][1]
			if dx*dx+dy*dy < near {
				continue
			}
		}
		keep[m] = p
		m++
	}
	for j := range sym.copies() {
		first := n.at(sym.apply(j, keep[0]))
		prev := first
		for i := 1; i < m; i++ {
			next := n.at(sym.apply(j, keep[i]))
			n.line(prev, next, &st)
			prev = next
		}
		if pen.closed {
			n.line(prev, first, &st)
		}
	}
}

func (n *lsNeon) drawEcho(echo *lsEcho, phi float32, clock uint8) {
	if echo.light <= 0 {
		return
	}
	young := echo.young()
	k0 := mvExp(echo.zoom)
	keep := float32(1)
	if echo.odd {
		keep = 1 - n.sparse*mvSmooth(lsThinAge, lsThinAge+0.15, echo.age)
	}
	if k0 < 1 {
		keep *= k0
	}
	bent := echo.twist != 0 || echo.petal != 0
	part := max(lsPart, lsPartCells/n.r)
	near := n.near()
	thick := n.core + 1
	if n.crowded {
		thick = n.core
	}
	farX := max(n.cx, float32(n.cols)-n.cx)
	farY := max(n.cy, float32(n.rows)-n.cy)
	reach := (mvSqrt(farX*farX+farY*farY) + 2) / n.r
	least := k0 * mvExp(-mvAbs(echo.petal)) / lsUnit
	var buf [lsBent][2]float32
	sym := newLSSym(1, false, phi)

	for li := range echo.count {
		ln := &echo.lines[li]
		if float32(ln.inner)*least > reach {
			continue
		}
		light := echo.light
		if echo.hot && !ln.lead {
			light *= lsEchoLight / lsHotLight
		}
		l := light * keep * float32(ln.level) / 255.0
		if l < lsFaint {
			continue
		}
		heat := float32(0)
		if young && ln.lead {
			heat = 1 - mvSmooth(lsHotDur-lsTaper, lsHotDur, echo.age)
		}
		if n.counting && heat <= 0 {
			continue
		}
		full := lsByteInk(ln.hue + (clock - echo.clock))
		ink := mvInkDimOf(full)
		density := (l - lsFaint) / (lsSolid - lsFaint)
		if l >= lsSolid {
			ink, density = full, 1
		}
		if heat >= 0.5 {
			ink = full
		}
		density = max(density, heat)
		edge, keepP := heat, float32(1)
		if n.hasSqueeze && heat > 0 {
			edge = heat * n.squeezeSide
			keepP = mvMix(1, n.squeezeKeep, heat)
		}
		width := 1
		if edge > 0 && !ln.wire {
			width = thick
		}

		pts := echo.pts[ln.start:ln.end]
		m := 0
		var last [2]float32
		cnt := len(pts)
		if ln.closed {
			cnt++
		}
		for i := range cnt {
			ip := pts[i%len(pts)]
			p := [2]float32{float32(ip[0]) / lsUnit, float32(ip[1]) / lsUnit}
			parts := 1
			if bent && i > 0 {
				dx, dy := p[0]-last[0], p[1]-last[1]
				parts = min(24, int(mvSqrt(dx*dx+dy*dy)/part)+1)
			}
			for k := 1; k <= parts; k++ {
				if m >= lsBent {
					break
				}
				x, y := p[0], p[1]
				if parts > 1 {
					t := float32(k) / float32(parts)
					x, y = mvMix(last[0], p[0], t), mvMix(last[1], p[1], t)
				}
				z := k0
				if echo.petal != 0 {
					z = k0 * mvExp(echo.petal*lsPetal(x, y, uint32(ln.order)))
				}
				x *= z
				y *= z
				if echo.twist != 0 {
					a := echo.twist * min(x*x+y*y, lsTwistEdge)
					c, s := mvCos(a), mvSin(a)
					x, y = c*x-s*y, s*x+c*y
				}
				if m > 0 && (i+1 < cnt || k < parts) {
					dx, dy := x-buf[m-1][0], y-buf[m-1][1]
					if dx*dx+dy*dy < near {
						continue
					}
				}
				buf[m] = [2]float32{x, y}
				m++
			}
			last = p
		}
		if m < 2 {
			continue
		}
		wantOrd := max(1, min(8, int(ln.order)))
		if sym.order != wantOrd || sym.mirror != ln.mirror {
			sym = newLSSym(uint32(ln.order), ln.mirror, phi)
		}
		for j := range sym.copies() {
			prev := n.at(sym.apply(j, buf[0]))
			for i := 1; i < m; i++ {
				next := n.at(sym.apply(j, buf[i]))
				n.thin(prev, next, ink, density, keepP, width, edge)
				prev = next
			}
		}
	}
}

type lightSynthEngine struct {
	bass, low, mid, high, treble, loud float32
	energy, swell, swellV              float32
	spin, phi, turn                    float32
	pa, pb, jitter                     float32
	waves                              [3]float32
	tint, clock                        float32
	echoIn                             float32
	pulse, sinceFlash                  float32
	flashes                            uint32
	flashed                            bool
	beats                              uint32
	sinceBeat, sinceBank               float32
	from, to                           lsBank
	blend                              float32
	slot                               int
	seed                               uint32
	banks                              [lsBanks]lsBank
	sparks                             [lsSparks]lsSpark
	due                                float32
	spawned                            uint32
	squares                            [lsSquares]lsSquare
	squareIn                           float32
	squared                            uint32

	echoes       [lsEchoes]lsEcho
	newest       int
	plain, stamp uint32

	ditherSteps [64]uint8
}

func newLightSynthEngine() musicVisEngine {
	const seed uint32 = 0x4c494748
	banks := lsBanksFor(seed)
	e := &lightSynthEngine{
		pa: 0, pb: 1, waves: [3]float32{0, 1, 2},
		sinceFlash: 60, from: banks[0], to: banks[0],
		blend: 1, seed: seed, banks: banks,
	}
	for i := range lsSquares {
		e.squares[i].age = -1
	}
	for i := range 64 {
		e.ditherSteps[i] = uint8(mvBayer(i%8, i/8) * 64)
	}
	return e
}

func (e *lightSynthEngine) resize(_, _ int) {}

func (e *lightSynthEngine) mixed() float32 { return mvSmooth(0, 1, e.blend) }

func (e *lightSynthEngine) weight(bit uint8) float32 {
	b := e.mixed()
	var sum float32
	if e.from.shapes&bit != 0 {
		sum += 1 - b
	}
	if e.to.shapes&bit != 0 {
		sum += b
	}
	return sum
}

func (e *lightSynthEngine) owner(bit uint8) lsBank {
	if e.to.shapes&bit != 0 && (e.mixed() >= 0.5 || e.from.shapes&bit == 0) {
		return e.to
	}
	return e.from
}

func (e *lightSynthEngine) polygonRadius() float32 {
	return mvMix(0.34, 0.2, e.energy) + 0.5*max(float32(0), e.swell)
}

func (e *lightSynthEngine) zoomOf(b *lsBank) float32 {
	return lsSign(b.zoom) * (mvAbs(b.zoom)*(0.6+0.4*e.energy) + max(float32(0), e.swell))
}

func (e *lightSynthEngine) spinOf(b *lsBank) float32 {
	return lsSign(b.turn) * (mvAbs(b.turn)*(0.25+0.75*e.energy) + 1.5*e.mid)
}

func (e *lightSynthEngine) fill() float32 {
	b := e.owner(lsShapeSpray)
	copies := b.order
	if b.mirror {
		copies *= 2
	}
	return min(float32(1), 8/float32(max(uint32(1), copies)))
}

func (e *lightSynthEngine) nextBank() {
	e.slot = (e.slot + 1) % lsBanks
	e.from = e.to
	e.to = e.banks[e.slot]
	e.blend, e.beats, e.sinceBank = 0, 0, 0
}

func (e *lightSynthEngine) spawnSpark() {
	n := e.spawned
	e.spawned++
	r := func(k uint32) float32 { return mvUnit(mvHash2(mvHash2(n, k), e.seed^0x5a5a0f0f)) }
	b := e.owner(lsShapeSpray)
	sp := lsSpark{
		r: 0.04 + 0.06*r(1), a: mvTau * r(2),
		v: (0.55 + 0.9*r(3)) * (0.7 + 0.6*e.loud), w: (r(4) - 0.5) * 1.6,
		life: 0.45 + 0.6*r(5), hue: b.hue + 2*mvFloor(r(6)*3) + e.tint,
		order: b.order, mirror: b.mirror,
	}
	slot := int(n) % lsSparks
	for i := range lsSparks {
		if e.sparks[i].life <= 0 {
			slot = i
			break
		}
	}
	e.sparks[slot] = sp
}

func (e *lightSynthEngine) spawnSquare() {
	if e.weight(lsShapeTunnel) < 0.2 || e.energy < 0.1 {
		return
	}
	b := e.owner(lsShapeTunnel)
	n := e.squared
	e.squared++
	sq := lsSquare{
		age: 0, turn: e.turn, spin: 0.9 * lsSign(b.turn),
		hue: b.hue + float32(n%7), order: b.order, mirror: b.mirror,
	}
	slot := -1
	oldest := 0
	for i := range lsSquares {
		if e.squares[i].age < 0 {
			slot = i
			break
		}
		if e.squares[i].age > e.squares[oldest].age {
			oldest = i
		}
	}
	if slot < 0 {
		slot = oldest
	}
	e.squares[slot] = sq
	e.squareIn = lsSquareGap
}

func (e *lightSynthEngine) bankStrokes(bank *lsBank, part float32, lead bool, sym *lsSym, cells float32, sink func([][2]float32, lsPen, *lsSym)) {
	if part < 0.01 {
		return
	}
	en := e.energy
	var pts [lsPoints][2]float32
	poly := 1 - en
	if bank.shapes&lsShapePolygon != 0 {
		poly = 1
	}
	if poly*part > 0.01 {
		inner := float32(1)
		if bank.star {
			inner = lsStar
		}
		n := lsPolygon(pts[:], bank.sides, inner, e.polygonRadius(), 0, 0, e.turn)
		sink(pts[:n], lsPen{hue: bank.hue + e.tint, level: part * poly * mvMix(0.38, 1, en), closed: true, echo: 1, pulse: true, glow: true, ld: lead}, sym)
	}
	level := part * en
	if level < 0.01 {
		return
	}
	if bank.shapes&lsShapeMoons != 0 {
		n := lsPolygon(pts[:], bank.sides, 1, 0.07+0.12*max(float32(0), e.swell), 0.66, 0, -2*e.turn)
		sink(pts[:n], lsPen{hue: bank.hue + 3 + e.tint, level: level, closed: true, echo: 0.6, pulse: true, glow: true, ld: lead}, sym)
	}
	if bank.shapes&lsShapeRibbon != 0 {
		denom := float32(bank.order)
		if bank.mirror {
			denom *= 2
		}
		half := 0.5 * mvTau / denom
		d := float32(0.46)
		ax := 0.2 + 0.16*e.low
		ay := d * mvClamp(mvSin(half)/max(float32(0.01), mvCos(half)), 0.2, 0.8) * (0.55 + 0.6*e.high)
		shiver := 0.04 * e.treble
		n := max(40, min(lsPoints-1, int(cells*1.4)))
		for i := range n {
			u := mvTau * float32(i) / float32(n)
			pts[i] = [2]float32{
				d + ax*mvSin(bank.fa*u+e.pa) + shiver*mvSin(17*u+e.jitter),
				ay*mvSin(bank.fb*u+e.pb) + shiver*mvCos(13*u-e.jitter),
			}
		}
		sink(pts[:n], lsPen{hue: bank.hue + 2 + e.tint, level: level, closed: true, echo: 0.7, pulse: true, glow: false, ld: lead}, sym)
	}
	if bank.shapes&lsShapeWave != 0 {
		denom := float32(bank.order)
		if bank.mirror {
			denom *= 2
		}
		wedge := mvTau / denom
		n := max(12, min(lsPoints-1, int(cells*wedge*0.9)))
		ord := float32(max(uint32(1), min(uint32(8), bank.order)))
		mids := mvFloor(18/ord + 0.5)
		fine := mvFloor(36/ord + 0.5)
		for ring := range 2 {
			r0, gain, lag := float32(0.5), float32(1.0), float32(0.0)
			if ring == 1 {
				r0, gain, lag = 0.84, 0.6, 1.3
			}
			a1, a2, a3 := gain*(0.04+0.2*e.bass), gain*0.14*e.mid, gain*0.07*e.treble
			for i := 0; i <= n; i++ {
				x := float32(i) / float32(n)
				th := x * wedge
				var wv float32
				if bank.mirror {
					h := mvTau * 0.5 * x
					wv = a1*mvCos(h+e.waves[0]+lag) + a2*mvCos(mids*h+e.waves[1]+lag) + a3*mvCos(fine*h+e.waves[2])
				} else {
					h := mvTau * x
					wv = a1*mvSin(h+e.waves[0]+lag) + a2*mvSin(mids*h+e.waves[1]+lag) + a3*mvSin(fine*h+e.waves[2])
				}
				r := r0 + wv
				pts[i] = [2]float32{r * mvCos(th), r * mvSin(th)}
			}
			echoW := float32(0.75)
			if ring == 1 {
				echoW = 0.45
			}
			sink(pts[:n+1], lsPen{hue: bank.hue + 4 + 2*float32(ring) + e.tint, level: level, closed: false, echo: echoW, pulse: ring == 0, glow: true, ld: lead}, sym)
		}
	}
}

func (e *lightSynthEngine) strokes(cells float32, sparks bool, sink func([][2]float32, lsPen, *lsSym)) {
	b := e.mixed()
	syms := [2]lsSym{
		newLSSym(e.from.order, e.from.mirror, e.phi),
		newLSSym(e.to.order, e.to.mirror, e.phi),
	}
	if b < 0.999 {
		e.bankStrokes(&e.from, 1-b, b < 0.5, &syms[0], cells, sink)
	}
	e.bankStrokes(&e.to, b, b >= 0.5, &syms[1], cells, sink)
	pickSym := func(order uint32, mirror bool) lsSym {
		o := max(1, min(8, int(order)))
		if syms[1].order == o && syms[1].mirror == mirror {
			return syms[1]
		}
		if syms[0].order == o && syms[0].mirror == mirror {
			return syms[0]
		}
		return newLSSym(order, mirror, e.phi)
	}
	if sparks {
		for i := range lsSparks {
			s := &e.sparks[i]
			if s.life <= 0 {
				continue
			}
			tail := max(float32(0), s.r-0.06-0.16*s.v)
			c, sn := mvCos(s.a), mvSin(s.a)
			pts := [2][2]float32{{tail * c, tail * sn}, {s.r * c, s.r * sn}}
			lvl := 0.35 + 0.65*(1-s.age/s.life)
			sym := pickSym(s.order, s.mirror)
			sink(pts[:], lsPen{hue: s.hue, level: lvl, ld: true}, &sym)
		}
	}
	inner := lsSquareSide * (1 - lsPinch*e.treble)
	leader := &e.from
	if b >= 0.5 {
		leader = &e.to
	}
	lead := leader.shapes&lsShapeTunnel != 0
	var sqPts [8][2]float32
	for i := range lsSquares {
		q := &e.squares[i]
		if q.age < 0 {
			continue
		}
		p := q.age / lsSquareLife
		size := 0.1 / (1 - 0.93*p)
		n := lsPolygon(sqPts[:], 4, inner, size, 0, 0, q.turn+q.spin*p)
		lvl := mvSmooth(0, 0.08, p) * (1 - mvSmooth(0.9, 1, p)) * (0.3 + 0.7*e.energy)
		sym := pickSym(q.order, q.mirror)
		sink(sqPts[:n], lsPen{hue: q.hue, level: lvl, closed: true, echo: 0.5, ld: lead}, &sym)
	}
}

func (e *lightSynthEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	dt := mvClamp(in.dt, 0, 0.1)

	// Advance motion
	lsFollow(&e.bass, lsMean(in, 0, 0.12), dt, 1.6)
	lsFollow(&e.low, lsMean(in, 0.12, 0.3), dt, 0.8)
	lsFollow(&e.mid, lsMean(in, 0.15, 0.5), dt, 0.9)
	lsFollow(&e.high, lsMean(in, 0.35, 0.6), dt, 0.9)
	lsFollow(&e.treble, lsMean(in, 0.55, 1.0), dt, 1.8)
	e.loud += (in.loudness - e.loud) * lsEase(3, dt)
	music := float32(0)
	if in.playing {
		music = mvSmooth(0.02, 0.2, in.loudness)
	}
	rate := float32(0.7)
	if music > e.energy {
		rate = 2.5
	}
	before := e.energy
	e.energy += (music - e.energy) * lsEase(rate, dt)

	e.sinceFlash = min(e.sinceFlash+dt, float32(60))
	e.sinceBeat = min(e.sinceBeat+dt, float32(60))
	e.sinceBank = min(e.sinceBank+dt, float32(60))
	e.pulse *= mvExp(-dt / 0.12)
	e.flashed = false
	if in.beat {
		if e.sinceFlash >= lsGap-1e-4 {
			e.pulse, e.sinceFlash, e.flashed = 1, 0, true
			e.flashes++
		}
		e.sinceBeat = 0
		e.beats++
		burst := int(6 * e.weight(lsShapeSpray) * e.fill() * e.energy)
		for range burst {
			e.spawnSpark()
		}
		e.spawnSquare()
	}
	e.blend = min(float32(1), e.blend+dt/lsBlendDur)
	if e.blend >= 1 {
		counted := in.beat && e.beats >= e.to.beats
		idle := e.sinceBeat > lsBeatGap && e.sinceBank > lsBeatGap && e.energy > 0.3
		if counted || idle {
			e.nextBank()
		}
	}

	b := e.mixed()
	e.spin = mvMix(e.spinOf(&e.from), e.spinOf(&e.to), b)
	e.phi = lsWrap(e.phi+e.spin*dt, mvTau)
	against := func(bk *lsBank) float32 {
		if bk.turn < 0 {
			return 1
		}
		return -1
	}
	dir := mvMix(against(&e.from), against(&e.to), b)
	e.turn = lsWrap(e.turn+dt*dir*(0.35+1.4*e.mid), mvTau)
	e.pa = lsWrap(e.pa+dt*(0.5+1.5*e.mid), mvTau)
	e.pb = lsWrap(e.pb+dt*(0.35+1.1*e.mid), mvTau)
	e.jitter = lsWrap(e.jitter+dt*19, mvTau)
	e.waves[0] = lsWrap(e.waves[0]+dt*(0.6+0.8*e.bass), mvTau)
	e.waves[1] = lsWrap(e.waves[1]-dt*(1.1+1.6*e.mid), mvTau)
	e.waves[2] = lsWrap(e.waves[2]+dt*(2.3+3.0*e.treble), mvTau)
	e.tint = lsWrap(e.tint+dt*0.12, 7)
	way := float32(1)
	if e.seed&1 != 0 {
		way = -1
	}
	huesRate := mvMix(lsQuietHues, lsLoudHues, 0.5*(before+e.energy))
	e.clock = lsWrap(e.clock+way*dt*huesRate*lsHueStep, lsTurnSteps)

	spray := e.weight(lsShapeSpray) * e.fill()
	if in.playing {
		e.due += spray * (45*e.treble*e.treble + 3*e.treble) * dt
	}
	for e.due >= 1 {
		e.due--
		e.spawnSpark()
	}
	for left := dt; left > 1e-6; {
		h := min(left, float32(1.0/120.0))
		left -= h
		e.swellV += (lsStiff*(e.bass-e.swell) - lsDamp*e.swellV) * h
		e.swell += e.swellV * h
		for i := range lsSparks {
			s := &e.sparks[i]
			if s.life > 0 {
				s.age += h
				s.r += s.v * h
				s.a += s.w * h
				if s.age >= s.life || s.r > 1.7 {
					s.life = 0
				}
			}
		}
	}
	for i := range lsSquares {
		if e.squares[i].age >= 0 {
			e.squares[i].age += dt
			if e.squares[i].age >= lsSquareLife {
				e.squares[i].age = -1
			}
		}
	}
	e.squareIn -= dt
	if e.squareIn <= 0 {
		e.squareIn = lsSquareGap
		e.spawnSquare()
	}

	// Age and stamp echoes
	zoom := mvMix(e.zoomOf(&e.from), e.zoomOf(&e.to), b)
	twist := mvMix(e.from.twist, e.to.twist, b) * (0.3 + 0.7*e.energy)
	petal := mvMix(e.from.petal*mvAbs(e.zoomOf(&e.from)), e.to.petal*mvAbs(e.zoomOf(&e.to)), b)
	decay := mvMix(1.0, 2.2, e.energy) + max(float32(0), e.swell)
	fly := lsFly * mvSmooth(0.15, 0.6, e.loud) * e.energy
	drift := lsDrift{dt: dt, zoom: zoom * dt, twist: twist * dt, petal: petal * dt, fade: decay * dt, fly: fly}
	for i := range lsEchoes {
		ec := &e.echoes[i]
		if ec.light > 0 {
			push := float32(1)
			if drift.zoom > 0 {
				push = 1 + drift.fly*(ec.age+0.5*drift.dt)
			}
			ec.age = min(ec.age+drift.dt, float32(60))
			ec.zoom = mvClamp(ec.zoom+drift.zoom*push, -12, 12)
			ec.twist += drift.twist
			ec.petal += drift.petal
			out := mvSmooth(lsKeepScale, 1.5*lsKeepScale, mvExp(ec.zoom))
			ec.light *= mvExp(-drift.fade * mvMix(1, lsKeep, out))
			if ec.light < 0.01 {
				ec.light = 0
			}
		}
	}
	e.echoIn -= dt
	due := e.echoIn <= 0
	if due || e.flashed {
		if due {
			gap := mvMix(lsQuietEcho, lsEchoStep, e.energy)
			if e.echoIn > -gap {
				e.echoIn += gap
			} else {
				e.echoIn = gap
			}
		}
		e.newest = (e.newest + 1) % lsEchoes
		odd := !e.flashed && e.plain%2 == 1
		if !e.flashed {
			e.plain++
		}
		quiet := 1 - e.energy
		shift := uint8(uint32(float32(e.stamp%7) * lsHueStep * mvClamp(quiet, 0, 1)))
		e.stamp++
		ec := &e.echoes[e.newest]
		light := lsEchoLight * mvMix(1, lsQuietGain, mvClamp(quiet, 0, 1))
		if e.flashed {
			light = lsHotLight
		}
		*ec = lsEcho{light: light, hot: e.flashed, odd: odd, clock: uint8(e.clock) - shift}
		e.strokes(lsEchoCells, false, func(pts [][2]float32, pen lsPen, sym *lsSym) {
			ec.push(pts, pen, sym)
		})
	}

	// Render into canvas
	w, h := float32(cols), float32(rows)
	r := max(float32(0.5), min(w, h)*0.46)
	cells := canvas.cells
	shade := in.light
	if shade {
		for i := range cells {
			cells[i] = lsCode(cells[i]) << 4
		}
	} else {
		clear(cells)
	}
	core := max(1, int(r/66+0.4))
	crowded := r < lsSmallRad || w*h < lsRoomy*r
	neon := lsNeon{
		cells: cells, cols: cols, rows: rows,
		cx: w * 0.5, cy: h * 0.5, r: r,
		core: core, pulse: e.pulse,
		sparse:  mvSmooth(0.3, 0.7, e.loud) * e.energy,
		glowing: true, crowded: crowded,
	}
	clock := uint8(e.clock)
	hasYoung := false
	for i := range lsEchoes {
		if e.echoes[i].young() {
			hasYoung = true
			break
		}
	}
	if hasYoung {
		neon.counting = true
		for k := 1; k <= lsEchoes; k++ {
			ec := &e.echoes[(e.newest+k)%lsEchoes]
			if ec.young() {
				neon.drawEcho(ec, e.phi, clock)
			}
		}
		neon.counting = false
		for i := range cells {
			cells[i] &= 0xf0
		}
		budget := lsHotShare * w * h
		mid, side := float32(neon.markedMid), float32(neon.markedSide)
		if mid+side > budget {
			neon.hasSqueeze = true
			if mid > budget {
				neon.squeezeSide, neon.squeezeKeep = 0, budget/mid
			} else {
				neon.squeezeSide, neon.squeezeKeep = (budget-mid)/side, 1
			}
		}
	}
	for k := 1; k <= lsEchoes; k++ {
		ec := &e.echoes[(e.newest+k)%lsEchoes]
		if !ec.young() {
			neon.drawEcho(ec, e.phi, clock)
		}
	}
	for k := 1; k <= lsEchoes; k++ {
		ec := &e.echoes[(e.newest+k)%lsEchoes]
		if ec.young() {
			neon.drawEcho(ec, e.phi, clock)
		}
	}
	e.strokes(r, true, func(pts [][2]float32, pen lsPen, sym *lsSym) {
		neon.stroke(pts, pen, sym)
	})
	neon.glowing = false
	e.strokes(r, true, func(pts [][2]float32, pen lsPen, sym *lsSym) {
		neon.stroke(pts, pen, sym)
	})

	// Settle ink codes into final inks (with light-theme shade budget)
	if !shade {
		for i := range cells {
			cells[i] = lsInks[cells[i]&15]
		}
		return
	}
	budget := int(lsShadeShare * w * h)
	var counts [4][64]int
	total := 0
	for row := range rows {
		tile := e.ditherSteps[(row&7)*8 : (row&7)*8+8]
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			old, nw := line[col]>>4, line[col]&15
			if nw != old && lsCodeRank(nw) >= lsCodeRank(old) {
				wt := 0
				if lsCodeRank(nw) > lsCodeRank(old) {
					wt = int(lsCodeRank(nw))
				}
				counts[wt][tile[col&7]]++
				total++
			}
		}
	}
	if total <= budget {
		for i := range cells {
			cells[i] = lsInks[cells[i]&15]
		}
		return
	}
	least, first := 0, uint8(0)
	left := budget
	found := false
	for wt := 3; wt >= 0 && !found; wt-- {
		for st := range 64 {
			if counts[wt][st] > left {
				least, first, found = wt, uint8(st), true
				break
			}
			left -= counts[wt][st]
		}
	}
	for row := range rows {
		tile := e.ditherSteps[(row&7)*8 : (row&7)*8+8]
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			old, nw := line[col]>>4, line[col]&15
			wait := false
			if nw != old && lsCodeRank(nw) >= lsCodeRank(old) {
				wt := 0
				if lsCodeRank(nw) > lsCodeRank(old) {
					wt = int(lsCodeRank(nw))
				}
				wait = wt < least || (wt == least && tile[col&7] >= first)
			}
			if wait {
				if lsCodeRank(old) == 2 && lsCodeRank(nw) == 2 {
					line[col] = lsInks[nw-7]
				} else {
					line[col] = lsInks[old]
				}
			} else {
				line[col] = lsInks[nw]
			}
		}
	}
}

func newLightSynthDriver() visModeDriver {
	return newMusicVisDriver(newLightSynthEngine)()
}
