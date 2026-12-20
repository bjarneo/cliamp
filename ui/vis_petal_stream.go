package ui

import "math"

// PetalStream implements the G-Force-style wave-shape & flow-field visualizer
// ported from Music: 7 wave shapes (rose, spiral arms, star polygon, double
// ring, Lissajous loop, spectrum petals, scope star) streaming through 6 flow
// fields (burst, inward spiral, fountain, wind, vortex pair, lobes) with
// MacCormack advection and 7 morphing color maps.

const (
	psBufCols    = 192
	psBufRows    = 128
	psBufSize    = psBufCols * psBufRows
	psGrid       = 4
	psNodesX     = psBufCols/psGrid + 2
	psNodes      = psNodesX * (psBufRows/psGrid + 2)
	psLightBits  = 13
	psLightMask  = uint16((1 << psLightBits) - 1)
	psLightMax   = float32(psLightMask)
	psSlots      = 3
	psPoints     = 420
	psWaves      = 5
	psPetals     = 12
	psSparkGap   = 14
	psSparksRef  = float32(18.0)
	psGhost      = float32(0.06)
	psGhostBass  = float32(0.4)
	psEcho       = float32(0.75)
	psSweep      = float32(0.9)
	psDetail     = float32(24.0)
	psFaint      = float32(0.08)
	psFaintLight = float32(0.1)
	psEdge       = float32(0.05)
	psBlend      = float32(0.25)
	psFill       = float32(0.05)
	psDrain      = float32(0.12)
	psGap        = float32(0.015)
	psFadeEdge   = float32(0.05)
	psWhirlGrow  = float32(0.1)
	psRim        = float32(0.92)
	psHot        = float32(0.3)
	psPulse      = float32(0.6)

	psShapeRose   uint8 = 0
	psShapeSpiral uint8 = 1
	psShapeStar   uint8 = 2
	psShapeRings  uint8 = 3
	psShapeLoop   uint8 = 4
	psShapePetals uint8 = 5
	psShapeScope  uint8 = 6
	psShapeCount        = uint32(7)

	psFlowBurst    uint8 = 0
	psFlowSpiral   uint8 = 1
	psFlowFountain uint8 = 2
	psFlowWind     uint8 = 3
	psFlowVortex   uint8 = 4
	psFlowLobes    uint8 = 5
	psFlowCount          = uint32(6)

	psShapeBeats  = uint32(8)
	psFlowBeats   = uint32(16)
	psMapBeats    = uint32(24)
	psFlowFirst   = uint32(12)
	psMapFirst    = uint32(19)
	psShapeMorph  = float32(2.0)
	psFlowMorph   = float32(3.0)
	psMapMorph    = float32(2.0)
	psVirtualBeat = float32(0.6)
	psNoBeat      = float32(1.5)
	psFlareGap    = float32(1.0 / 3.0)
	psMaps        = 7

	psStopH      uint8 = 0
	psStopD      uint8 = 8
	psStopADim   uint8 = 16
	psStopAMid   uint8 = 17
	psStopALit   uint8 = 18
	psStopAHover uint8 = 19
	psStopACrest uint8 = 20
	psStopAFG    uint8 = 21
)

var (
	psGlowThresh = [2]float32{0.5, 0.2}
	psSpinDir    = [psSlots]float32{1.0, -1.3, 0.6}
	psSlotGain   = [psSlots]float32{1.0, 0.75, 0.65}
	psMult       = [psWaves]float32{1, 2, 3, 5, 8}
	psPhaseSpeed = [psWaves]float32{0.7, -1.1, 1.6, -4.0, 8.0}

	psMapStops = [psMaps][5]uint8{
		{psStopD, psStopH, psStopH + 1, psStopH + 2, psStopAFG},
		{psStopD + 5, psStopH + 5, psStopH + 6, psStopH, psStopACrest},
		{psStopADim, psStopAMid, psStopALit, psStopAHover, psStopACrest},
		{psStopD + 3, psStopH + 3, psStopH, psStopH, psStopAFG},
		{psStopD, psStopH, psStopALit, psStopAHover, psStopACrest},
		{psStopD + 2, psStopH + 2, psStopH + 1, psStopH, psStopAFG},
		{psStopADim, psStopD, psStopH, psStopAHover, psStopAFG},
	}
)

func psFade(x float32) float32 {
	if x <= 0 {
		return 1
	}
	if x >= 40 {
		return 0
	}
	return mvExp(-x)
}

func psRsqrt(x float32) float32 {
	y := math.Float32frombits(0x5f3759df - (math.Float32bits(x) >> 1))
	y *= 1.5 - 0.5*x*y*y
	return y * (1.5 - 0.5*x*y*y)
}

func psWrap(x, period float32) float32 {
	return x - mvFloor(x/period)*period
}

func psFollow(val *float32, target, dt, fall float32) {
	if target > *val {
		*val += (target - *val) * mvClamp(dt*30, 0, 1)
	} else {
		*val = max(*val-fall*dt, target)
	}
}

func psMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 8 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/8.0)
	}
	return sum / 8.0
}

type psSpec struct {
	kind uint8
	n, m uint8
	size float32
	form float32
	tint uint8
	on   bool
}

func psTints(seed uint32) [psSlots]uint8 {
	base := seed % 7
	spread := 2 + (seed>>4)%2
	return [psSlots]uint8{uint8(base), uint8((base + spread) % 7), uint8((base + 2*spread) % 7)}
}

