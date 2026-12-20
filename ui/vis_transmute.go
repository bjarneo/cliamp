package ui

import "math"

// Transmute implements the Windows Media Player Alchemy/Ambience-style
// visualizer ported from Music: 8 glowing geometric elements (orbs, petals,
// rays, nested polygons, sunflower spiral, ripples, rosettes, star) morphing
// through beaded flight arcs over a chamfer distance glow buffer, with a
// counter-rotating echo, beat arcs, outer echoes, and treble beads/streaks.

const (
	tmPoints      = 960
	tmMorphDur    = float32(3.0)
	tmStagger     = float32(0.45)
	tmStaggerOrb  = float32(0.15)
	tmRing        = float32(0.7)
	tmCore        = float32(0.1)
	tmLoose       = float32(0.3)
	tmPearls      = uint32(10)
	tmBead        = float32(0.022)
	tmTail        = float32(0.08)
	tmTailSize    = float32(0.6)
	tmTailMost    = float32(3.0)
	tmBeats       = uint32(8)
	tmHold        = float32(12.0)
	tmGap         = float32(1.0 / 3.0)
	tmFlare       = float32(0.45)
	tmArc         = float32(0.45)
	tmFlashArea   = float32(0.12)
	tmCrowd       = float32(0.2)
	tmKick        = float32(0.2)
	tmKickTime    = float32(0.3)
	tmKickMost    = 2 * tmKick
	tmPowerGain   = float32(1.4)
	tmEchoes      = 2
	tmEchoLife    = float32(1.5)
	tmEchoStart   = float32(1.04)
	tmEchoReach   = float32(2.2)
	tmBehind      = float32(1.7)
	tmBackBias    = float32(3.5)
	tmSparks      = 64
	tmBufCols     = 193
	tmBufRows     = 129
	tmBufSize     = tmBufCols * tmBufRows
	tmFar         = uint16(math.MaxUint16)
	tmNone        = uint16(math.MaxUint16)
	tmGolden      = float32(2.399963)
	tmLayerMain   = uint8(0)
	tmLayerEcho   = uint8(1)
	tmLayerBack   = uint8(2)
	tmHeatFlash   = uint8(3)
	tmHub         = float32(0.05)
	tmOuter       = uint8(128)
	tmOuterTone   = float32(0.7)
	tmNoEdge      = float32(-99.0)
	tmStep        = float32(1.0 / 120.0)
	tmHush        = float32(0.04)
	tmWake        = float32(2.0)
	tmSleep       = float32(2.5)
	tmWakeStagger = float32(0.5)
	tmSpring      = float32(160.0)
	tmDamp        = float32(14.0)
	tmCrowdRate   = float32(3.0)
	tmSparkField  = float32(20000.0)
	tmRoomLow     = float32(0.5)
	tmBudget      = float32(0.2)
	tmAim         = float32(0.95)
)

type tmKind uint8

const (
	tmOrbs tmKind = iota
	tmPetals
	tmRays
	tmNest
	tmSpiral
	tmRipple
	tmRosette
	tmStar
)

func tmPicks(k tmKind) [][2]uint32 {
	switch k {
	case tmOrbs:
		return [][2]uint32{{8, 0}, {10, 0}, {12, 0}, {16, 0}}
	case tmPetals:
		return [][2]uint32{{5, 0}, {6, 0}, {7, 0}, {8, 0}}
	case tmRays:
		return [][2]uint32{{12, 0}, {14, 0}, {15, 0}, {20, 0}, {21, 0}, {24, 0}}
	case tmNest:
		return [][2]uint32{{3, 0}, {4, 0}, {5, 0}, {6, 0}}
	case tmSpiral:
		return [][2]uint32{{0, 0}, {1, 0}, {2, 0}}
	case tmRipple:
		return [][2]uint32{{0, 0}, {3, 0}, {5, 0}, {6, 0}}
	case tmRosette:
		return [][2]uint32{{6, 2}, {8, 2}, {5, 3}, {7, 3}, {9, 3}, {8, 4}, {12, 3}}
	default:
		return [][2]uint32{{7, 2}, {7, 3}, {9, 2}, {9, 4}, {10, 3}, {12, 5}}
	}
}

type tmElement struct {
	kind  tmKind
	sym   uint32
	sub   uint32
	hues  [2]uint8
	tilt  float32
	style uint32
	swirl float32
}

func tmElementOf(seed, n uint32) tmElement {
	order := [8]tmKind{tmOrbs, tmPetals, tmRays, tmNest, tmSpiral, tmRipple, tmRosette, tmStar}
	for i := len(order) - 1; i >= 1; i-- {
		j := int(mvHash2(seed^0x0a1c4e3b, uint32(i)) % uint32(i+1))
		order[i], order[j] = order[j], order[i]
	}
	kind := order[int(n)%len(order)]
	r := func(k uint32) uint32 { return mvHash2(mvHash2(seed^0x5eed0001, n), k) }
	list := tmPicks(kind)
	ss := list[int(r(1))%len(list)]
	start := mvHash(seed^0x51abc0de) % 7
	step := 2 + mvHash(seed^0x7e110a55)%4
	side := uint32(6)
	if mvHash(seed^0x3c3c9f1d)&1 == 0 {
		side = 1
	}
	main := (start + (n%7)*step) % 7
	swirl := float32(-1)
	if r(4)&1 == 0 {
		swirl = 1
	}
	return tmElement{
		kind: kind, sym: ss[0], sub: ss[1],
		hues:  [2]uint8{mvHues[main], mvHues[(main+side)%7]},
		tilt:  mvUnit(r(2)),
		style: r(3) % 4,
		swirl: swirl,
	}
}

type tmDot struct {
	x, y, size, bright, tone float32
	next                     uint16
	mx, my, rim              float32
}

func newTMDot(x, y, size, bright, tone float32, next uint16) tmDot {
	rim := float32(0)
	if next == tmNone {
		rim = size
	}
	return tmDot{x: x, y: y, size: size, bright: bright, tone: tone, next: next, mx: x, my: y, rim: rim}
}

func tmRingNext(i, from, count int) uint16 {
	if i+1 < from+count {
		return uint16(i + 1)
	}
	return uint16(from)
}

