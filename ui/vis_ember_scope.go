package ui

import "math"

// EmberScope implements the Cthugha-style burning oscilloscope visualizer
// ported from Music: 1–2 traces burn into a heat grid deformed by 6 warp modes
// (swirl, tunnel, waves, ripple, smear, bubbles), 5 trace shapes (line, ring,
// spiral, ridge, knot), 5 rotating color-band palettes, and rising sparks.

const (
	esBufCols   = 160
	esBufRows   = 100
	esBufSize   = esBufCols * esBufRows
	esStepHz    = float32(120.0)
	esMaxSteps  = 6
	esModeBeats = uint32(16)
	esPalBeats  = uint32(24)
	esBeatGap   = float32(0.25)
	esQuietGap  = float32(3.0)
	esIdleBeat  = float32(0.8)
	esBlend     = float32(2.0)
	esDissolve  = float32(2.0)
	esGap       = float32(1.0 / 3.0)
	esEcho      = float32(0.4)
	esSparks    = 128
	esPoints    = 360
	esFewPoints = 64
	esAnchors   = 46
	esWaves     = 6
	esBuzzHz    = float32(20.0)
	esBuzzKeys  = uint32(1024)
	esSpec      = 16
	esCold      = float32(0.05)
	esFaint     = float32(0.13)
	esCore      = float32(0.97)
	esBands     = float32(6.0)
	esRest      = float32(0.3)
	esGlowSpeed = float32(0.5)
	esHotSpeed  = float32(2.0)
	esSpread    = float32(0.18)
	esTeeth     = float32(4.0)
	esLimit     = float32(0.22)
	esSweep     = float32(0.1)
	esFlareWrap = 64
	esModes     = 6
	esShapes    = 5
	esPalettes  = 5
	esFewKnots  = 3
	esSmallKnot = float32(60.0)
)

var (
	esFreq       = [esWaves]float32{1, 2, 3, 5, 8, 13}
	esLow        = [esWaves]float32{1.0, 0.7, 0.5, 0.36, 0.26, 0.2}
	esHigh       = [esWaves]float32{0.15, 0.2, 0.26, 0.34, 0.42, 0.5}
	esSpeed      = [esWaves]float32{0.11, -0.17, 0.23, -0.31, 0.43, -0.59}
	esEdges      = [esWaves + 1]float32{0.0, 0.08, 0.18, 0.32, 0.5, 0.72, 1.0}
	esSharp      = [2]float32{21, 34}
	esSharpSpeed = [2]float32{0.9, -1.3}
	esRise       = [esModes]float32{0.35, 0.2, 1.0, 0.5, 0.8, 0.75}
	esLife       = [esModes]float32{2.2, 1.3, 1.0, 1.6, 1.2, 1.4}
	esDual       = [esShapes]float32{1, 1, 1, 1, 0}
	esFlat       = [esShapes]float32{1, 0, 0, 1, 0}
	esKnots      = [6][2]float32{{1, 2}, {2, 3}, {3, 2}, {3, 4}, {1, 3}, {5, 4}}
)

type esPalette struct {
	ramp [8]uint8
	top  uint8
	ring [8]uint8
	len  uint8
}

var (
	esBounce = [8]uint8{0, 1, 2, 3, 2, 1, 0, 0}
	esHues   = [8]uint8{1, 2, 3, 4, 5, 6, 0, 0}

	esDarkPalettes = [esPalettes]esPalette{
		{ramp: [8]uint8{mvInkRedDim, mvInkRed, mvInkOrange, mvInkYellow, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkBlueDim, mvInkCyanDim, mvInkBlue, mvInkCyan, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkGreenDim, mvInkYellowDim, mvInkGreen, mvInkYellow, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkDim, mvInkMid, mvInkLit, mvInkHover, mvInkCrest}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkMagentaDim, mvInkMagenta, mvInkRed, mvInkOrange, mvInkYellow, mvInkGreen, mvInkCyan, mvInkFG}, top: 7, ring: esHues, len: 6},
	}

	esLightPalettes = [esPalettes]esPalette{
		{ramp: [8]uint8{mvInkYellowDim, mvInkYellow, mvInkOrange, mvInkRed, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkCyanDim, mvInkBlueDim, mvInkCyan, mvInkBlue, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkYellowDim, mvInkGreenDim, mvInkYellow, mvInkGreen, mvInkFG}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkDim, mvInkMid, mvInkLit, mvInkHover, mvInkCrest}, top: 4, ring: esBounce, len: 6},
		{ramp: [8]uint8{mvInkYellowDim, mvInkYellow, mvInkGreen, mvInkCyan, mvInkBlue, mvInkMagenta, mvInkRed, mvInkFG}, top: 7, ring: esHues, len: 6},
	}
)