func psForm(kind uint8, h uint32, size float32, tint uint8) psSpec {
	sign := float32(1)
	if h&0x8000 != 0 {
		sign = -1
	}
	var n, m uint8
	var f float32
	switch kind {
	case psShapeRose:
		list := [6]uint8{3, 4, 5, 6, 7, 8}
		n = list[h%6]
		f = 0.18 + 0.25*mvUnit(h>>8)
	case psShapeSpiral:
		list := [5]uint8{2, 3, 4, 5, 6}
		n = list[h%5]
		f = sign * (1.8 + 1.8*mvUnit(h>>8))
	case psShapeStar:
		stars := [8][2]uint8{{5, 2}, {7, 2}, {7, 3}, {8, 3}, {9, 2}, {9, 4}, {10, 3}, {12, 5}}
		st := stars[h%8]
		n, m = st[0], st[1]
	case psShapeRings:
		list := [6]uint8{3, 4, 5, 6, 7, 8}
		n = list[h%6]
	case psShapeLoop:
		loops := [6][2]uint8{{1, 2}, {2, 3}, {3, 4}, {3, 5}, {2, 5}, {4, 5}}
		lp := loops[h%6]
		n, m, f = lp[0], lp[1], mvUnit(h>>8)
	case psShapePetals:
		list := [4]uint8{10, 12, 14, 16}
		n = list[h%4]
	default:
		list := [5]uint8{2, 3, 4, 5, 6}
		n = list[h%5]
	}
	return psSpec{kind: kind, n: n, m: m, size: size, form: f, tint: tint, on: true}
}

func psShapeSet(seed, k uint32) [psSlots]psSpec {
	r := func(x uint32) uint32 { return mvHash(mvHash2(seed^0x5a170e11, k*16+x)) }
	tints := psTints(seed)
	start := seed % psShapeCount
	step := 1 + (seed>>8)%(psShapeCount-1)
	main := uint8((start + k*step) % psShapeCount)
	var set [psSlots]psSpec
	set[0] = psForm(main, r(1), 1.0, tints[0])
	if mvUnit(r(2)) < 0.5 {
		other := (uint32(main) + 1 + r(3)%(psShapeCount-1)) % psShapeCount
		set[1] = psForm(uint8(other), r(4), 0.55, tints[1])
	}
	if mvUnit(r(5)) < 0.3 {
		outers := [4]uint8{psShapeRings, psShapeRose, psShapePetals, psShapeStar}
		set[2] = psForm(outers[r(6)%4], r(7), 1.35, tints[2])
	}
	return set
}

func psRestRose(seed uint32) psSpec {
	ns := [3]uint8{4, 5, 6}
	return psSpec{kind: psShapeRose, n: ns[(seed>>12)%3], size: 0.6, form: 0.12, tint: psTints(seed)[0], on: true}
}

type psFlow struct {
	kind  uint8
	twist float32
	lobes uint8
	pair  float32
}

func psFlowAt(seed, k uint32) psFlow {
	r := func(x uint32) uint32 { return mvHash(mvHash2(seed^0xf10e57a1, k*8+x)) }
	at := k % psFlowCount
	kind := psFlowBurst
	if at != 0 {
		start := (seed >> 3) % (psFlowCount - 1)
		step := 1 + (seed>>13)%(psFlowCount-2)
		kind = uint8(1 + (start+(at-1)*step)%(psFlowCount-1))
	}
	sign := float32(-1)
	if r(1)&1 == 0 {
		sign = 1
	}
	pair := float32(-1)
	if r(4)&1 == 0 {
		pair = 1
	}
	return psFlow{kind: kind, twist: sign * (0.6 + 0.6*mvUnit(r(2))), lobes: 3 + uint8(r(3)%4), pair: pair}
}

func psMapAt(seed, k uint32) uint8 {
	start := (seed >> 16) % psMaps
	step := 1 + (seed>>20)%(psMaps-1)
	return uint8((start + k*step) % psMaps)
}

func psRamps(m int) [8][6]uint8 {
	var out [8][6]uint8
	stops := psMapStops[m%psMaps]
	for tint := range 8 {
		for sIdx, stop := range stops {
			hue := func(n uint8) uint8 { return mvHues[(tint+int(n))%7] }
			var ink uint8
			switch {
			case stop < psStopD:
				ink = hue(stop)
			case stop < psStopADim:
				ink = mvInkDimOf(hue(stop - psStopD))
			case stop == psStopADim:
				ink = mvInkDim
			case stop == psStopAMid:
				ink = mvInkMid
			case stop == psStopALit:
				ink = mvInkLit
			case stop == psStopAHover:
				ink = mvInkHover
			case stop == psStopACrest:
				ink = mvInkCrest
			default:
				ink = mvInkFG
			}
			out[tint][sIdx+1] = ink
		}
	}
	return out
}

type psWave struct {
	amp    [psWaves]float32
	phase  [psWaves]float32
	jitter float32
	tick   uint32
	sharp  float32
	petals [psPetals]float32
	drift  float32
}

func (w *psWave) at(v float32, i, slot int) float32 {
	lean := float32(slot) * 2.1
	var sum float32
	for k := range psWaves {
		sum += w.amp[k] * mvSin(mvTau*psMult[k]*v+w.phase[k]+lean)
	}
	if w.jitter > 0 {
		wob := mvNoise(float32(i%psPoints)*0.2, w.tick*7+uint32(slot))
		sum += w.jitter * (2*wob - 1)
	}
	return sum
}

func (w *psWave) petal(x float32) float32 {
	return w.petals[min(psPetals-1, int(x*float32(psPetals)))]
}

func psPart(i, k int) (int, float32, float32) {
	ln := psPoints / max(1, k)
	j := min(k-1, i/ln)
	at := i - j*ln
	v := min(float32(1), float32(at)/float32(max(1, ln-1)))
	pen := float32(0)
	if at > 0 && at < ln {
		pen = 1
	}
	return j, v, pen
}