func tmOrb(w, m int, x, y, rho, light, tone float32) tmDot {
	f := mvSqrt((float32(w) + 0.5) / float32(max(1, m)))
	a := float32(w) * tmGolden
	dx, dy := rho*f*mvCos(a), rho*f*mvSin(a)
	rim := float32(0)
	if w == 0 {
		rim = 1.2 * rho
	}
	return tmDot{x: x + dx, y: y + dy, size: rho * 0.3, bright: light, tone: tone, next: tmNone, mx: x, my: y, rim: rim}
}

func tmShape(e *tmElement, i int, ph float32) tmDot {
	switch e.kind {
	case tmOrbs:
		k := max(1, int(e.sym))
		kf := float32(k)
		if i < 60 {
			return tmOrb(i, 60, 0, 0, 0.1*(1+0.15*mvSin(3*ph)), 1.2, 0)
		}
		n, cnt, rad, base, inner := i-420, 540, float32(0.88), float32(0.08), false
		if i < 420 {
			n, cnt, rad, base, inner = i-60, 360, 0.5, 0.055, true
		}
		j, w := n%k, n/k
		way := float32(1)
		off, spin := float32(0), float32(0)
		if inner {
			way, off, spin = -1, 0.5, -ph
		}
		wave := 0.5 + 0.5*mvSin(2*ph*way-mvTau*2*float32(j)/kf)
		a := mvTau*(float32(j)+off+e.tilt)/kf + spin
		rho := base * (0.7 + 0.6*wave)
		return tmOrb(w, (cnt+k-1)/k, rad*mvCos(a), rad*mvSin(a), rho, 0.75+0.35*wave, rad)
	case tmPetals:
		n := float32(max(uint32(1), e.sym))
		turn := e.tilt * mvTau / n
		open := 0.5 + 0.5*mvSin(ph)
		if i < 880 {
			from, cnt, outer := 640, 240, false
			if i < 640 {
				from, cnt, outer = 0, 640, true
			}
			th := mvTau * float32(i-from) / float32(cnt)
			c := mvCos(n * th * 0.5)
			var r, a float32
			if outer {
				r0 := 0.16 + 0.06*mvSin(2*ph+1)
				r = r0 + (1-r0)*mvMix(c*c, mvAbs(c), open)
				a = th + turn
			} else {
				r = 0.1 + 0.42*mvMix(mvAbs(c), c*c, open)
				a = th + turn + mvTau/(2*n) - ph
			}
			tip := mvSmooth(0.8, 1.0, mvAbs(c))
			return newTMDot(r*mvCos(a), r*mvSin(a), 0, 0.75+0.6*tip, r, tmRingNext(i, from, cnt))
		}
		th := mvTau * float32(i-880) / 80.0
		r := 0.08 * (1 + 0.2*mvSin(3*ph))
		return newTMDot(r*mvCos(th), r*mvSin(th), 0, 1.1, 0, tmRingNext(i, 880, 80))
	case tmRays:
		m := max(1, int(e.sym))
		turn := e.tilt * mvTau / float32(m)
		if i < 120 {
			th := mvTau * float32(i) / 120.0
			r := 0.13 * (1 + 0.12*mvSin(3*ph))
			return newTMDot(r*mvCos(th), r*mvSin(th), 0, 0.9, 0, tmRingNext(i, 0, 120))
		}
		n := i - 120
		per := max(2, 840/m)
		j := min(m-1, n/per)
		w := n - j*per
		t := mvClamp(float32(w)/float32(per-1), 0, 1)
		wave := 0.5 + 0.5*mvSin(2*ph-mvTau*3*float32(j)/float32(m))
		long := float32(0.72)
		if j%2 == 0 {
			long = 1
		}
		r := mvMix(0.2, max(float32(0.26), long*(0.5+0.5*wave)), t)
		a := mvTau*float32(j)/float32(m) + turn
		tip := w+1 >= per
		if tip {
			return newTMDot(r*mvCos(a), r*mvSin(a), 0.03, 1.35, t, tmNone)
		}
		return newTMDot(r*mvCos(a), r*mvSin(a), 0, 0.6+0.3*t, t, uint16(i+1))
	case tmNest:
		radii := [4]float32{1.0, 0.76, 0.53, 0.3}
		counts := [4]int{330, 270, 210, 150}
		n := float32(max(uint32(3), e.sym))
		layer, from := 0, 0
		for layer < 3 && i >= from+counts[layer] {
			from += counts[layer]
			layer++
		}
		cnt := counts[layer]
		u := float32(i-from) / float32(cnt) * n
		side := mvFloor(u)
		f := u - side
		twist := 0.22*mvSin(ph) + 0.05
		rot := e.tilt*mvTau/n + float32(layer)*twist
		r := radii[layer] * (1 + 0.03*mvSin(2*ph-float32(layer)))
		a0, a1 := mvTau*side/n+rot, mvTau*(side+1)/n+rot
		corner := 1 - mvSmooth(0, 0.08, min(f, 1-f))
		return newTMDot(mvMix(r*mvCos(a0), r*mvCos(a1), f), mvMix(r*mvSin(a0), r*mvSin(a1), f), 0.022*corner, 0.75+0.6*corner, radii[layer], tmRingNext(i, from, cnt))
	case tmSpiral:
		const orbs = tmPoints / 5
		m, w := i/5, i%5
		f := (float32(m) + 0.5) / float32(orbs)
		r := 0.04 + 0.96*mvSqrt(f)
		offs := [3]float32{0, 0.004, -0.004}
		div := tmGolden + offs[min(e.sym, 2)] + 0.004*mvSin(ph)
		a := float32(m)*div + e.tilt*mvTau
		rho := 0.012 + 0.022*f
		var dx, dy float32
		if w != 0 {
			dx = 0.6 * rho * mvCos(a+mvTau*float32(w)/4.0)
			dy = 0.6 * rho * mvSin(a+mvTau*float32(w)/4.0)
		}
		wave := 0.5 + 0.5*mvSin(2*ph-mvTau*3*f)
		mx, my := r*mvCos(a), r*mvSin(a)
		rim := float32(0)
		if w == 0 {
			rim = rho
		}
		return tmDot{x: mx + dx, y: my + dy, size: rho * 0.45, bright: 0.7 + 0.45*wave, tone: r, next: tmNone, mx: mx, my: my, rim: rim}
	case tmRipple:
		if i < 120 {
			return tmOrb(i, 120, 0, 0, 0.07*(1+0.25*mvSin(3*ph)), 1.15, 0)
		}
		n := i - 120
		j, w := n/168, n%168
		flow := mvFract(float32(j)/5.0 + 3*ph/mvTau)
		rr := 0.12 + 0.88*flow
		th := mvTau*float32(w)/168.0 + e.tilt*mvTau
		wob := float32(0)
		if e.sym > 0 {
			wob = 0.045 * mvSin(float32(e.sym)*th+2*ph+float32(j)*1.7)
		}
		r := rr * (1 + wob)
		return newTMDot(r*mvCos(th), r*mvSin(th), 0, 4*flow*(1-flow), rr, tmRingNext(i, 120+j*168, 168))
	case tmRosette:
		p, q := float32(max(uint32(1), e.sym)), max(1, int(e.sub))
		per := tmPoints / q
		j := min(q-1, i/per)
		from := j * per
		th := mvTau * float32(i-from) / float32(per)
		wave := 0.16 + 0.1*mvSin(ph)
		slide := (float32(j) + 0.35*mvSin(ph+float32(j))) / float32(q)
		c := mvCos(p*th - mvTau*(slide+e.tilt))
		r := (1 + wave*c) / (1 + wave)
		tip := mvSmooth(0.7, 1.0, c)
		return newTMDot(r*mvCos(th), r*mvSin(th), 0, 0.72+0.6*tip, 0.5+0.5*c, tmRingNext(i, from, per))
	default: // Star
		n, m := max(3, int(e.sym)), max(1, int(e.sub))
		turn := e.tilt * mvTau / float32(n)
		corner := func(v int) (float32, float32) {
			r := 0.84 * (1 + 0.07*mvSin(2*ph-mvTau*2*float32(v)/float32(n)))
			a := mvTau*float32(v)/float32(n) + turn - ph
			return r * mvCos(a), r * mvSin(a)
		}
		if i < 660 {
			per := 660 / n
			j := min(n-1, i/per)
			w := i - j*per
			t := mvClamp(float32(w)/float32(per-1), 0, 1)
			ax, ay := corner(j)
			bx, by := corner((j + m) % n)
			near := 1 - mvSmooth(0, 0.12, min(t, 1-t))
			nxt := tmNone
			if w+1 < per {
				nxt = uint16(i + 1)
			}
			return newTMDot(mvMix(ax, bx, t), mvMix(ay, by, t), 0, 0.72+0.45*near, 0.4+0.5*near, nxt)
		}
		if i < 900 {
			per := 240 / n
			j, w := (i-660)/per, (i-660)%per
			if j < n {
				x, y := corner(j)
				return tmOrb(w, per, x, y, 0.055*(1+0.25*mvSin(3*ph-float32(j))), 1.15, 1.0)
			}
		}
		return tmOrb(i%60, 60, 0, 0, 0.08, 1.2, 0)
	}
}