func esPaletteOf(index uint8, light bool) *esPalette {
	if light {
		return &esLightPalettes[int(index)%esPalettes]
	}
	return &esDarkPalettes[int(index)%esPalettes]
}

func esInkOf(h float32, pal *esPalette, turn, glow float32, col, row int) uint8 {
	if h < esCold {
		return mvInkGround
	}
	if h < esFaint {
		if mvLit((h-esCold)/(esFaint-esCold), col, row) {
			return pal.ramp[0]
		}
		return mvInkGround
	}
	top := int(pal.top)
	if h >= esCore {
		return pal.ramp[top]
	}
	glowCap := esRest + glow*float32(top)
	softCap := int(glowCap)
	if mvLit(mvFract(glowCap), col, row) {
		softCap++
	}
	heatCap := int((h-esFaint)/(esCore-esFaint)*float32(top)*3 + 0.75)
	ln := max(1, int(pal.len))
	at := int(mvFloor(h*esBands+turn*float32(ln))) % ln
	if at < 0 {
		at += ln
	}
	step := min(int(pal.ring[at]), min(heatCap, min(softCap, top)))
	return pal.ramp[step]
}

func esPickOrder(n int, seed, salt, slot uint32) uint8 {
	var list [8]uint8
	for i := range n {
		list[i] = uint8(i)
	}
	for i := n - 1; i >= 1; i-- {
		j := int(mvHash2(seed^salt, uint32(i)) % uint32(i+1))
		list[i], list[j] = list[j], list[i]
	}
	return list[int(slot)%n]
}

func esModeAt(seed, slot uint32) uint8    { return esPickOrder(esModes, seed, 0x6d6f6465, slot) }
func esShapeAt(seed, slot uint32) uint8   { return esPickOrder(esShapes, seed, 0x73686170, slot) }
func esPaletteAt(seed, slot uint32) uint8 { return esPickOrder(esPalettes, seed, 0x70616c65, slot) }

func esMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 8 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/8.0)
	}
	return sum / 8.0
}

func esFollow(val *float32, target, dt, rise, fall float32) {
	if target > *val {
		*val += (target - *val) * mvClamp(dt*rise, 0, 1)
	} else {
		*val = max(*val-fall*dt, target)
	}
}

func esLoopNoise(x float32, seed uint32) float32 {
	cell := mvFloor(x)
	t := x - cell
	a := int(cell) % esFlareWrap
	if a < 0 {
		a += esFlareWrap
	}
	b := (a + 1) % esFlareWrap
	return mvMix(mvUnit(mvHash2(uint32(a), seed)), mvUnit(mvHash2(uint32(b), seed)), t*t*(3-2*t))
}

func esWrap(clock, step, period float32) float32 {
	next := clock + step
	return next - mvFloor(next/period)*period
}

func esSoft(d, room float32) float32 {
	knee := 0.7 * room
	if d <= knee {
		return d
	}
	x := (d - knee) / (0.3 * room)
	return knee + 0.3*room*x/(1+x)
}

type esBlendState struct {
	from, to         uint8
	fromSeed, toSeed uint32
	t                float32
	slot             uint32
	due              bool
}

func newESBlend(preset uint8, seed uint32) esBlendState {
	return esBlendState{from: preset, to: preset, fromSeed: seed, toSeed: seed, t: 1}
}

func (b *esBlendState) advance(dt, dur float32, seed uint32, pick func(uint32, uint32) uint8) {
	if b.t < 1 {
		b.t = min(float32(1), b.t+dt/dur)
	}
	if b.due && b.t >= 1 {
		b.due = false
		b.from, b.fromSeed = b.to, b.toSeed
		b.to, b.toSeed = pick(seed, b.slot), seed
		b.t = 0
	}
}

func (b *esBlendState) weight() float32 { return mvSmooth(0, 1, b.t) }

type esSpark struct {
	x, y, vx, vy, heat float32
}

type esGeo struct {
	cx, cy, aw, ah, r, line, amp, jag, room, scale float32
}

type esWarp struct {
	mode                     uint8
	dir, k, scale            float32
	cx, cy, invR2            float32
	phase, cell, invCell, lt float32
	rows                     [esBufRows]float32
	cols                     [esBufCols]float32
}