type psDot struct {
	x, y, pen float32
	tint      uint8
	size      float32
	piece     uint8
}

func psPoint(spec *psSpec, i int, wave *psWave, slot int) (float32, float32, float32, uint8) {
	u := float32(i) / float32(psPoints)
	n := float32(max(uint8(1), spec.n))
	w := func(v float32) float32 { return wave.at(v, i, slot) }
	switch spec.kind {
	case psShapeRose:
		a := mvTau * u
		c := mvAbs(mvCos(a * n * 0.5))
		prof := mvMix(c, c*c, wave.sharp)
		r := (spec.form + (1-spec.form)*prof) * (1 + w(mvFract(u*n)))
		return r * mvCos(a), r * mvSin(a), 1, 0
	case psShapeSpiral:
		arm := mvFloor(u * n)
		v := u*n - arm
		s := 1 - mvAbs(2*v-1)
		side := float32(-1)
		if v < 0.5 {
			side = 1
		}
		width := 0.9 * (1 - 0.6*wave.sharp) * s * (1 - s)
		a := mvTau*arm/n + spec.form*s + side*width + 0.7*s*w(0.5*s)
		r := 0.18 + 0.82*s
		return r * mvCos(a), r * mvSin(a), 1, 0
	case psShapeStar:
		cnt := int(max(uint8(3), spec.n))
		edge := mvFloor(u * n)
		t := u*n - edge
		vertex := func(k int) (float32, float32) {
			at := (k * int(spec.m)) % cnt
			a := mvTau*float32(at)/n - mvTau*0.25
			band := float32(min(at, cnt-at)) / float32(cnt/2)
			rho := 0.8 + 0.4*wave.petal(0.98*band)
			return rho * mvCos(a), rho * mvSin(a)
		}
		e := int(edge) % cnt
		ax, ay := vertex(e)
		bx, by := vertex(e + 1)
		dx, dy := bx-ax, by-ay
		ln := max(float32(1e-4), mvSqrt(dx*dx+dy*dy))
		bump := mvSin(t * mvTau * 0.5)
		off := 0.3 * w(t) * bump
		pull := 1 - 0.3*wave.sharp*bump
		return (mvMix(ax, bx, t) - dy/ln*off) * pull, (mvMix(ay, by, t) + dx/ln*off) * pull, 1, 0
	case psShapeRings:
		j, v, pen := psPart(i, 2)
		wv := w(mvFract(v * n))
		r, a := 1+0.6*wv, mvTau*v
		if j == 1 {
			r, a = 0.58-0.35*wv, mvTau/(2*n)-mvTau*v
		}
		return r * mvCos(a), r * mvSin(a), pen, uint8(j)
	case psShapeLoop:
		a := mvTau * u
		p, q := float32(spec.n), float32(spec.m)
		grow := 1 + 0.5*w(mvFract(u*(p+q)))
		return mvSin(p*a+wave.drift+spec.form*mvTau) * grow, mvSin(q*a) * grow, 1, 0
	case psShapePetals:
		cnt := int(max(uint8(2), spec.n))
		a := mvTau*u - mvTau*0.25
		pet := min(cnt, int(mvFloor(u*n)))
		v := mvFract(u * n)
		half := cnt / 2
		band := pet
		if pet >= half {
			band = max(0, cnt-1-pet)
		}
		lvl := wave.petal(float32(band) / float32(half))
		bump := mvSin(v * mvTau * 0.5)
		prof := mvMix(bump, bump*bump*bump, wave.sharp)
		r := (0.3 + (0.2+0.6*lvl)*prof) * (1 + 0.3*w(v))
		return r * mvCos(a), r * mvSin(a), 1, 0
	default:
		lines := int(max(uint8(1), spec.n))
		j, v, pen := psPart(i, lines)
		s := 2*v - 1
		s2 := s * s
		across := 0.55 * (1 - s2*s2) * w(v)
		a := mvTau * 0.5 * float32(j) / float32(lines)
		c, sn := mvCos(a), mvSin(a)
		along := 1.15 * s
		return along*c - across*sn, along*sn + across*c, pen, uint8(j)
	}
}

func psFront(t float32) float32 {
	return mvMix(-(psGap + psFadeEdge), 1+psGap+psFadeEdge, mvSmooth(0, 1, t))
}

func psWipe(u, fr float32) (bool, float32) {
	return u < fr, mvSmooth(psGap, psGap+psFadeEdge, mvAbs(u-fr))
}

func psShaped(spec *psSpec, i int, wave *psWave, slot int) psDot {
	if !spec.on {
		return psDot{tint: spec.tint, size: spec.size}
	}
	x, y, pen, piece := psPoint(spec, i, wave, slot)
	return psDot{x: x * spec.size, y: y * spec.size, pen: pen, tint: spec.tint, size: spec.size, piece: piece}
}

type psClock struct {
	wind, orbitCos, orbitSin, lobeCos, lobeSin, surge float32
}