func tmRestDot(i int, ph float32) tmDot {
	r := 0.48 * (1 + 0.03*mvSin(ph))
	if i < 720 {
		th := mvTau * float32(i) / 720.0
		return newTMDot(r*mvCos(th), r*mvSin(th), 0, 0.6, 0.3, tmRingNext(i, 0, 720))
	}
	w := i - 720
	a := mvTau * float32(w%8) / 8.0
	return tmOrb(w/8, 30, r*mvCos(a), r*mvSin(a), 0.035, 0.75, 0.3)
}

func tmFlight(a, b *tmDot, t float32, i int, next *tmElement, ph float32) (tmDot, bool) {
	arc := mvSin(mvTau * 0.5 * t)
	x, y := mvMix(a.x, b.x, t), mvMix(a.y, b.y, t)
	ln := max(float32(1e-3), mvSqrt(x*x+y*y))
	var mx, my float32
	switch next.style {
	case 0:
		f := float32(i) / float32(tmPoints)
		r, at := 0.12+0.7*f, mvTau*(2*f+next.tilt)+ph
		mx, my = r*mvCos(at), r*mvSin(at)
	case 1:
		mx, my = x*tmRing/ln, y*tmRing/ln
	case 2:
		mx, my = x*tmCore/ln, y*tmCore/ln
	default:
		sym := float32(max(uint32(3), min(uint32(12), next.sym)))
		r := 0.58 + 0.16*mvCos(sym*mvAtan2(y, x)+ph)
		mx, my = x*r/ln, y*r/ln
	}
	px, py := mvMix(x, mx, arc), mvMix(y, my, arc)
	c, s := mvCos(0.35*arc*next.swirl), mvSin(0.35*arc*next.swirl)
	loose := arc >= tmLoose
	ox, oy := mvMix(a.mx, b.mx, t), mvMix(a.my, b.my, t)
	if loose {
		ox, oy = px, py
	}
	sz := mvMix(a.size, b.size, t) * (1 - arc)
	if loose {
		sz = max(sz, tmBead*arc)
	}
	rim := float32(0)
	if !loose {
		rim = mvMix(a.rim, b.rim, t) * (1 - arc)
	}
	nxt := tmNone
	if !loose {
		if t < 0.5 {
			nxt = a.next
		} else {
			nxt = b.next
		}
	}
	return tmDot{
		x: px*c - py*s, y: px*s + py*c,
		mx: ox*c - oy*s, my: ox*s + oy*c,
		rim: rim, size: sz, bright: mvMix(a.bright, b.bright, t) + 0.25*arc,
		tone: mvMix(a.tone, b.tone, t), next: nxt,
	}, loose
}

func tmTri(x float32) float32 { return 1 - mvAbs(2*mvFract(x)-1) }

func tmMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 8 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/8.0)
	}
	return sum / 8.0
}

func tmFollow(v *float32, target, h, rise, fall float32) {
	rate := fall
	if target > *v {
		rate = rise
	}
	*v += (target - *v) * mvClamp(h*rate, 0, 1)
}

func tmWrap(x, period float32) float32 { return x - mvFloor(x/period)*period }

func tmEnc(d float32) uint16 { return uint16(mvClamp((d+8)*256, 0, 65534)) }
func tmDec(e uint16) float32 { return float32(e)*(1.0/256.0) - 8 }

type tmEcho struct {
	age, power, angle, reach float32
}

type tmSpark struct {
	at     uint16
	streak bool
	age    float32
	life   float32
	speed  float32
	seed   uint32
}