func (w *esWarp) offset(x, y int) (float32, float32) {
	px, py := float32(x), float32(y)
	dx, dy := px-w.cx, py-w.cy
	switch w.mode {
	case 0: // Swirl
		d2 := (dx*dx + dy*dy) * w.invR2
		a := w.dir * 0.1 * w.k / (1 + 2*d2)
		return a*dy - 0.01*dx, -a*dx - 0.01*dy
	case 1: // Tunnel
		return -0.03 * w.k * dx, -0.03 * w.k * dy
	case 2: // Waves
		return 1.6 * w.scale * w.rows[y], 0.7 * w.scale * w.cols[x]
	case 3: // Ripple
		d := max(float32(1), mvSqrt(dx*dx+dy*dy))
		s := 1.5 * w.scale * mvSin(d*0.42*w.k/w.scale-w.phase) / d
		return dx * s, dy * s
	case 4: // Smear
		return w.dir * w.scale * (1 + 0.6*w.rows[y]), 0.25 * w.scale * w.cols[x]
	default: // Bubbles
		by := py*w.invCell + w.lt
		row := mvFloor(by)
		shift := float32(0)
		if int32(row)&1 == 1 {
			shift = 0.5
		}
		lx := mvFract(px*w.invCell+shift) - 0.5
		ly := by - row - 0.5
		q := (lx*lx + ly*ly) * 4
		if q >= 1 {
			return 0, 0
		}
		s := (1 - q) * 0.35 * w.cell
		return -lx * s, -ly * s
	}
}

type esFlow struct {
	to       esWarp
	from     esWarp
	hasFrom  bool
	t        float32
	strength float32
	rise     float32
	cool     float32
}

func (f *esFlow) offset(x, y int) (float32, float32) {
	ax, ay := f.to.offset(x, y)
	if f.hasFrom {
		bx, by := f.from.offset(x, y)
		ax, ay = mvMix(bx, ax, f.t), mvMix(by, ay, f.t)
	}
	return ax * f.strength, ay*f.strength + f.rise
}

func esSampleHeat(src []float32, w, h int, qx, qy, blur float32) float32 {
	qx = mvClamp(qx, -4, float32(w)+4)
	qy = mvClamp(qy, -4, float32(h)+4)
	fx, fy := mvFloor(qx), mvFloor(qy)
	tx, ty := qx-fx, qy-fy
	ix, iy := int(fx), int(fy)
	if ix >= 1 && iy >= 0 && ix+2 < w && iy+2 < h {
		at := iy*w + ix
		a := src[at-1 : at+3]
		b := src[at+w-1 : at+w+3]
		c := src[at+2*w : at+2*w+2]
		v0 := mvMix(a[0], b[0], ty)
		v1 := mvMix(a[1], b[1], ty)
		v2 := mvMix(a[2], b[2], ty)
		v3 := mvMix(a[3], b[3], ty)
		mid := mvMix(v1, v2, tx)
		low := mvMix(mvMix(b[1], c[0], ty), mvMix(b[2], c[1], ty), tx)
		return mid + (mvMix(v0, v1, tx)+mvMix(v2, v3, tx)+low-3*mid)*blur
	}
	get := func(x, y int) float32 {
		if x >= 0 && y >= 0 && x < w && y < h {
			return src[y*w+x]
		}
		return 0
	}
	at := func(x, y int) float32 {
		return mvMix(mvMix(get(x, y), get(x+1, y), tx), mvMix(get(x, y+1), get(x+1, y+1), tx), ty)
	}
	mid := at(ix, iy)
	return mid + (at(ix-1, iy)+at(ix+1, iy)+at(ix, iy+1)-3*mid)*blur
}

type emberScopeEngine struct {
	heat  [2][esBufSize]float32
	front int
	cols  int
	rows  int
	side  int
	bw    int
	bh    int
	fresh bool // resized since the last draw

	sparks  [esSparks]esSpark
	anchors [esAnchors][2]float32

	bass, mid, treble, loud, tall, hot float32
	groups                             [esWaves]float32
	spec                               [esSpec]float32
	kick, kickV, power                 float32
	sinceBurst                         float32
	bursts                             uint32
	push                               float32
	phase                              [esWaves]float32
	sharp                              [2]float32
	buzz, spin, flowClk, lift          float32
	drift, flare, turn, glow, burning  float32
	tick                               uint32
	sparkDue                           float32
	spawned                            uint32
	beats                              uint32
	sinceBeat, sinceCount, idle        float32
	mode, shape, palette               esBlendState
	seed                               uint32

	inks [esBufSize]uint8
}