func psVelocity(fl *psFlow, qx, qy float32, clk *psClock) (float32, float32) {
	switch fl.kind {
	case psFlowBurst:
		push := 0.3 + 0.95*psRsqrt(qx*qx+qy*qy+0.0064)
		turn := 0.4 * fl.twist
		return qx*push - qy*turn, qy*push + qx*turn
	case psFlowSpiral:
		r2 := qx*qx + qy*qy
		pull := 0.42*r2*psRsqrt(r2*(r2+0.3)+1e-6) - psPulse*clk.surge
		turn := fl.twist
		return -pull*qx - qy*turn, -pull*qy + qx*turn
	case psFlowFountain:
		return 0.7*qx + 0.12*fl.twist*qy, -1.2 + 0.75*qx*qx + 0.12*qy
	case psFlowWind:
		side := qx * psRsqrt(qx*qx+0.06)
		dir := float32(1)
		if fl.twist < 0 {
			dir = -1
		}
		return 1.15 * side, 0.55*mvSin(2.6*qx-clk.wind*dir) + 0.1*qy
	case psFlowVortex:
		cx, cy := 1.15*clk.orbitCos, 1.15*clk.orbitSin
		swirl := 0.8 * fl.twist
		ax, ay := qx-cx, qy-cy
		bx, by := qx+cx, qy+cy
		ra := psRsqrt(ax*ax + ay*ay + 0.15)
		rb := psRsqrt(bx*bx + by*by + 0.15)
		fa, fb := swirl*ra*ra, swirl*fl.pair*rb*rb
		return -ay*fa - by*fb + 0.4*qx, ax*fa + bx*fb + 0.4*qy
	default:
		inv := psRsqrt(qx*qx + qy*qy + 0.0025)
		c, s := qx*inv, qy*inv
		re, im := float32(1), float32(0)
		for range fl.lobes {
			re, im = re*c-im*s, re*s+im*c
		}
		wave := re*clk.lobeCos + im*clk.lobeSin
		push := (0.2 + 0.6*inv) * (1 + 0.6*wave)
		turn := 0.3 * fl.twist
		return qx*push - qy*turn, qy*push + qx*turn
	}
}

func psBrushLine(page []uint16, bw, bh int, light, core2, reach2, reach float32, tint uint16, ax, ay, bx, by float32) {
	x1 := min(float32(bw), max(ax, bx)+reach+1)
	y1 := min(float32(bh), max(ay, by)+reach+1)
	if x1 <= 0 || y1 <= 0 {
		return
	}
	x0 := int(max(float32(0), min(ax, bx)-reach))
	y0 := int(max(float32(0), min(ay, by)-reach))
	ix1, iy1 := int(x1), int(y1)
	dx, dy := bx-ax, by-ay
	len2 := dx*dx + dy*dy
	inv := float32(0)
	if len2 > 1e-6 {
		inv = 1 / len2
	}
	span := 1 / max(float32(1e-3), reach2-core2)
	for j := y0; j < iy1; j++ {
		py := float32(j) - ay
		rowOff := j * bw
		for i := x0; i < ix1; i++ {
			px := float32(i) - ax
			t := mvClamp((px*dx+py*dy)*inv, 0, 1)
			ex, ey := px-dx*t, py-dy*t
			d2 := ex*ex + ey*ey
			if d2 >= reach2 {
				continue
			}
			f := mvClamp((reach2-d2)*span, 0, 1)
			lvl := uint16(light * f * f * psLightMax)
			if lvl > page[rowOff+i]&psLightMask {
				page[rowOff+i] = lvl | tint
			}
		}
	}
}

type psPalette struct {
	nw, old    [8][6]uint8
	t          float32
	cx, cy, fr float32
}

func (p *psPalette) ramp(col, row int) *[8][6]uint8 {
	if p.t >= 1 {
		return &p.nw
	}
	dx, dy := float32(col)+0.5-p.cx, float32(row)+0.5-p.cy
	ev := (dx*dx + dy*dy) * p.fr
	if mvBayer(row+3, col+5) < p.t*2-ev {
		return &p.nw
	}
	return &p.old
}

func psStrokeArt(canvas *musicVisCanvas, pal *psPalette, tint, stop, side int, scale, ax, ay, bx, by float32) {
	ax, ay = (ax+0.5)*scale, (ay+0.5)*scale
	bx, by = (bx+0.5)*scale, (by+0.5)*scale
	steps := min(4096, int(max(mvAbs(bx-ax), mvAbs(by-ay))*1.5)+1)
	for k := 0; k <= steps; k++ {
		t := float32(k) / float32(steps)
		col, row := int(mvFloor(mvMix(ax, bx, t))), int(mvFloor(mvMix(ay, by, t)))
		ramp := &pal.ramp(col, row)[tint]
		ink := ramp[stop]
		canvas.set(col, row, ink)
		if side > 0 {
			for _, off := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if canvas.get(col+off[0], row+off[1]) != ink {
					canvas.set(col+off[0], row+off[1], ramp[side])
				}
			}
		}
	}
}

func psLineStops(warm int, flare float32, glow, thick bool) (int, int) {
	stop := warm
	if flare > psHot {
		stop = 5
	}
	side := 0
	if glow && flare > psGlowThresh[0] {
		side = 3
	} else if glow && flare > psGlowThresh[1] {
		side = 2
	} else if thick {
		side = stop
	}
	return stop, side
}

func psStopOf(level, faint, dither float32) int {
	if level < faint {
		return 0
	}
	t := min(float32(1), (level-faint)/(1-faint))
	if t < psEdge {
		if dither*psEdge < t {
			return 1
		}
		return 0
	}
	c := (t - psEdge) / (1 - psEdge)
	x := 1 + 4*c*(1.6-0.6*c)
	lo := min(5, int(x))
	if lo < 5 && dither < (x-float32(lo)-(1-psBlend))/psBlend {
		return lo + 1
	}
	return lo
}

type psField struct {
	from, to    psFlow
	blend, rest float32
	clk         psClock
	inv, cx, cy float32
	step        float32
}