type tmPt struct {
	x, y, tx, ty, mx, my, rim, size float32
	next                            uint16
	tag                             uint8
	on                              bool
}

func tmStepOn(pts *[tmPoints]tmPt, i int, link2 float32) (int, bool) {
	p := &pts[i]
	n := int(p.next)
	if n >= tmPoints {
		return 0, false
	}
	q := &pts[n]
	if !q.on {
		return 0, false
	}
	dx, dy := q.x-p.x, q.y-p.y
	return n, dx*dx+dy*dy < link2
}

type tmStyle struct {
	hot, core, line, glow, bloom float32
	fill, dens, mist             float32
	glowInv, bloomInv            float32
	inks                         [3]uint8
}

func newTMStyle(zones [5]float32, shares [3]float32, inks [3]uint8) tmStyle {
	return tmStyle{
		hot: zones[0], core: zones[1], line: zones[2], glow: zones[3], bloom: zones[4],
		fill: shares[0], dens: shares[1], mist: shares[2],
		glowInv:  1 / max(float32(0.01), zones[3]-zones[2]),
		bloomInv: 1 / max(float32(0.01), zones[4]-zones[3]),
		inks:     inks,
	}
}

func (s *tmStyle) ink(d float32, col, row int) uint8 {
	if d < s.hot {
		return s.inks[0]
	}
	if d < s.core {
		return s.inks[1]
	}
	var share float32
	switch {
	case d < s.line:
		share = s.fill
	case d < s.glow:
		share = mvMix(s.dens, s.mist, (d-s.line)*s.glowInv)
	case d < s.bloom:
		share = s.mist * (s.bloom - d) * s.bloomInv
	default:
		return mvInkGround
	}
	if share > mvBayer(col, row) {
		return s.inks[2]
	}
	return mvInkGround
}

type tmGlowPass struct {
	rotC, rotS float32
	reach      float32
	mask, bits uint8
	link, size float32
	bias       float32
	stride     int
	hollow     bool
	only       uint8
}

type tmGlow struct {
	dist   []uint16
	tags   []uint8
	bw, bh int
	s, inv float32
	x0, x1 int
	y0, y1 int
}

func (g *tmGlow) segment(ax, ay, bx, by, size, reach, bias float32, hollow bool, tag uint8) {
	pad := size + reach
	i0 := max(0, int(mvFloor((min(ax, bx)-pad)*g.inv-0.5))+1)
	i1 := min(g.bw-1, int(mvFloor((max(ax, bx)+pad)*g.inv-0.5)))
	j0 := max(0, int(mvFloor((min(ay, by)-pad)*g.inv-0.5))+1)
	j1 := min(g.bh-1, int(mvFloor((max(ay, by)+pad)*g.inv-0.5)))
	if i0 > i1 || j0 > j1 {
		return
	}
	g.x0, g.x1 = min(g.x0, i0), max(g.x1, i1)
	g.y0, g.y1 = min(g.y0, j0), max(g.y1, j1)
	ex, ey := bx-ax, by-ay
	len2 := ex*ex + ey*ey
	invLen := float32(0)
	if len2 > 1e-6 {
		invLen = 1 / len2
	}
	pad2 := pad * pad
	for j := j0; j <= j1; j++ {
		py := (float32(j)+0.5)*g.s - ay
		rowOff := j * g.bw
		for i := i0; i <= i1; i++ {
			px := (float32(i)+0.5)*g.s - ax
			t := mvClamp((px*ex+py*ey)*invLen, 0, 1)
			dx, dy := px-t*ex, py-t*ey
			d2 := dx*dx + dy*dy
			if d2 >= pad2 {
				continue
			}
			k := rowOff + i
			room := tmDec(g.dist[k]) - bias
			held := room + size
			if held <= 0 || d2 >= held*held {
				continue
			}
			d := mvSqrt(d2) - size
			if hollow {
				if d < -room {
					continue
				}
				d = mvAbs(d)
			}
			ev := tmEnc(d + bias)
			if ev < g.dist[k] {
				g.dist[k] = ev
				g.tags[k] = tag
			}
		}
	}
}

func (g *tmGlow) shape(pts *[tmPoints]tmPt, px, py float32, pass *tmGlowPass) {
	mp := func(x, y float32) (float32, float32) {
		dx, dy := x-px, y-py
		return px + dx*pass.rotC - dy*pass.rotS, py + dx*pass.rotS + dy*pass.rotC
	}
	link2 := pass.link * pass.link
	stride := max(1, pass.stride)
	for i := range tmPoints {
		p := &pts[i]
		if !p.on || p.tag&pass.only != pass.only {
			continue
		}
		tag := (p.tag & pass.mask) | pass.bits
		if pass.hollow {
			if p.rim > 0 {
				cx, cy := mp(p.mx, p.my)
				g.segment(cx, cy, cx, cy, p.rim*pass.size, pass.reach, pass.bias, true, tag)
				continue
			}
			if p.size > 0 && p.next == tmNone {
				continue
			}
		}
		if i%stride != 0 {
			continue
		}
		ax, ay := mp(p.x, p.y)
		bx, by := ax, ay
		at := p
		for range stride {
			nxt := int(at.next)
			if nxt >= tmPoints || !pts[nxt].on {
				break
			}
			q := &pts[nxt]
			cx, cy := mp(q.x, q.y)
			dx, dy := cx-bx, cy-by
			if dx*dx+dy*dy >= link2 {
				break
			}
			bx, by, at = cx, cy, q
		}
		sz := float32(0)
		if !pass.hollow {
			sz = p.size * pass.size
		}
		g.segment(ax, ay, bx, by, sz, pass.reach, pass.bias, false, tag)
		if !pass.hollow && (p.tx != p.x || p.ty != p.y) {
			tx, ty := mp(p.tx, p.ty)
			g.segment(ax, ay, tx, ty, sz*tmTailSize, pass.reach, pass.bias, false, tag)
		}
	}
}