func newEmberScopeEngine() musicVisEngine {
	const seed uint32 = 0x454d4252
	e := &emberScopeEngine{
		side:       1,
		sinceBurst: esGap,
		sinceCount: esBeatGap,
		seed:       seed,
		mode:       newESBlend(esModeAt(seed, 0), seed),
		shape:      newESBlend(esShapeAt(seed, 0), seed),
		palette:    newESBlend(esPaletteAt(seed, 0), seed),
	}
	for k := range esWaves {
		e.phase[k] = mvUnit(mvHash2(seed, uint32(k)))
	}
	return e
}

func (e *emberScopeEngine) resize(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	e.cols, e.rows = cols, rows
	side := max(1, max((cols+esBufCols-1)/esBufCols, (rows+esBufRows-1)/esBufRows))
	if cols >= 200 && rows >= 100 && side < 2 {
		side = 2
	}
	e.side = side
	e.bw = min(esBufCols, (cols+side-1)/side)
	e.bh = min(esBufRows, (rows+side-1)/side)
	clear(e.heat[e.front][:e.bw*e.bh])
	clear(e.sparks[:])
	e.restAnchors()
	e.fresh = true
}

func (e *emberScopeEngine) geo() esGeo {
	s := float32(max(1, e.side))
	aw, ah := float32(e.cols)/s, float32(e.rows)/s
	cx, cy := aw*0.5, ah*0.5
	amp := ah * (0.03 + 0.2*e.bass + 0.04*e.loud) * (1 + 0.9*e.kick)
	return esGeo{
		cx: cx, cy: cy, aw: aw, ah: ah,
		r:     min(aw*0.5, ah*0.5),
		line:  cy,
		amp:   amp,
		jag:   ah * 0.05,
		room:  max(float32(1), ah-cy-1),
		scale: mvClamp(ah/75.0, 0.2, 2.0),
	}
}

func (e *emberScopeEngine) restAnchors() {
	g := e.geo()
	for i := range esAnchors {
		e.anchors[i] = [2]float32{g.cx + (float32(i)/float32(esAnchors-1)-0.5)*g.aw, g.line}
	}
}

func (e *emberScopeEngine) countBeat() {
	e.sinceCount = 0
	e.beats++
	if e.beats%esModeBeats == 0 {
		e.mode.slot++
		e.mode.due = true
	}
	if e.beats%esModeBeats == esModeBeats/2 {
		e.shape.slot++
		e.shape.due = true
	}
	if e.beats%esPalBeats == esPalBeats/2 {
		e.palette.slot++
		e.palette.due = true
	}
}

func (e *emberScopeEngine) fire() {
	power := 0.5 + 0.5*mvClamp(e.loud*1.3, 0, 1)
	e.sinceBurst = 0
	e.bursts++
	e.kickV += 9 * power
	e.power = power
	e.push = max(e.push, power)
	n := int(10 + 22*power)
	for range n {
		e.spawn(power)
	}
}

func (e *emberScopeEngine) spawn(power float32) {
	n := e.spawned
	e.spawned++
	r := func(k uint32) float32 { return mvUnit(mvHash2(mvHash2(n, k), e.seed)) }
	a := e.anchors[int(r(1)*float32(esAnchors))%esAnchors]
	slot := 0
	coolest := float32(math.MaxFloat32)
	for i, s := range e.sparks {
		if s.heat <= 0 {
			slot = i
			break
		}
		if s.heat < coolest {
			slot, coolest = i, s.heat
		}
	}
	speed := max(float32(0.3), e.geo().scale)
	e.sparks[slot] = esSpark{
		x:    a[0] + (r(2)-0.5)*2,
		y:    a[1],
		vx:   (r(3) - 0.5) * 1.1 * speed,
		vy:   -(0.5 + 1.1*r(4)) * (0.7 + 0.6*power) * speed,
		heat: 1.1,
	}
}