func (f *psField) shift(x, y float32) (float32, float32) {
	qx, qy := (x-f.cx)*f.inv, (y-f.cy)*f.inv
	vx, vy := psVelocity(&f.to, qx, qy, &f.clk)
	if f.blend < 1 {
		ax, ay := psVelocity(&f.from, qx, qy, &f.clk)
		vx, vy = mvMix(ax, vx, f.blend), mvMix(ay, vy, f.blend)
	}
	if f.rest > 0 {
		push := 0.5 + 0.6*psRsqrt(qx*qx+qy*qy+0.01)
		vx, vy = mvMix(vx, qx*push, f.rest), mvMix(vy, qy*push, f.rest)
	}
	return vx * f.step, vy * f.step
}

func psCorners(src []uint16, bw, bh int, x, y float32) ([4]uint16, float32, float32) {
	x0, y0 := mvFloor(x), mvFloor(y)
	i0, j0 := int(x0), int(y0)
	get := func(i, j int) uint16 {
		if i >= 0 && j >= 0 && i < bw && j < bh {
			return src[j*bw+i]
		}
		return 0
	}
	return [4]uint16{get(i0, j0), get(i0+1, j0), get(i0, j0+1), get(i0+1, j0+1)}, x - x0, y - y0
}

func psBilinear(c [4]uint16, fx, fy float32) float32 {
	l := func(v uint16) float32 { return float32(v & psLightMask) }
	return mvMix(mvMix(l(c[0]), l(c[1]), fx), mvMix(l(c[2]), l(c[3]), fx), fy)
}

type petalStreamEngine struct {
	pages   [2][psBufSize]uint16
	scratch [psBufSize]uint16
	nodes   [psNodes][2]float32
	front   int

	cols, rows, bw, bh int
	s                  float32

	bass, low, mid, high, treble, loud float32
	petals                             [psPetals]float32
	rest                               float32
	size, sizeV                        float32
	flare, surge, sinceFlare           float32
	flares                             uint32
	fill                               float32
	sparks                             uint32
	stamp                              bool
	spin                               [psSlots]float32
	phase                              [psWaves]float32
	jitter, drift, wind, orbit, lobe   float32
	sinceBeat, tick                    float32
	shapeBeats, flowBeats, mapBeats    uint32
	shapeFrom, shapeTo                 [psSlots]psSpec
	shapeT                             float32
	shapeK                             uint32
	shapeWait                          bool
	flowFrom, flowTo                   psFlow
	flowT                              float32
	flowK                              uint32
	flowWait                           bool
	mapFrom, mapTo                     uint8
	mapT                               float32
	mapK                               uint32
	mapWait                            bool
	seed                               uint32
}

func newPetalStreamEngine() musicVisEngine {
	const seed uint32 = 0x50455441
	sh := psShapeSet(seed, 0)
	fl := psFlowAt(seed, 0)
	mp := psMapAt(seed, 0)
	return &petalStreamEngine{
		bw: 1, bh: 1, s: 1, rest: 1, sinceFlare: 60, sinceBeat: 60,
		flowBeats: psFlowBeats - psFlowFirst,
		mapBeats:  psMapBeats - psMapFirst,
		shapeFrom: sh, shapeTo: sh, shapeT: 1,
		flowFrom: fl, flowTo: fl, flowT: 1,
		mapFrom: mp, mapTo: mp, mapT: 1,
		seed: seed,
	}
}

func (e *petalStreamEngine) resize(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	s := max(float32(1), max(float32(cols)/float32(psBufCols), float32(rows)/float32(psBufRows)))
	fit := func(n, mx int) int {
		x := float32(n) / s
		w := mvFloor(x)
		r := int(w)
		if x > w {
			r++
		}
		return max(1, min(mx, r))
	}
	e.cols, e.rows, e.s = cols, rows, s
	e.bw, e.bh = fit(cols, psBufCols), fit(rows, psBufRows)
	clear(e.pages[0][:])
	clear(e.pages[1][:])
}

func (e *petalStreamEngine) lively() float32 { return mvSmooth(0.05, 0.6, e.loud) }

func (e *petalStreamEngine) whirl() float32 {
	s0, s1 := float32(0), float32(0)
	if e.flowFrom.kind == psFlowSpiral {
		s0 = 1
	}
	if e.flowTo.kind == psFlowSpiral {
		s1 = 1
	}
	return mvMix(s0, s1, mvSmooth(0, 1, e.flowT)) * (1 - e.rest)
}

func (e *petalStreamEngine) pace() float32 {
	return mvMix(0.55+0.75*e.bass+0.35*e.lively(), 0.7, e.rest) + 0.6*e.surge
}

func (e *petalStreamEngine) decay() float32 {
	return mvMix(1.45-0.3*e.lively(), 1.1, e.rest)*(1-0.35*e.whirl()) + 30*max(float32(0), e.fill-psFill)
}

func (e *petalStreamEngine) spinRate(slot int) float32 {
	sign := float32(1)
	if e.seed&0x100 != 0 {
		sign = -1
	}
	return psSpinDir[slot] * sign * (0.08 + 0.7*e.mid) * (1 - 0.6*e.rest)
}

func (e *petalStreamEngine) grow() float32 {
	return (0.82 + 0.33*e.size + 0.1*e.lively()) * (1 + 0.12*e.flare) * (1 + psWhirlGrow*e.whirl())
}

func (e *petalStreamEngine) startShape() {
	e.shapeWait = e.shapeT < 1 || e.mapT < 1
	if !e.shapeWait {
		e.shapeFrom = e.shapeTo
		e.shapeTo = psShapeSet(e.seed, e.shapeK)
		e.shapeT = 0
	}
}

func (e *petalStreamEngine) startFlow() {
	e.flowWait = e.flowT < 1
	if !e.flowWait {
		e.flowFrom = e.flowTo
		e.flowTo = psFlowAt(e.seed, e.flowK)
		e.flowT = 0
	}
}