func (g *tmGlow) spread(far float32) {
	grow := int(far*g.inv) + 2
	i0, i1 := max(0, g.x0-grow), min(g.bw-1, g.x1+grow)
	j0, j1 := max(0, g.y0-grow), min(g.bh-1, g.y1+grow)
	if i0 > i1 || j0 > j1 {
		return
	}
	o := uint16(g.s * 256)
	dg := uint16(g.s * 362.04)
	w := g.bw
	take := func(k, from int, step uint16) {
		v := uint32(g.dist[from]) + uint32(step)
		if v > math.MaxUint16 {
			v = math.MaxUint16
		}
		c := uint16(v)
		if c < g.dist[k] {
			g.dist[k] = c
			g.tags[k] = g.tags[from]
		}
	}
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			k := j*w + i
			if i > i0 {
				take(k, k-1, o)
			}
			if j > j0 {
				take(k, k-w, o)
				if i > i0 {
					take(k, k-w-1, dg)
				}
				if i < i1 {
					take(k, k-w+1, dg)
				}
			}
		}
	}
	for j := j1; j >= j0; j-- {
		for i := i1; i >= i0; i-- {
			k := j*w + i
			if i < i1 {
				take(k, k+1, o)
			}
			if j < j1 {
				take(k, k+w, o)
				if i < i1 {
					take(k, k+w+1, dg)
				}
				if i > i0 {
					take(k, k+w-1, dg)
				}
			}
		}
	}
}

type tmColTap struct {
	i0, i1 int
	fx     float32
}

type transmuteEngine struct {
	bass, mid, treble, loud float32
	quiet                   float32
	waking                  bool
	breath, breathV         float32
	angle, kick, dir, back  float32
	ph, flow                float32
	sweep, sweepAt          float32
	since                   float32
	flashes                 uint32
	echoes                  [tmEchoes]tmEcho
	sparks                  [tmSparks]tmSpark
	due                     float32
	spawned                 uint32
	cur, next               tmElement
	morph                   float32
	n, count                uint32
	held                    float32
	seed                    uint32
	lit, crowd              float32
	frames                  uint32

	dist   [tmBufSize]uint16
	tags   [tmBufSize]uint8
	pts    [tmPoints]tmPt
	colMap []tmColTap
}

func newTransmuteEngine() musicVisEngine {
	const seed uint32 = 0x5452414e
	first := tmElementOf(seed, 0)
	dir := float32(-1)
	if mvHash(seed^0xd1)&1 == 0 {
		dir = 1
	}
	e := &transmuteEngine{
		quiet: 1, dir: dir, sweep: 1, since: 1,
		cur: first, next: first, morph: -1, seed: seed, crowd: tmFlashArea,
	}
	for i := range tmEchoes {
		e.echoes[i] = tmEcho{age: tmEchoLife, reach: tmEchoReach}
	}
	return e
}

func (e *transmuteEngine) resize(_, _ int) {}

func (e *transmuteEngine) scale() float32 {
	return (0.88 + 0.1*e.loud) * (1 + 0.2*e.breath)
}

func (e *transmuteEngine) room() float32 {
	return mvClamp(tmFlashArea/max(float32(1e-3), e.crowd), tmRoomLow, 1)
}

func (e *transmuteEngine) spawn() {
	n := e.spawned
	e.spawned++
	r := func(k uint32) float32 { return mvUnit(mvHash2(mvHash2(n, k), e.seed^0x5a1c)) }
	streak := n%2 == 1
	var sp tmSpark
	if streak {
		sp = tmSpark{at: tmNone, streak: true, life: 0.35 + 0.3*r(2), speed: 0.45 + 0.5*r(3), seed: mvHash2(n, e.seed)}
	} else {
		sp = tmSpark{at: uint16(r(1)*float32(tmPoints)) % tmPoints, life: 0.4 + 0.4*r(2), speed: 110 + 150*r(3)}
	}
	slot := int(n) % tmSparks
	for i := range tmSparks {
		if e.sparks[i].life <= 0 {
			slot = i
			break
		}
	}
	e.sparks[slot] = sp
}

func (e *transmuteEngine) dotAt(i int, morph, quiet float32) (tmDot, bool, bool) {
	a := tmShape(&e.cur, i, e.ph)
	d, loose, later := a, false, false
	if morph >= 0 {
		b := tmShape(&e.next, i, e.ph)
		var ord float32
		switch e.next.style {
		case 0:
			ord = float32(i) / float32(tmPoints)
		case 1:
			ord = mvAtan2(a.y+b.y, a.x+b.x)/mvTau + 0.5
		case 2:
			ord = mvClamp(mvSqrt(a.x*a.x+a.y*a.y), 0, 1)
		default:
			ord = 1 - mvClamp(mvSqrt(b.x*b.x+b.y*b.y), 0, 1)
		}
		stagger := tmStagger
		if e.next.style == 2 {
			stagger = tmStaggerOrb
		}
		t := mvSmooth(0, 1, (morph-ord*stagger)/(1-stagger))
		d, loose = tmFlight(&a, &b, t, i, &e.next, e.ph)
		later = t >= 0.5
	}
	if quiet > 0 {
		r := tmRestDot(i, e.ph)
		ord := mvAtan2(d.y+r.y, d.x+r.x)/mvTau + 0.5
		t := mvSmooth(0, 1, (quiet-ord*tmWakeStagger)/(1-tmWakeStagger))
		if t > 0 {
			el := e.cur
			el.style = 3
			var out bool
			d, out = tmFlight(&d, &r, t, i, &el, e.ph)
			loose = loose || out
		}
	}
	return d, loose, later
}