func (e *emberScopeEngine) moveSparks(scale, k float32) {
	w, h := float32(e.bw), float32(e.bh)
	for i := range esSparks {
		s := e.sparks[i]
		if s.heat <= 0 {
			continue
		}
		s.x += s.vx * k
		s.y += s.vy * k
		s.vy += 0.008 * scale * k
		s.vx *= 1 - 0.015*k
		s.heat -= 0.016 * k
		if s.heat < 0.25 || s.x < 0 || s.y < 0 || s.x >= w || s.y >= h {
			s.heat = 0
		} else {
			e.stamp(int(s.x), int(s.y), min(s.heat, float32(1)))
		}
		e.sparks[i] = s
	}
}

func (e *emberScopeEngine) stamp(x, y int, heat float32) {
	if x >= 0 && y >= 0 && x < e.bw && y < e.bh {
		idx := y*e.bw + x
		if heat > e.heat[e.front][idx] {
			e.heat[e.front][idx] = heat
		}
	}
}

func (e *emberScopeEngine) segment(ax, ay, bx, by, heat float32) {
	n := min(64, int(max(mvAbs(bx-ax), mvAbs(by-ay)))+1)
	for j := 1; j <= n; j++ {
		t := float32(j) / float32(n)
		e.stamp(int(mvFloor(mvMix(ax, bx, t))), int(mvFloor(mvMix(ay, by, t))), heat)
	}
}

func (e *emberScopeEngine) spectrum(x float32) float32 {
	at := mvClamp(x, 0, 1) * float32(esSpec-1)
	i := min(int(at), esSpec-2)
	return mvMix(e.spec[i], e.spec[i+1], at-float32(i))
}

func (e *emberScopeEngine) wave(u float32, i int, second bool) (float32, float32) {
	weights := &esLow
	if second {
		weights = &esHigh
	}
	v := 0.3 * mvSin(mvTau*(2*u+e.drift))
	total := float32(0.3)
	for k := range esWaves {
		a := e.groups[k] * weights[k]
		if a > 0.002 {
			p := e.phase[k]
			if second {
				p = 0.37*float32(k) - p
			}
			v += a * mvSin(mvTau*(esFreq[k]*u+p))
			total += a
		}
	}
	v /= max(float32(1), total)
	var jag float32
	for k := range 2 {
		a := e.groups[esWaves-2+k] * 0.6
		if a > 0.002 {
			p := e.sharp[k]
			if second {
				p = 0.5 - p
			}
			jag += a * mvSin(mvTau*(esSharp[k]*u+p))
		}
	}
	buzz := e.treble * 0.5
	if second {
		buzz = e.treble * 0.6
	}
	if buzz > 0.002 {
		key := uint32(i)
		if second {
			key += 4096
		}
		k := uint32(e.buzz)
		f := e.buzz - float32(k)
		next := (k + 1) % esBuzzKeys
		jag += buzz * 2 * (mvMix(mvUnit(mvHash2(key, k)), mvUnit(mvHash2(key, next)), f) - 0.5)
	}
	return v, jag
}

func (e *emberScopeEngine) point(g *esGeo, shape uint8, seed uint32, u, w0, w1 float32, second bool) (float32, float32) {
	swing, jag := w0*g.amp, w1*g.jag
	switch shape {
	case 0: // Line
		return g.cx + (u-0.5)*g.aw*1.02, g.line + esSoft(swing+jag, g.room)
	case 1: // Ring
		a := mvTau * (u + e.spin)
		radScale := float32(0.6)
		if second {
			radScale = 0.34
		}
		rad := g.r*radScale*(1+0.45*e.kick) + swing*0.35 + jag*0.7
		return g.cx + mvCos(a)*rad, g.cy + mvSin(a)*rad
	case 2: // Spiral
		turns := float32(2 + ((seed >> 3) & 1))
		half := float32(0)
		if second {
			half = 0.5
		}
		a := mvTau * (u*turns + e.spin + half)
		rad := g.r*(0.06+0.74*u)*(1+0.4*e.kick) + swing*0.2*(0.3+u) + jag*0.6
		return g.cx + mvCos(a)*rad, g.cy + mvSin(a)*rad
	case 3: // Ridge
		level := e.spectrum(mvAbs(u*2 - 1))
		up := level * g.line * 0.8 * (1 + 0.25*e.kick)
		var y float32
		if second {
			y = g.line + esSoft(up*0.35+jag*0.5, g.room)
		} else {
			y = g.line - up + esSoft(swing*0.25+jag*0.6, g.room)
		}
		return g.cx + (u-0.5)*g.aw*1.02, y
	default: // Knot
		few := len(esKnots)
		if g.ah < esSmallKnot {
			few = esFewKnots
		}
		ab := esKnots[int(seed>>5)%few]
		rx, ry := min(g.aw*0.34, g.r*1.3), g.r*0.6
		grow := 1 + 0.15*e.kick
		x := g.cx + rx*grow*mvSin(mvTau*(ab[0]*u+e.spin))
		y := g.cy + ry*grow*mvSin(mvTau*ab[1]*u) + swing*0.3 + jag*0.6
		return x, y
	}
}