func (e *petalStreamEngine) startMap() {
	e.mapWait = e.mapT < 1 || e.shapeT < 1
	if !e.mapWait {
		e.mapFrom = e.mapTo
		e.mapTo = psMapAt(e.seed, e.mapK)
		e.mapT = 0
	}
}

func (e *petalStreamEngine) field(cx, cy, r, dt float32) psField {
	rn := max(float32(0.5), r/e.s)
	return psField{
		from: e.flowFrom, to: e.flowTo,
		blend: mvSmooth(0, 1, e.flowT), rest: e.rest,
		clk: psClock{
			wind: e.wind, orbitCos: mvCos(e.orbit), orbitSin: mvSin(e.orbit),
			lobeCos: mvCos(e.lobe), lobeSin: mvSin(e.lobe), surge: e.surge,
		},
		inv: 1 / rn, cx: cx/e.s - 0.5, cy: cy/e.s - 0.5, step: rn * e.pace() * dt,
	}
}

func (e *petalStreamEngine) advect(dt, cx, cy, r float32) {
	if dt <= 0 {
		return
	}
	bw, bh := e.bw, e.bh
	fld := e.field(cx, cy, r, dt)
	keep := psFade(e.decay() * dt)
	drain := psDrain * (1 - 0.5*e.whirl()) * dt * psLightMax
	nx, ny := (bw-1)/psGrid+2, (bh-1)/psGrid+2
	for gy := range ny {
		for gx := range nx {
			dx, dy := fld.shift(float32(gx*psGrid), float32(gy*psGrid))
			e.nodes[gy*psNodesX+gx] = [2]float32{dx, dy}
		}
	}
	src := e.pages[e.front][:]
	dst := e.pages[1-e.front][:]
	hat := e.scratch[:]
	var row [psBufCols][2]float32
	rowShifts := func(j int) {
		gy, fy := j/psGrid, float32(j%psGrid)/float32(psGrid)
		top := e.nodes[gy*psNodesX : (gy+1)*psNodesX]
		bot := e.nodes[(gy+1)*psNodesX : (gy+2)*psNodesX]
		for i := range bw {
			gx, fx := i/psGrid, float32(i%psGrid)/float32(psGrid)
			a, b, c, d := top[gx], top[gx+1], bot[gx], bot[gx+1]
			row[i] = [2]float32{
				mvMix(mvMix(a[0], b[0], fx), mvMix(c[0], d[0], fx), fy),
				mvMix(mvMix(a[1], b[1], fx), mvMix(c[1], d[1], fx), fy),
			}
		}
	}
	for j := range bh {
		rowShifts(j)
		rowOff := j * bw
		for i := range bw {
			dx, dy := row[i][0], row[i][1]
			c, fx, fy := psCorners(src, bw, bh, float32(i)-dx, float32(j)-dy)
			hat[rowOff+i] = uint16(psBilinear(c, fx, fy) * keep)
		}
	}
	var sum uint32
	for j := range bh {
		rowShifts(j)
		rowOff := j * bw
		for i := range bw {
			ahead := hat[rowOff+i]
			if ahead == 0 {
				dst[rowOff+i] = 0
				continue
			}
			dx, dy := row[i][0], row[i][1]
			c, _, _ := psCorners(src, bw, bh, float32(i)-dx, float32(j)-dy)
			h, gx, gy := psCorners(hat, bw, bh, float32(i)+dx, float32(j)+dy)
			back := psBilinear(h, gx, gy)
			now := float32(src[rowOff+i]&psLightMask) * keep
			lo, hi, best := psLightMask, uint16(0), c[0]
			for _, v := range c {
				l := v & psLightMask
				if l < lo {
					lo = l
				}
				if l > hi {
					hi = l
				}
				if l > best&psLightMask {
					best = v
				}
			}
			light := mvClamp(float32(ahead)+0.5*(now-back), float32(lo)*keep, float32(hi)*keep) - drain
			var lvl uint16
			if light >= 1 {
				lvl = min(psLightMask, uint16(light))
			}
			sum += uint32(lvl)
			dst[rowOff+i] = lvl | (best &^ psLightMask)
		}
	}
	e.fill = float32(sum) / (psLightMax * float32(bw*bh))
	e.front = 1 - e.front
}