func (e *transmuteEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	dt := mvClamp(in.dt, 0, 0.1)

	// Step
	e.since = min(e.since+dt, float32(60))
	beat := in.beat && e.since >= tmGap-1e-4
	if e.morph >= 0 {
		e.morph += dt / tmMorphDur
		if e.morph >= 1 {
			e.cur, e.morph, e.count, e.held = e.next, -1, 0, 0
		}
	} else {
		e.held += dt
		if beat {
			e.count++
		}
	}
	if e.morph < 0 && (e.count >= tmBeats || e.held >= tmHold) {
		e.n++
		e.next = tmElementOf(e.seed, e.n)
		e.morph = 0
	}
	if beat {
		power := 0.6 + 0.4*mvClamp(in.loudness*tmPowerGain, 0, 1)
		e.sweep, e.since = 0, 0
		e.sweepAt = mvTau * mvUnit(mvHash2(e.seed, e.flashes))
		e.flashes++
		e.kick = mvClamp(e.kick+e.dir*tmKick*power, -tmKickMost, tmKickMost)
		reach := mvMix(tmEchoStart, tmEchoReach, e.room())
		for i := range tmEchoes {
			if e.echoes[i].age >= tmEchoLife {
				e.echoes[i] = tmEcho{age: 0, power: power, angle: e.angle, reach: reach}
				break
			}
		}
	} else {
		e.sweep = min(float32(1), e.sweep+dt/tmFlare)
	}

	bass := mvClamp(tmMean(in, 0, 0.12), 0, 1)
	mid := mvClamp(tmMean(in, 0.15, 0.5), 0, 1)
	treble := mvClamp(tmMean(in, 0.55, 1.0), 0, 1)
	loud := mvClamp(in.loudness, 0, 1)
	room := e.room()
	for left := dt; left > 0; {
		h := min(left, tmStep)
		left -= h
		tmFollow(&e.bass, bass, h, 30, 3)
		tmFollow(&e.mid, mid, h, 12, 2)
		tmFollow(&e.treble, treble, h, 30, 4)
		tmFollow(&e.loud, loud, h, 2, 0.7)
		tmFollow(&e.crowd, e.lit, h, tmCrowdRate, tmCrowdRate)
		e.breathV += (tmSpring*(e.bass-e.breath) - tmDamp*e.breathV) * h
		e.breath += e.breathV * h
		e.kick -= e.kick * h / tmKickTime
		omega := e.dir*(0.03+0.1*e.loud+0.25*e.mid) + e.kick
		e.angle += omega * room * h
		e.back -= e.dir * (0.02 + 0.05*e.loud + 0.2*e.mid) * room * h
	}
	e.angle, e.back = tmWrap(e.angle, mvTau), tmWrap(e.back, mvTau)
	e.ph = tmWrap(e.ph+dt*(0.15+0.35*e.loud), mvTau)
	e.flow = tmWrap(e.flow+dt*(0.02+0.03*e.loud), 1)
	for i := range tmEchoes {
		e.echoes[i].age = min(e.echoes[i].age+dt, tmEchoLife)
	}
	sound := in.playing && e.loud+e.bass+e.mid+e.treble > tmHush
	if sound {
		e.quiet = max(float32(0), e.quiet-dt/tmWake)
	} else {
		e.quiet = min(float32(1), e.quiet+dt/tmSleep)
	}
	e.waking = sound
	area := mvClamp(float32(cols*rows)/tmSparkField, 0.1, 1)
	if in.playing {
		e.due += (40*e.treble + 100*e.treble*e.treble) * area * dt
	}
	for e.due >= 1 {
		e.due--
		e.spawn()
	}
	for i := range tmSparks {
		if e.sparks[i].life > 0 {
			e.sparks[i].age += dt
			if e.sparks[i].age >= e.sparks[i].life {
				e.sparks[i].life = 0
			}
		}
	}

	// Place points
	w, h := float32(cols), float32(rows)
	cx, cy := w*0.5, h*0.5
	stR := max(float32(1), min(w, h)*0.36)
	size := stR * e.scale()
	ca, sa := mvCos(e.angle), mvSin(e.angle)
	qSmooth := mvSmooth(0, 1, e.quiet)
	run := 1 - (1-e.sweep)*(1-e.sweep)
	head := e.sweepAt + e.dir*mvTau*0.5*run*room
	narrow := mvClamp(tmFlashArea/max(float32(1e-3), e.crowd), 0.2, 1)
	halfArc := float32(0)
	if e.sweep < 1 {
		halfArc = tmArc * (1 - e.sweep*e.sweep) * narrow
	}
	morphThen := e.morph
	if e.morph >= 0 {
		morphThen = max(float32(0), e.morph-tmTail/tmMorphDur)
	}
	quietThen := max(float32(0), e.quiet-tmTail/tmSleep)
	if e.waking {
		quietThen = min(float32(1), e.quiet+tmTail/tmWake)
	}
	for i := range tmPoints {
		d, loose, later := e.dotAt(i, e.morph, e.quiet)
		el := &e.cur
		if later {
			el = &e.next
		}
		hidden := loose && mvHash(uint32(i)^0x9ea7)%tmPearls != 0
		tx, ty := d.x*ca-d.y*sa, d.x*sa+d.y*ca
		if loose && !hidden {
			prev, _, _ := e.dotAt(i, morphThen, quietThen)
			dx, dy := prev.x-d.x, prev.y-d.y
			cut := min(float32(1), tmTailMost*d.size/max(float32(1e-6), mvSqrt(dx*dx+dy*dy)))
			ex, ey := d.x+dx*cut, d.y+dy*cut
			tx, ty = ex*ca-ey*sa, ex*sa+ey*ca
		}
		huePick := el.hues[0]
		if tmTri(d.tone*0.8+e.flow+0.12*d.mx) > 0.5 {
			huePick = el.hues[1]
		}
		hueIdx := uint8(0)
		for hi, hv := range mvHues {
			if hv == huePick {
				hueIdx = uint8(hi)
				break
			}
		}
		jitter := 0.1 * d.my
		if d.size <= 0 {
			jitter += (mvUnit(mvHash(uint32(i))) - 0.5) * 0.12
		}
		lvl := d.bright*(0.65+0.45*e.loud)*(1-0.55*qSmooth) + jitter
		x, y := d.x*ca-d.y*sa, d.x*sa+d.y*ca
		ox, oy := d.mx*ca-d.my*sa, d.mx*sa+d.my*ca
		heat := uint8(2)
		if lvl < 0.45 {
			heat = 0
		} else if lvl < 1 || loose {
			heat = 1
		}
		if halfArc > 0 && !loose && ox*ox+oy*oy > tmHub*tmHub {
			off := tmWrap(mvAtan2(oy, ox)-head+mvTau*0.25, mvTau*0.5) - mvTau*0.25
			if mvAbs(off) < halfArc {
				heat = tmHeatFlash
			}
		}
		outerBit := uint8(0)
		if d.tone >= tmOuterTone {
			outerBit = tmOuter
		}
		e.pts[i] = tmPt{
			x: cx + x*size, y: cy + y*size,
			tx: cx + tx*size, ty: cy + ty*size,
			mx: cx + ox*size, my: cy + oy*size,
			rim: d.rim * size, size: d.size * size,
			next: d.next, tag: hueIdx | (heat << 3) | outerBit,
			on: d.bright > 0.16+0.08*d.my && !hidden,
		}
	}

	// Build glow distance field
	s := max(float32(1), max(w/192.0, h/128.0))
	inv := 1 / s
	bw := max(1, min(tmBufCols, int(w*inv)+1))
	bh := max(1, min(tmBufRows, int(h*inv)+1))
	nCells := bw * bh
	for i := range nCells {
		e.dist[i] = tmFar
	}

	u := mvClamp(stR/60.0, 0.5, 6.0)
	cw := max(0.6*s, 0.65*u)
	thin := mvClamp(tmCrowd/max(float32(1e-3), e.crowd), 0.55, 1.0)
	halo := 2.6 * u * (0.7 + 0.5*e.loud) * thin
	bloom := 5.0 * u * (0.6 + 0.6*e.bass) * thin
	wide := mvClamp((u-0.5)*2, 0, 1) * (1 - e.sweep)
	echoBias := 1.5 + 3.0*u

	var styles [128]tmStyle
	behind := mvClamp(2*(1-qSmooth), 0, 1)
	hot := max(0.5*cw, 0.55*s)
	for hi, hue := range mvHues {
		dim := mvInkDimOf(hue)
		at := func(heat, layer uint8) int { return hi | (int(heat) << 3) | (int(layer) << 5) }
		ln := cw + 0.3*u
		gl := ln + 0.6*halo
		styles[at(0, tmLayerMain)] = newTMStyle([5]float32{tmNoEdge, tmNoEdge, ln, gl, gl}, [3]float32{1, 0.35, 0}, [3]uint8{dim, dim, dim})
		ln = cw + 0.9*u
		gl = ln + halo
		styles[at(1, tmLayerMain)] = newTMStyle([5]float32{tmNoEdge, cw, ln, gl, gl + bloom}, [3]float32{1, 0.5, 0.2}, [3]uint8{hue, hue, dim})
		ln = cw + 1.3*u
		gl = ln + halo
		white := mvInkFG
		if in.light {
			white = hue
		}
		styles[at(2, tmLayerMain)] = newTMStyle([5]float32{hot, cw + 0.5*u, ln, gl, gl + bloom}, [3]float32{1, 0.6, 0.25}, [3]uint8{white, hue, dim})
		core := cw + (0.5+0.7*wide)*u
		ln = core + (0.8+0.5*wide)*u
		gl = ln + halo*(1+0.5*wide)
		wEdge := max(hot, cw+(0.2+0.6*wide)*u)
		styles[at(tmHeatFlash, tmLayerMain)] = newTMStyle([5]float32{wEdge, core, ln, gl, gl + bloom}, [3]float32{1, 0.65, 0.3}, [3]uint8{mvInkFG, hue, dim})

		ew := max(0.55*s, 0.45*u)
		edge := echoBias + ew
		styles[at(3, tmLayerEcho)] = newTMStyle([5]float32{tmNoEdge, edge, edge + 0.5*u, edge + 1.5*u, edge + 1.5*u}, [3]float32{1, 0.35, 0}, [3]uint8{hue, hue, dim})
		styles[at(2, tmLayerEcho)] = newTMStyle([5]float32{tmNoEdge, tmNoEdge, edge, edge + 0.9*u, edge + 0.9*u}, [3]float32{1, 0.3, 0}, [3]uint8{dim, dim, dim})
		styles[at(1, tmLayerEcho)] = newTMStyle([5]float32{tmNoEdge, tmNoEdge, edge, edge + 0.5*u, edge + 0.5*u}, [3]float32{0.6, 0.2, 0}, [3]uint8{dim, dim, dim})
		styles[at(0, tmLayerEcho)] = newTMStyle([5]float32{tmNoEdge, tmNoEdge, edge, edge, edge}, [3]float32{0.35, 0, 0}, [3]uint8{dim, dim, dim})

		bEdge := tmBackBias + max(0.5*s, 0.4*u)
		for ht := range uint8(4) {
			styles[at(ht, tmLayerBack)] = newTMStyle([5]float32{tmNoEdge, tmNoEdge, bEdge, bEdge + u, bEdge + u}, [3]float32{behind, 0.2 * behind, 0}, [3]uint8{dim, dim, dim})
		}
	}
	var far float32
	for i := range 128 {
		far = max(far, styles[i].bloom)
	}
	link := max(float32(4), 0.08*size)
	stride := int(mvClamp(mvFloor(40/max(float32(1), size)), 1, 4))

	glow := tmGlow{
		dist: e.dist[:nCells], tags: e.tags[:nCells],
		bw: bw, bh: bh, s: s, inv: inv,
		x0: math.MaxInt, x1: -1, y0: math.MaxInt, y1: -1,
	}
	if e.quiet < 0.95 {
		turn := e.back - e.angle
		p := tmGlowPass{
			rotC: tmBehind * mvCos(turn), rotS: tmBehind * mvSin(turn),
			reach: u + 1.2*s, mask: 31, bits: tmLayerBack << 5,
			link: link * tmBehind, size: tmBehind, bias: tmBackBias,
			stride: max(2, stride), hollow: true,
		}
		glow.shape(&e.pts, cx, cy, &p)
	}
	for i := range tmEchoes {
		ec := &e.echoes[i]
		if ec.age >= tmEchoLife {
			continue
		}
		f := ec.age / tmEchoLife
		lvl := uint8(mvClamp((1-f)*4.6*ec.power, 0, 3))
		grow := tmEchoStart + (ec.reach-tmEchoStart)*f
		turn := ec.angle - e.angle
		p := tmGlowPass{
			rotC: grow * mvCos(turn), rotS: grow * mvSin(turn),
			reach: u + 1.2*s, mask: 7, bits: (lvl << 3) | (tmLayerEcho << 5),
			link: link * grow, size: grow, bias: echoBias,
			stride: max(2, stride), hollow: true, only: tmOuter,
		}
		glow.shape(&e.pts, cx, cy, &p)
	}
	mainPass := tmGlowPass{
		rotC: 1, rotS: 0, reach: cw + 2.4*u + 1.2*s,
		mask: 31, bits: tmLayerMain << 5, link: link, size: 1, stride: stride,
	}
	glow.shape(&e.pts, cx, cy, &mainPass)
	glow.spread(far)

	// Shade canvas with change budget guard
	if cap(e.colMap) < cols {
		e.colMap = make([]tmColTap, cols)
	} else {
		e.colMap = e.colMap[:cols]
	}
	for col := range cols {
		uf := (float32(col)+0.5)*inv - 0.5
		i0 := min(bw-1, int(max(float32(0), mvFloor(uf))))
		e.colMap[col] = tmColTap{i0: i0, i1: min(bw-1, i0+1), fx: mvClamp(uf-float32(i0), 0, 1)}
	}
	cut := tmEnc(far + 0.01)
	rowTap := func(row int) (int, int, float32) {
		vf := (float32(row)+0.5)*inv - 0.5
		j0 := min(bh-1, int(max(float32(0), mvFloor(vf))))
		return j0 * bw, min(bh-1, j0+1) * bw, mvClamp(vf-float32(j0), 0, 1)
	}
	shadeCell := func(r0, r1 int, fy float32, row, col int) (uint8, uint8) {
		ct := e.colMap[col]
		a, b, c, d := e.dist[r0+ct.i0], e.dist[r0+ct.i1], e.dist[r1+ct.i0], e.dist[r1+ct.i1]
		m := min(min(a, b), min(c, d))
		if m >= cut {
			return mvInkGround, 0
		}
		var tag uint8
		switch m {
		case a:
			tag = e.tags[r0+ct.i0]
		case b:
			tag = e.tags[r0+ct.i1]
		case c:
			tag = e.tags[r1+ct.i0]
		default:
			tag = e.tags[r1+ct.i1]
		}
		near := mvMix(mvMix(tmDec(a), tmDec(b), ct.fx), mvMix(tmDec(c), tmDec(d), ct.fx), fy)
		return styles[tag&127].ink(near, col, row), tag
	}

	cells := canvas.cells
	seen, moved := 0, 0
	for row := 0; row < rows; row += 3 {
		r0, r1, fy := rowTap(row)
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			seen++
			if ink, _ := shadeCell(r0, r1, fy, row, col); ink != line[col] {
				moved++
			}
		}
	}
	keep := float32(1)
	if float32(moved) > tmAim*tmBudget*float32(seen) {
		keep = tmAim * tmBudget * float32(seen) / float32(moved)
	}
	left := int(tmBudget * float32(cols*rows))
	e.frames++

	mainCnt := 0
	for row := range rows {
		r0, r1, fy := rowTap(row)
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			ink, tag := shadeCell(r0, r1, fy, row, col)
			if ink != line[col] {
				if left == 0 || (keep < 1 && mvUnit(mvHash2(uint32(row*cols+col), e.frames)) >= keep) {
					continue
				}
				left--
			}
			line[col] = ink
			if ink != mvInkGround && tag>>5 == tmLayerMain {
				mainCnt++
			}
		}
	}
	e.lit = float32(mainCnt) / float32(cols*rows)

	// Draw treble sparks (beads & streaks)
	link2 := link * link
	for i := range tmSparks {
		sp := &e.sparks[i]
		if sp.life > 0 && sp.streak && sp.at == tmNone {
			bestI, bestD := 0, float32(-1)
			for k := range uint32(6) {
				idx := int(mvHash2(sp.seed, k)) % tmPoints
				p := &e.pts[idx]
				d := (p.x-cx)*(p.x-cx) + (p.y-cy)*(p.y-cy)
				if p.on && d > bestD {
					bestI, bestD = idx, d
				}
			}
			sp.at = uint16(bestI)
		}
	}
	for i := range tmSparks {
		sp := &e.sparks[i]
		if sp.life <= 0 {
			continue
		}
		gl := mvSin(mvTau * 0.5 * sp.age / sp.life)
		if gl < 0.15 {
			continue
		}
		at := int(sp.at) % tmPoints
		p := &e.pts[at]
		hue := mvHues[int(p.tag&7)%7]
		_, hasNext := tmStepOn(&e.pts, at, link2)
		if sp.streak || !hasNext {
			dx, dy := p.x-cx, p.y-cy
			ln := max(float32(0.5), mvSqrt(dx*dx+dy*dy))
			ux, uy := dx/ln, dy/ln
			out := sp.speed * sp.age * size
			tail := max(float32(1), min(out, 0.22*size*gl))
			hx, hy := p.x+ux*out, p.y+uy*out
			steps := max(1, int(tail))
			for k := steps; k >= 0; k-- {
				f := float32(k) / float32(steps)
				x, y := hx-ux*tail*f, hy-uy*tail*f
				ink := mvInkDimOf(hue)
				if k == 0 {
					ink = mvInkFG
				} else if f < 0.5 {
					ink = hue
				}
				wd := float32(0)
				if u > 1.2 && f < 0.5 {
					wd = 0.8
				}
				canvas.disc(int(mvFloor(x)), int(mvFloor(y)), wd, ink)
			}
		} else {
			travel := max(float32(0), sp.speed*sp.age)
			cur := at
			var ring [10]int
			for ri := range 10 {
				ring[ri] = cur
			}
			cnt := 0
			for range int(travel) {
				nxt, ok := tmStepOn(&e.pts, cur, link2)
				if !ok {
					break
				}
				cnt++
				ring[cnt%10] = nxt
				cur = nxt
			}
			hp := &e.pts[cur]
			hx, hy := hp.x, hp.y
			if nxt, ok := tmStepOn(&e.pts, cur, link2); ok {
				ft := mvFract(travel)
				hx, hy = mvMix(hp.x, e.pts[nxt].x, ft), mvMix(hp.y, e.pts[nxt].y, ft)
			}
			back := func(j int) int { return ring[(cnt+10-min(j, cnt))%10] }
			for k, ti := range [3]int{back(3), back(6), back(9)} {
				col, row := int(mvFloor(e.pts[ti].x)), int(mvFloor(e.pts[ti].y))
				if canvas.get(col, row) != mvInkFG {
					if k < 2 {
						canvas.set(col, row, hue)
					} else {
						canvas.set(col, row, mvInkDimOf(hue))
					}
				}
			}
			canvas.disc(int(mvFloor(hx)), int(mvFloor(hy)), max(float32(0.5), 1.2*u*gl), mvInkFG)
		}
	}
}

func newTransmuteDriver() visModeDriver {
	return newMusicVisDriver(newTransmuteEngine)()
}