func (e *emberScopeEngine) points() int {
	return max(esFewPoints, min(esPoints, (e.bw+e.bh)*2))
}

func (e *emberScopeEngine) tracePoint(g *esGeo, i, n int, second bool) (float32, float32) {
	u := float32(i) / float32(n)
	w0, w1 := e.wave(u, i, second)
	tx, ty := e.point(g, e.shape.to, e.shape.toSeed, u, w0, w1, second)
	t := e.shape.weight()
	if t >= 1 {
		return tx, ty
	}
	fx, fy := e.point(g, e.shape.from, e.shape.fromSeed, u, w0, w1, second)
	return mvMix(fx, tx, t), mvMix(fy, ty, t)
}

func (e *emberScopeEngine) trace(g *esGeo, second bool) {
	weight := float32(1)
	if second {
		weight = mvMix(esDual[e.shape.from], esDual[e.shape.to], e.shape.weight())
	}
	if weight < 0.05 {
		return
	}
	top := 0.36 + 0.64*e.hot
	heat, phase := top*(1+esSpread), float32(0)
	if second {
		heat, phase = 0.92*weight*top, 0.5
	}
	n := e.points()
	var lx, ly float32
	for i := 0; i <= n; i++ {
		px, py := e.tracePoint(g, i, n, second)
		if i > 0 {
			tooth := mvAbs(2*mvFract(float32(i)/float32(n)*esTeeth+phase) - 1)
			h := min(float32(1), heat-esSpread*tooth)
			e.segment(lx, ly, px, py, h)
		}
		if !second {
			e.anchors[i*(esAnchors-1)/n] = [2]float32{px, py}
		}
		lx, ly = px, py
	}
}

func (e *emberScopeEngine) warp(mode uint8, seed uint32, g *esGeo) esWarp {
	dir := float32(-1)
	if mvHash2(seed, 0xd1)&1 == 0 {
		dir = 1
	}
	k := 0.75 + 0.5*mvUnit(mvHash2(seed, 0xd2))
	cell := max(float32(3), g.r*0.45*k)
	w := esWarp{
		mode: mode, dir: dir, k: k, scale: g.scale,
		cx: g.cx, cy: g.cy, invR2: 1 / max(float32(1), g.r*g.r),
		phase: 2 * e.flowClk, cell: cell, invCell: 1 / cell, lt: e.lift,
	}
	var rowK, colK float32
	switch mode {
	case 2:
		rowK, colK = 0.2*k/g.scale, 0.12/k/g.scale
	case 4:
		rowK, colK = 0.09*k/g.scale, 0.07/g.scale
	default:
		return w
	}
	for y := range e.bh {
		w.rows[y] = mvSin(float32(y)*rowK + e.flowClk)
	}
	for x := range e.bw {
		w.cols[x] = mvSin(float32(x)*colK - e.flowClk)
	}
	return w
}

func (e *emberScopeEngine) flowOf(g *esGeo) esFlow {
	t := e.mode.weight()
	fl := esFlow{
		to:       e.warp(e.mode.to, e.mode.toSeed, g),
		t:        t,
		strength: 0.25 + 0.9*e.mid,
	}
	if t < 1 {
		fl.from = e.warp(e.mode.from, e.mode.fromSeed, g)
		fl.hasFrom = true
	}
	base := 0.26 + 0.24*e.loud + 0.12*e.tall
	fl.rise = base * mvMix(esRise[e.mode.from], esRise[e.mode.to], t) * g.scale
	height := max(float32(1.5), g.ah*(0.1+0.65*e.tall))
	life := mvMix(esLife[e.mode.from], esLife[e.mode.to], t)
	fl.cool = (base + 0.25) * g.scale / (height * life)
	return fl
}