func (e *petalStreamEngine) drawShapes(cx, cy, r, rx, ry float32, stride int, echo, sweep float32, copies, sparks bool, canvas *musicVisCanvas, pal *psPalette) {
	wave := psWave{
		amp:    [psWaves]float32{0.03 + 0.1*e.bass, 0.08 * e.low, 0.07 * e.mid, 0.05 * e.high, 0.08 * e.treble},
		phase:  e.phase,
		jitter: 0.08 * e.treble,
		tick:   uint32(e.jitter),
		sharp:  mvClamp(e.treble*1.5, 0, 1),
		petals: e.petals,
		drift:  e.drift,
	}
	lively := e.lively()
	restSpec := psRestRose(e.seed)
	bw, bh, scale := e.bw, e.bh, e.s
	bcx, bcy := cx/scale-0.5, cy/scale-0.5
	grow := e.grow()
	base := r / scale * grow
	crowd := mvClamp(psSparksRef/float32(max(uint32(1), e.sparks)), 0.5, 1)
	bright := mvMix(0.9+0.1*lively, 0.45, e.rest)
	sparkL := bright * crowd
	ghostL := bright * (psGhost + psGhostBass*e.bass*e.bass)
	whirl := e.whirl()
	fx, fy := rx/(r*grow), ry/(r*grow)
	heat := mvMix(0.55+0.45*lively, 0, e.rest)
	warm := 2
	if heat > 0.1 {
		warm++
	}
	if heat > 0.25 {
		warm++
	}
	if heat > 0.7 {
		warm++
	}
	fld := e.field(cx, cy, r, sweep)
	resting, restFront := e.rest > 0, psFront(e.rest)
	morphing, shapeFront := e.shapeT < 1, psFront(e.shapeT)
	stride = max(1, stride)
	count := (psPoints + stride - 1) / stride
	var sparkCnt uint32
	page := e.pages[e.front][:]
	slots := 1
	if copies || sparks || canvas != nil {
		slots = psSlots
	}

	for slot := range slots {
		from, to := e.shapeFrom[slot], e.shapeTo[slot]
		gain := psSlotGain[slot]
		if slot > 0 {
			gain *= 1 - e.rest
		}
		if gain <= 0.01 || (!from.on && !to.on && !(resting && slot == 0)) {
			continue
		}
		wStop := warm
		if slot > 0 {
			wStop = warm - 1
		}
		stop, halo := psLineStops(wStop, e.flare, slot == 0, scale >= 2)
		c, s := mvCos(e.spin[slot]), mvSin(e.spin[slot])
		copyL := float32(0)
		if copies {
			copyL = ghostL * gain
		}
		lineL := copyL
		if slot == 0 && echo > lineL {
			lineL = echo
		}
		var lx, ly float32
		var lastSide, lastPiece uint8
		var r1, r2 float32
		var side1, side2 uint8
		var pen1 float32
		var tint1 uint8
		size1 := float32(1)
		since := psSparkGap

		for k := 0; k <= count; k++ {
			i := min(psPoints, k*stride)
			u := float32(i) / float32(psPoints)
			rose, restEase := false, float32(1)
			if resting {
				rose, restEase = psWipe(u, restFront)
			}
			var dot psDot
			var side uint8
			ease := restEase
			if rose {
				if slot == 0 {
					dot = psShaped(&restSpec, i, &wave, slot)
				}
				side = 2
			} else if morphing {
				nw, e2 := psWipe(u, shapeFront)
				if nw {
					dot = psShaped(&to, i, &wave, slot)
					side = 1
				} else {
					dot = psShaped(&from, i, &wave, slot)
					side = 0
				}
				ease = e2 * restEase
			} else {
				dot = psShaped(&to, i, &wave, slot)
			}
			pen := float32(0)
			if k > 0 && side == lastSide && dot.piece == lastPiece {
				pen = dot.pen
			}
			px, py := dot.x*c-dot.y*s, dot.x*s+dot.y*c
			ax, ay := bcx+base*px, bcy+base*py
			rr := dot.x*dot.x + dot.y*dot.y
			since += stride
			far := r1 > r2 && r1 >= rr && r1 > 0.3*size1*size1 && side == side1 && side1 == side2
			if sparks && k >= 2 && since > psSparkGap && pen1 > 0.3 && far {
				light := sparkL * gain * pen1
				tint16 := uint16(tint1) << psLightBits
				tx := mvMix(lx, bcx+(lx-bcx)*fx, whirl)
				ty := mvMix(ly, bcy+(ly-bcy)*fy, whirl)
				dx, dy := fld.shift(tx, ty)
				psBrushLine(page, bw, bh, light, 0.3, 2.0, 1.42, tint16, tx, ty, tx+dx, ty+dy)
				since = 0
				sparkCnt++
			}
			tint16 := uint16(dot.tint) << psLightBits
			if pen > 0.02 && lineL > 0.004 {
				psBrushLine(page, bw, bh, lineL*pen, 0.04, 1.0, 1.0, tint16, lx, ly, ax, ay)
			}
			if sweep > 0 && pen > 0.02 && copyL > 0.004 {
				dx, dy := fld.shift(ax, ay)
				if dx*dx+dy*dy > psSweep*psSweep {
					psBrushLine(page, bw, bh, copyL*pen, 0.04, 1.0, 1.0, tint16, ax, ay, ax+dx, ay+dy)
				}
			}
			if pen*ease > 0.5 && canvas != nil {
				psStrokeArt(canvas, pal, int(dot.tint), stop, halo, scale, lx, ly, ax, ay)
			}
			r2, r1, side2, side1 = r1, rr, side1, side
			pen1, tint1, size1 = pen, dot.tint, dot.size
			lx, ly, lastSide, lastPiece = ax, ay, side, dot.piece
		}
	}
	if sparks {
		e.sparks = sparkCnt
	}
}

func (e *petalStreamEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.resize(cols, rows)

	dt := mvClamp(in.dt, 0, 0.1)
	psFollow(&e.bass, psMean(in, 0, 0.12), dt, 1.6)
	psFollow(&e.low, psMean(in, 0.12, 0.3), dt, 1.8)
	psFollow(&e.mid, psMean(in, 0.3, 0.55), dt, 1.8)
	psFollow(&e.high, psMean(in, 0.55, 0.75), dt, 2.5)
	psFollow(&e.treble, psMean(in, 0.75, 1.0), dt, 2.5)
	for k := range psPetals {
		psFollow(&e.petals[k], in.levelAt((float32(k)+0.5)/float32(psPetals)*0.95), dt, 2.0)
	}
	e.loud += (in.loudness - e.loud) * mvClamp(dt*3, 0, 1)
	awake := float32(0)
	if in.playing {
		awake = mvSmooth(0.02, 0.1, e.loud)
	}
	e.rest += (1 - awake - e.rest) * mvClamp(dt*1.2, 0, 1)
	if e.rest < 1e-4 {
		e.rest = 0
	}
	for left := dt; left > 0; {
		h := min(left, float32(1.0/120.0))
		e.sizeV += (320*(e.bass-e.size) - 16*e.sizeV) * h
		e.size += e.sizeV * h
		left -= h
	}
	e.flare *= psFade(dt / 0.13)
	e.surge *= psFade(dt / 0.3)
	e.sinceFlare = min(e.sinceFlare+dt, float32(60))
	if in.beat && e.sinceFlare >= psFlareGap-1e-4 {
		e.flare, e.surge, e.sinceFlare, e.stamp = 1, 1, 0, true
		e.flares++
	}
	lively := e.lively()
	for slot := range psSlots {
		e.spin[slot] = psWrap(e.spin[slot]+dt*e.spinRate(slot), mvTau)
	}
	for k := range psWaves {
		e.phase[k] = psWrap(e.phase[k]+dt*psPhaseSpeed[k]*(0.3+1.4*lively), mvTau)
	}
	e.jitter = psWrap(e.jitter+dt*30, 1048576)
	e.drift = psWrap(e.drift+dt*(0.15+0.6*e.mid), mvTau)
	e.wind = psWrap(e.wind+dt*2.5, mvTau)
	e.orbit = psWrap(e.orbit+dt*0.25, mvTau)
	e.lobe = psWrap(e.lobe+dt*0.6, mvTau)

	beats := 0
	if in.beat {
		beats++
		e.sinceBeat, e.tick = 0, 0
	} else {
		e.sinceBeat = min(e.sinceBeat+dt, float32(60))
	}
	if in.playing && e.sinceBeat > psNoBeat && e.rest < 0.5 {
		e.tick += dt
		if e.tick >= psVirtualBeat {
			e.tick -= psVirtualBeat
			beats++
		}
	}
	for range beats {
		e.shapeBeats++
		if e.shapeBeats >= psShapeBeats {
			e.shapeBeats = 0
			if !e.shapeWait {
				e.shapeK++
				e.startShape()
			}
		}
		e.flowBeats++
		if e.flowBeats >= psFlowBeats {
			e.flowBeats = 0
			if !e.flowWait {
				e.flowK++
				e.startFlow()
			}
		}
		e.mapBeats++
		if e.mapBeats >= psMapBeats {
			e.mapBeats = 0
			if !e.mapWait {
				e.mapK++
				e.startMap()
			}
		}
	}
	e.shapeT = min(float32(1), e.shapeT+dt/psShapeMorph)
	e.flowT = min(float32(1), e.flowT+dt/psFlowMorph)
	e.mapT = min(float32(1), e.mapT+dt/psMapMorph)
	if e.shapeWait {
		e.startShape()
	}
	if e.flowWait {
		e.startFlow()
	}
	if e.mapWait {
		e.startMap()
	}

	w, h := float32(cols), float32(rows)
	cx, cy := w*0.5, h*0.5
	r := max(float32(0.5), min(w, h)*0.22)
	rx, ry := psRim*w*0.5, psRim*h*0.5
	stride := max(1, min(12, int(psDetail*e.s/max(float32(0.5), r))))

	e.advect(dt, cx, cy, r)
	if e.stamp && e.shapeT >= 1 {
		e.drawShapes(cx, cy, r, rx, ry, stride, psEcho, 0, false, false, nil, nil)
	}
	e.stamp = false

	dx, dy := max(cx, w-cx), max(cy, h-cy)
	pal := psPalette{
		nw:  psRamps(int(e.mapTo)),
		old: psRamps(int(e.mapFrom)),
		t:   e.mapT, cx: cx, cy: cy, fr: 1 / max(float32(1), dx*dx+dy*dy),
	}
	faint := psFaint
	if in.light {
		faint = psFaintLight
	}
	e.renderBuf(canvas, &pal, faint)
	e.drawShapes(cx, cy, r, rx, ry, stride, 0, dt, true, true, canvas, &pal)
}

func (e *petalStreamEngine) renderBuf(canvas *musicVisCanvas, pal *psPalette, faint float32) {
	cols, rows := canvas.cols, canvas.rows
	bw, bh := e.bw, e.bh
	page := e.pages[e.front][:]
	invS := 1 / e.s
	topX, topY := float32(bw-1), float32(bh-1)
	cells := canvas.cells
	for row := range rows {
		y := mvClamp((float32(row)+0.5)*invS-0.5, 0, topY)
		y0 := mvFloor(y)
		fy := y - y0
		ja := int(y0)
		jb := min(bh-1, ja+1)
		ra := page[ja*bw : (ja+1)*bw]
		rb := page[jb*bw : (jb+1)*bw]
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			x := mvClamp((float32(col)+0.5)*invS-0.5, 0, topX)
			x0 := mvFloor(x)
			fx := x - x0
			ia := int(x0)
			ib := min(bw-1, ia+1)
			a, b, c, d := ra[ia], ra[ib], rb[ia], rb[ib]
			la, lb := float32(a&psLightMask), float32(b&psLightMask)
			lc, ld := float32(c&psLightMask), float32(d&psLightMask)
			lvl := mvMix(mvMix(la, lb, fx), mvMix(lc, ld, fx), fy) * (1 / psLightMax)
			if lvl < faint {
				line[col] = mvInkGround
				continue
			}
			best := a
			if b&psLightMask > best&psLightMask {
				best = b
			}
			if c&psLightMask > best&psLightMask {
				best = c
			}
			if d&psLightMask > best&psLightMask {
				best = d
			}
			tint := int(best >> psLightBits)
			line[col] = pal.ramp(col, row)[tint][psStopOf(lvl, faint, mvBayer(col, row))]
		}
	}
}

func newPetalStreamDriver() visModeDriver {
	return newMusicVisDriver(newPetalStreamEngine)()
}