func (e *emberScopeEngine) burn(h float32) {
	pace := 0.4 + 1.4*e.loud
	for k := range esWaves {
		e.phase[k] = esWrap(e.phase[k], h*esSpeed[k]*pace, 1)
	}
	for k := range 2 {
		e.sharp[k] = esWrap(e.sharp[k], h*esSharpSpeed[k]*pace, 1)
	}
	e.buzz = esWrap(e.buzz, h*esBuzzHz, float32(esBuzzKeys))
	e.spin = esWrap(e.spin, h*(0.025+0.1*e.mid+0.05*e.loud), 1)
	e.drift = esWrap(e.drift, h*0.04, 1)

	k := h * 60
	e.flowClk = esWrap(e.flowClk, h*(1+2*e.mid), mvTau)
	e.lift = esWrap(e.lift, h*(0.2+0.3*e.mid), 2)
	e.flare = esWrap(e.flare, h*(0.8+2.5*e.loud), float32(esFlareWrap))
	e.tick++
	w, bh := e.bw, e.bh
	if w == 0 || bh == 0 {
		return
	}
	g := e.geo()
	fl := e.flowOf(&g)
	fl.strength *= k
	fl.rise *= k
	fl.cool *= k
	spread := min(float32(1.6), 0.9/max(float32(0.01), mvSqrt(k)))
	least := 1 - 0.5*spread
	blur := min(float32(0.25), 0.25*k)
	noise := mvHash(e.tick)

	var tongues [esBufCols]float32
	for x := range w {
		tongues[x] = 1.6 - 1.1*esLoopNoise(float32(x)*0.21/g.scale+e.flare, e.seed^0x70)
	}
	src := e.heat[e.front][:]
	dst := e.heat[1-e.front][:]
	burning := 0
	for y := range bh {
		rowOff := y * w
		for x := range w {
			ox, oy := fl.offset(x, y)
			v := esSampleHeat(src, w, bh, float32(x)+ox, float32(y)+oy, blur)
			if v <= 0 {
				dst[rowOff+x] = 0
				continue
			}
			jitter := float32(mvHash(uint32(rowOff+x)^noise)>>8) * (1.0 / 16777216.0)
			out := max(float32(0), v-fl.cool*tongues[x]*(least+spread*jitter))
			dst[rowOff+x] = out
			if out >= esCold {
				burning++
			}
		}
	}
	e.burning = float32(burning) / float32(w*bh)
	e.front ^= 1
	e.moveSparks(g.scale, k)
	e.trace(&g, false)
	e.trace(&g, true)
	e.sparkDue += h * (1 + 70*e.treble*e.treble)
	for e.sparkDue >= 1 {
		e.sparkDue--
		e.spawn(0.4 + e.treble)
	}
}

func (e *emberScopeEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.resize(cols, rows)

	dt := mvClamp(in.dt, 0, 0.1)
	if e.fresh && dt == 0 {
		// A paused resize still needs its first picture before the next tick.
		dt = 1 / esStepHz
	}
	e.fresh = false
	esFollow(&e.bass, esMean(in, 0, 0.12), dt, 25, 1.6)
	esFollow(&e.mid, esMean(in, 0.15, 0.5), dt, 25, 1.2)
	esFollow(&e.treble, esMean(in, 0.55, 1.0), dt, 25, 2.0)
	esFollow(&e.tall, e.bass, dt, 7, 1.6)
	for k := range esWaves {
		esFollow(&e.groups[k], esMean(in, esEdges[k], esEdges[k+1]), dt, 25, 2.0)
	}
	for i := range esSpec {
		esFollow(&e.spec[i], in.levelAt((float32(i)+0.5)/float32(esSpec)), dt, 12, 1.5)
	}
	e.loud += (in.loudness - e.loud) * mvClamp(dt*3, 0, 1)
	hot := mvSmooth(0, 0.3, max(e.loud, e.tall))
	e.hot += mvClamp(hot-e.hot, -esHotSpeed*dt, esHotSpeed*dt)
	e.sinceBurst = min(e.sinceBurst+dt, float32(10))
	e.sinceBeat = min(e.sinceBeat+dt, float32(10))
	e.sinceCount = min(e.sinceCount+dt, float32(10))
	if in.beat {
		e.sinceBeat, e.idle = 0, 0
		if e.sinceCount >= esBeatGap {
			e.countBeat()
		}
		if e.sinceBurst >= esGap-0.001 {
			e.fire()
		}
	} else if e.sinceBeat > esQuietGap {
		e.idle += dt
		for e.idle >= esIdleBeat {
			e.idle -= esIdleBeat
			e.countBeat()
		}
	}
	e.mode.advance(dt, esBlend, e.seed, esModeAt)
	e.shape.advance(dt, esBlend, e.seed, esShapeAt)
	e.palette.advance(dt, esDissolve, e.seed, esPaletteAt)

	for left := dt; left > 0; {
		h := min(left, float32(1.0/120.0))
		left -= h
		e.kickV += (-180*e.kick - 9*e.kickV) * h
		e.kick += e.kickV * h
	}
	e.push = max(float32(0), e.push-dt*2.5)
	push := e.push * mvSmooth(0, 0.12, e.sinceBurst)
	calm := 1 - 0.45*mvSmooth(0.35, 0.75, e.burning)
	e.turn = esWrap(e.turn, dt*(0.06+0.3*e.loud+0.25*push)*calm, 1)
	level := mvSmooth(0, 0.3, e.loud)
	e.glow += mvClamp(level-e.glow, -esGlowSpeed*dt, esGlowSpeed*dt)

	if dt > 0 {
		steps := min(esMaxSteps, int(max(float32(0), dt*esStepHz-0.01))+1)
		for range steps {
			e.burn(dt / float32(steps))
		}
	}

	e.paint(in.light, canvas)
}

func (e *emberScopeEngine) paint(light bool, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	bw, bh, s := e.bw, e.bh, e.side
	buf := e.heat[e.front][:]
	from, to := esPaletteOf(e.palette.from, light), esPaletteOf(e.palette.to, light)
	edge := 1 - 1.2*e.palette.weight()
	half := max(float32(1), float32(bw)*0.5)
	sweep := esSweep / half

	for by := range bh {
		rowOff := by * bw
		for bx := range bw {
			h := buf[rowOff+bx]
			pal := from
			if h-sweep*mvAbs(float32(bx)-half) > edge {
				pal = to
			}
			e.inks[rowOff+bx] = esInkOf(h, pal, e.turn, e.glow, bx, by)
		}
	}
	if e.sinceBurst < esEcho && e.power > 0 {
		e.echo(to.ramp[to.top])
	}

	cells := canvas.cells
	shift := int(e.tick & 7)
	rank := func(bx, by int) int { return int(mvBayer(bx+3*shift, by+5*shift) * 64) }
	keep := 64
	var changes [64]int
	total := 0
	for by := range bh {
		r0 := by * s
		if r0 >= rows {
			break
		}
		rh := min(s, rows-r0)
		for bx := range bw {
			c0 := bx * s
			if c0 >= cols {
				break
			}
			if cells[r0*cols+c0] != e.inks[by*bw+bx] {
				area := min(s, cols-c0) * rh
				total += area
				changes[rank(bx, by)] += area
			}
		}
	}
	most := int(float32(cols*rows) * esLimit)
	if total > most {
		sum := 0
		keep = 0
		for keep < 64 && (sum+changes[keep] <= most || sum == 0) {
			sum += changes[keep]
			keep++
		}
	}
	for by := range bh {
		first := by * s
		endRow := min(rows, first+s)
		rowOff := by * bw
		for row := first; row < endRow; row++ {
			dst := cells[row*cols : (row+1)*cols]
			for bx := range bw {
				c0 := bx * s
				if c0 >= cols {
					break
				}
				if keep == 64 || rank(bx, by) < keep {
					ink := e.inks[rowOff+bx]
					endCol := min(cols, c0+s)
					for c := c0; c < endCol; c++ {
						dst[c] = ink
					}
				}
			}
		}
	}
}

func (e *emberScopeEngine) echo(ink uint8) {
	bw, bh := e.bw, e.bh
	ev := e.sinceBurst / esEcho
	out := 1 - (1-ev)*(1-ev)
	fade := e.power * (1 - ev*ev)
	g := e.geo()
	flat := mvMix(esFlat[e.shape.from], esFlat[e.shape.to], e.shape.weight())
	grow := 1 + 0.6*out
	n := e.points()
	for i := 0; i <= n; i++ {
		px, py := e.tracePoint(&g, i, n, false)
		x := mvMix(g.cx+(px-g.cx)*grow, px, flat)
		y := mvMix(g.cy+(py-g.cy)*grow, py-out*g.ah*0.3, flat)
		ix, iy := int(mvFloor(x)), int(mvFloor(y))
		if ix < 0 || iy < 0 || ix >= bw || iy >= bh || !mvLit(fade, ix, iy) {
			continue
		}
		e.inks[iy*bw+ix] = ink
	}
}

func newEmberScopeDriver() visModeDriver {
	return newMusicVisDriver(newEmberScopeEngine)()
}
