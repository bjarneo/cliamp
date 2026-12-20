package ui

// SmokeChasers implements the classic Winamp smoke-style visualizer ported
// from Music: up to 6 bright chasers racing on looping Lissajous paths leaving
// smoke advected around shifting vortices and stream-function swirls with
// bicubic advection, beat solar flares, a mid-driven crisp wave, and sparkles.

const (
	scBufW         = 192
	scBufH         = 128
	scPadW         = scBufW + 4
	scPadCells     = scPadW * (scBufH + 4)
	scNode         = 4
	scNodesW       = scBufW/scNode + 2
	scNodesH       = scBufH/scNode + 2
	scChasers      = 6
	scVortices     = 4
	scSwirls       = 4
	scGap          = float32(1.0 / 3.0)
	scGrow         = float32(0.1)
	scFlowTime     = float32(32.0)
	scFlowBlend    = float32(5.0)
	scGradTime     = float32(37.0)
	scDissolve     = float32(2.5)
	scStep         = float32(1.0 / 60.0)
	scFull         = float32(65535.0)
	scFade         = float32(0.36)
	scFadeDim      = float32(0.035)
	scLit          = float32(0.03)
	scFadeFilled   = float32(4.0)
	scSparkleRate  = float32(0.007)
	scSparksMax    = 400
	scSparkleCells = float32(108000.0)
	scWarm         = float32(0.38)
	scCool         = float32(2.5)
	scSpread       = float32(0.0015)
	scBend         = float32(0.45)
	scBreath       = float32(0.15)
	scClockWrap    = float32(4096.0)
	scRing         = float32(0.35)
	scBassGain     = float32(1.2)
	scMidGain      = float32(1.3)
	scTrebleGain   = float32(1.6)
	scBendGain     = float32(1.4)
	scRise         = float32(14.0)
	scFall         = float32(4.0)
	scStiff        = float32(110.0)
	scDamp         = float32(10.0)
	scCrowd        = float32(0.12)
	scCrowdStep    = float32(0.07)
	scWaveFeed     = float32(0.25)
	scWaveKick     = float32(0.55)
	scWaveRest     = float32(0.22)
	scSolid        = float32(0.3)
	scBassRise     = float32(18.0)
	scBassFall     = float32(3.0)
	scHitGain      = float32(2.5)
	scMeanRate     = float32(2.0)
	scKickRise     = float32(40.0)
	scKickFall     = float32(9.0)
	scLoudGain     = float32(1.2)
	scLoudRise     = float32(4.0)
	scLoudFall     = float32(1.5)
	scOpenGain     = float32(1.15)
	scShowRate     = float32(1.5)
	scHideRate     = float32(0.8)
	scMorphRate    = float32(0.8)
	scQuietFade    = float32(0.2)
	scFadeLoud     = float32(0.25)
	scRestGlow     = float32(0.35)
	scHotGlow      = float32(0.6)
	scWaveLoud     = float32(0.12)
	scDotted       = float32(0.45)
	scFillMids     = float32(0.05)
	scTopMids      = float32(0.8)
	scTwinkle      = float32(12.0)
	scBaseRows     = float32(150.0)
)

var (
	scSwirlWaves = [scSwirls][4]float32{
		{1.15, 0.4, 0.26, 0.55},
		{0.8, 2.1, 0.2, -0.75},
		{0.55, 3.6, 0.15, 0.95},
		{0.38, 5.1, 0.11, -1.2},
	}
	scGroups     = [5]float32{0.12, 0.2, 0.29, 0.39, 0.5}
	scDriftSpeed = [4]float32{0.11, 0.17, 0.13, 0.07}
	scBendSize   = [4]float32{0.16, 0.13, 0.1, 0.07}
	scRatios     = [8][2]float32{{1, 2}, {2, 3}, {1, 3}, {3, 2}, {3, 4}, {2, 1}, {1, 1}, {4, 3}}
	scHarmonics  = [4]float32{2, 3, 5, 8}
	scWaveSpeed  = [4]float32{0.8, -1.3, 2.1, -3.4}

	scGradients = [7]struct {
		dark  []uint8
		light []uint8
	}{
		{[]uint8{mvInkGround, mvInkRedDim, mvInkOrange, mvInkFG}, []uint8{mvInkGround, mvInkOrangeDim, mvInkRed, mvInkFG}},
		{[]uint8{mvInkGround, mvInkBlueDim, mvInkBlue, mvInkFG}, []uint8{mvInkGround, mvInkBlueDim, mvInkBlue, mvInkFG}},
		{[]uint8{mvInkGround, mvInkDim, mvInkMid, mvInkLit, mvInkHover, mvInkCrest}, []uint8{mvInkGround, mvInkDim, mvInkMid, mvInkLit, mvInkHover, mvInkCrest}},
		{[]uint8{mvInkGround, mvInkGreenDim, mvInkGreen, mvInkCrest}, []uint8{mvInkGround, mvInkGreenDim, mvInkGreen, mvInkFG}},
		{[]uint8{mvInkGround, mvInkMagentaDim, mvInkRed, mvInkFG}, []uint8{mvInkGround, mvInkMagentaDim, mvInkRed, mvInkFG}},
		{[]uint8{mvInkGround, mvInkGreenDim, mvInkCyan, mvInkFG}, []uint8{mvInkGround, mvInkGreenDim, mvInkCyan, mvInkFG}},
		{[]uint8{mvInkGround, mvInkBlueDim, mvInkMagenta, mvInkFG}, []uint8{mvInkGround, mvInkBlueDim, mvInkMagenta, mvInkFG}},
	}
)

func scExpNeg(x float32) float32 {
	if x <= 0 {
		return 1
	}
	if x >= 24 {
		return 0
	}
	return mvExp(-x)
}

func scWrap(a float32) float32 { return a - mvTau*mvFloor(a/mvTau) }

func scFollow(now, target, dt, rise, fall float32) float32 {
	rate := fall
	if target > now {
		rate = rise
	}
	return now + (target-now)*mvClamp(dt*rate, 0, 1)
}

type scVortex struct {
	x, y, size, turn, pull float32
}

type scFlow struct {
	zoom, spin, ring, stir float32
	vortices               [scVortices]scVortex
}

func scMixFlow(a, b *scFlow, t float32) scFlow {
	out := scFlow{
		zoom: mvMix(a.zoom, b.zoom, t),
		spin: mvMix(a.spin, b.spin, t),
		ring: mvMix(a.ring, b.ring, t),
		stir: mvMix(a.stir, b.stir, t),
	}
	for i := range scVortices {
		p, q := a.vortices[i], b.vortices[i]
		out.vortices[i] = scVortex{
			x:    mvMix(p.x, q.x, t),
			y:    mvMix(p.y, q.y, t),
			size: mvMix(p.size, q.size, t),
			turn: mvMix(p.turn, q.turn, t),
			pull: mvMix(p.pull, q.pull, t),
		}
	}
	return out
}

func scFlowOf(seed, idx uint32) scFlow {
	walk := 1 + 2*((seed>>9)&1)
	kind := ((seed >> 5) + idx*walk) % 4
	h := mvHash2(seed^0x51ab, idx)
	r := func(k uint32) float32 { return mvUnit(mvHash2(h, k)) }
	way := float32(-1)
	if h&1 == 0 {
		way = 1
	}
	fl := scFlow{stir: 0.8 + 0.5*r(5)}
	switch kind {
	case 0: // Bloom
		fl.zoom, fl.spin, fl.ring = 0.36+0.14*r(1), way*(0.15+0.15*r(2)), 1
		start := mvTau * r(3)
		for k := range uint32(3) {
			a := start + mvTau*float32(k)/3.0
			turn := way * (2.4 + r(10+k))
			if k%2 == 1 {
				turn = -turn
			}
			fl.vortices[k] = scVortex{x: 0.5 * mvCos(a), y: 0.55 * mvSin(a), size: 0.38 + 0.14*r(20+k), turn: turn, pull: 0.12 * mvAbs(turn)}
		}
	case 1: // Drain
		fl.zoom, fl.spin, fl.ring = -(0.22 + 0.08*r(1)), way*(0.6+0.3*r(2)), 0
		start := mvTau * r(3)
		for k := range uint32(2) {
			a := start + mvTau*float32(k)/2.0
			turn := way * (2.0 + 0.8*r(10+k))
			fl.vortices[k] = scVortex{x: 0.62 * mvCos(a), y: 0.6 * mvSin(a), size: 0.3 + 0.1*r(20+k), turn: turn, pull: 0.2 * mvAbs(turn)}
		}
	case 2: // Pair
		fl.zoom = 0.22 + 0.1*r(1)
		if r(4) < 0.5 {
			fl.ring = 1
		}
		tilt := 0.2*r(3) - 0.1
		for k := range uint32(2) {
			side := float32(1)
			if k == 0 {
				side = -1
			}
			turn := side * way * (3.0 + r(10+k))
			fl.vortices[k] = scVortex{x: side * 0.48, y: side * tilt, size: 0.42 + 0.15*r(20+k), turn: turn, pull: 0.08 * mvAbs(turn)}
		}
	default: // Grid of 4
		fl.zoom, fl.spin, fl.ring = 0.26+0.1*r(1), way*0.1*r(2), 1
		for k := range uint32(4) {
			sx, sy := float32(1), float32(1)
			if k%2 == 0 {
				sx = -1
			}
			if k < 2 {
				sy = -1
			}
			turn := sx * sy * way * (2.4 + 0.8*r(10+k))
			fl.vortices[k] = scVortex{
				x: sx * (0.45 + 0.1*r(30+k)), y: sy * (0.45 + 0.1*r(40+k)),
				size: 0.36 + 0.1*r(20+k), turn: turn, pull: 0.1 * mvAbs(turn),
			}
		}
	}
	return fl
}

func scGradientOf(seed, idx uint32) int {
	n := len(scGradients)
	start := int(seed>>3) % n
	walk := 1 + int(seed>>11)%(n-1)
	return (start + int(idx)*walk) % n
}

func scTakesNew(dissolve float32, col, row int) bool {
	return dissolve >= 1 || dissolve > mvUnit(mvHash2(uint32(col), uint32(row)^0x5eed))
}

func scWeights(t float32) [4]float32 {
	t2 := t * t
	t3 := t2 * t
	return [4]float32{0.5 * (2*t2 - t - t3), 0.5 * (2 - 5*t2 + 3*t3), 0.5 * (t + 4*t2 - 3*t3), 0.5 * (t3 - t2)}
}

func scCubic(src []uint16, pw int, px, py float32) float32 {
	x0, y0 := int(px), int(py)
	wx := scWeights(px - float32(x0))
	wy := scWeights(py - float32(y0))
	base := (y0-1)*pw + x0 - 1
	var sum float32
	for r := range 4 {
		at := base + r*pw
		sum += wy[r] * (float32(src[at])*wx[0] + float32(src[at+1])*wx[1] + float32(src[at+2])*wx[2] + float32(src[at+3])*wx[3])
	}
	return sum
}

type scView struct {
	cx, cy, hx, hy, unit float32
}

func (v *scView) radius(frac, minR float32) float32 { return max(minR, frac*v.unit) }

type smokeChasersEngine struct {
	cols, rows int
	scale      float32
	bw, bh     int
	smoke      [scPadCells]uint16
	spare      [scPadCells]uint16
	nodes      [scNodesW * scNodesH][2]float32
	colAt      []int
	colPart    []float32

	bass, mid, treble, loud float32
	bands                   [4]float32
	swing, swingSpeed       float32
	kick, bassMean          float32

	phase   [scChasers][2]float32
	freq    [scChasers][2]float32
	reach   [scChasers][2]float32
	freqTo  [scChasers][2]float32
	reachTo [scChasers][2]float32
	count   int
	pres    [scChasers]float32
	last    [scChasers][2]float32
	placed  [scChasers]bool

	wave  [4]float32
	drift [4]float32
	roam  [2]float32
	swirl [scSwirls]float32

	flowFrom, flowTo scFlow
	flowBlend        float32
	flowAge          float32
	flowIndex        uint32

	gradFrom, gradTo int
	dissolve         float32
	gradAge          float32
	gradIndex        uint32

	flareAge   float32
	flareAt    [2]float32
	flareRays  uint32
	flareTurn  float32
	flareSize  float32
	flareLight float32
	flares     uint32
	sinceFlare float32

	clock  float32
	seed   uint32
	blank  bool
	filled float32
	light  bool
}

func newSmokeChasersEngine() musicVisEngine {
	const seed uint32 = 0x534d4f4b
	fl := scFlowOf(seed, 0)
	gr := scGradientOf(seed, 0)
	e := &smokeChasersEngine{
		scale: 1, bw: 1, bh: 1,
		count:    3 + int(seed%4),
		flowFrom: fl, flowTo: fl, flowBlend: 1,
		gradFrom: gr, gradTo: gr, dissolve: 1,
		flareAge: 1, flareRays: 8, flareSize: 1, flareLight: 1, sinceFlare: 60,
		seed: seed, blank: true,
	}
	e.pres[0] = 1
	for j := range scChasers {
		h := mvHash2(seed, uint32(j)+77)
		rt := scRatios[int(h)%len(scRatios)]
		base := 0.26 + 0.14*mvUnit(h^1)
		e.freqTo[j] = [2]float32{rt[0] * base * (0.97 + 0.06*mvUnit(h^2)), rt[1] * base}
		e.reachTo[j] = [2]float32{0.58 + 0.32*mvUnit(h^3), 0.55 + 0.33*mvUnit(h^4)}
	}
	e.freq, e.reach = e.freqTo, e.reachTo
	return e
}

func (e *smokeChasersEngine) resize(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	e.cols, e.rows = cols, rows
	s := max(float32(1), max(float32(cols)/float32(scBufW), float32(rows)/float32(scBufH)))
	up := func(x float32) int { return max(1, int(mvFloor(x-0.001))+1) }
	e.scale = s
	e.bw = min(scBufW, up(float32(cols)/s))
	e.bh = min(scBufH, up(float32(rows)/s))
	if cap(e.colAt) < cols {
		e.colAt = make([]int, cols)
		e.colPart = make([]float32, cols)
	} else {
		e.colAt = e.colAt[:cols]
		e.colPart = e.colPart[:cols]
	}
	for col := range cols {
		x := mvClamp((float32(col)+0.5)/s+1.5, 1, float32(e.bw)+1.999)
		e.colAt[col] = int(x)
		e.colPart[col] = x - mvFloor(x)
	}
	clear(e.smoke[:])
	clear(e.spare[:])
	e.blank, e.filled = true, 0
	clear(e.placed[:])
}

func (e *smokeChasersEngine) view() scView {
	s := e.scale
	hx, hy := float32(e.cols)*0.5/s, float32(e.rows)*0.5/s
	return scView{cx: hx - 0.5, cy: hy - 0.5, hx: hx, hy: hy, unit: max(float32(0.5), min(hx, hy))}
}

func (e *smokeChasersEngine) pace() float32 { return 0.3 + e.loud + 0.5*e.bass }

func (e *smokeChasersEngine) fade() float32 {
	return mvMix(scQuietFade, 1, mvSmooth(0, scFadeLoud, e.loud))
}

func (e *smokeChasersEngine) glow() float32 {
	return mvMix(scRestGlow, 1, mvSmooth(0.02, 0.3, e.loud))
}

func (e *smokeChasersEngine) flowNow() scFlow {
	return scMixFlow(&e.flowFrom, &e.flowTo, mvSmooth(0, 1, e.flowBlend))
}

func (e *smokeChasersEngine) chaserAt(j int, v *scView) [2]float32 {
	open := min(float32(1.1), 0.62+0.42*e.swing)
	return [2]float32{
		v.cx + v.hx*e.reach[j][0]*open*mvSin(e.phase[j][0]),
		v.cy + v.hy*e.reach[j][1]*open*mvSin(e.phase[j][1]),
	}
}

func (e *smokeChasersEngine) fire(v *scView) {
	h := mvHash2(e.seed^0xf1a2, e.flares)
	shown := 0
	for j := range scChasers {
		if e.pres[j] > 0.5 {
			shown++
		}
	}
	if (e.flares%3 == 0 && e.flowNow().ring < 0.5) || shown == 0 {
		e.flareAt = [2]float32{v.cx, v.cy}
	} else {
		pick := int(h>>4) % shown
		cnt := 0
		for j := range scChasers {
			if e.pres[j] > 0.5 {
				if cnt == pick {
					e.flareAt = e.chaserAt(j, v)
					break
				}
				cnt++
			}
		}
	}
	e.flareRays = 8 + h%9
	e.flareTurn = mvTau * mvUnit(h^3)
	e.flareSize = (0.24 + 0.2*e.bass) * v.unit
	e.flareLight = 0.9 + 0.1*e.loud
	e.flareAge = 0
	e.sinceFlare = 0
	e.flares++
}

func (e *smokeChasersEngine) planFlow(v *scView, pace float32) {
	fl := e.flowNow()
	var cores [scVortices][5]float32
	for k := range scVortices {
		vt := fl.vortices[k]
		kf := float32(k)
		dx := 0.1*mvSin(e.drift[0]+1.9*kf) + 0.06*mvSin(e.drift[1]+2.7*kf+1)
		dy := 0.1*mvSin(e.drift[2]+1.3*kf+2) + 0.06*mvSin(e.drift[3]+3.1*kf)
		r := max(float32(1), vt.size*v.unit)
		cores[k] = [5]float32{v.cx + (vt.x+dx)*v.hx, v.cy + (vt.y+dy)*v.hy, 1 / (r * r), vt.turn * pace, vt.pull * pace}
	}
	zoom := fl.zoom*pace + scBreath*e.swingSpeed
	spin := fl.spin * pace
	nw, nh := e.bw/scNode+2, e.bh/scNode+2
	var across [scNodesW][scSwirls][2]float32
	var down [scNodesH][scSwirls][2]float32
	var push [scSwirls][2]float32
	for k, w := range scSwirlWaves {
		size := mvTau / (w[0] * v.unit)
		kx, ky := size*mvCos(w[1]), size*mvSin(w[1])
		amp := fl.stir * pace * w[2] * v.unit / size
		push[k] = [2]float32{amp * ky, -amp * kx}
		for a := range nw {
			t := kx * float32(a*scNode)
			across[a][k] = [2]float32{mvCos(t), mvSin(t)}
		}
		for b := range nh {
			t := ky*float32(b*scNode) + e.swirl[k]
			down[b][k] = [2]float32{mvCos(t), mvSin(t)}
		}
	}
	for b := range nh {
		for a := range nw {
			x, y := float32(a*scNode), float32(b*scNode)
			dx, dy := x-v.cx, y-v.cy
			u, w := zoom*dx-spin*dy, zoom*dy+spin*dx
			for k := range scSwirls {
				c := across[a][k][0]*down[b][k][0] - across[a][k][1]*down[b][k][1]
				u += push[k][0] * c
				w += push[k][1] * c
			}
			for k := range scVortices {
				c := cores[k]
				ex, ey := x-c[0], y-c[1]
				g := 1 / (1 + (ex*ex+ey*ey)*c[2])
				g *= g
				u += (-ey*c[3] - ex*c[4]) * g
				w += (ex*c[3] - ey*c[4]) * g
			}
			e.nodes[b*scNodesW+a] = [2]float32{u, w}
		}
	}
}

func (e *smokeChasersEngine) advect(h float32, v *scView) {
	if e.blank {
		return
	}
	bw, bh := e.bw, e.bh
	pw := bw + 4
	fd := e.fade()
	decay := scExpNeg(scFade * fd * h)
	dim := scFadeDim * fd * (1 + scFadeFilled*mvSmooth(0.5, 0.7, e.filled)) * scFull * h
	lit := uint16(1966) // floor(scLit * scFull)
	warm, cool := scWarm*scFull, min(float32(0.5), scCool*fd*h)
	farX, farY := float32(bw)+1.999, float32(bh)+1.999
	inv := float32(1.0 / scNode)
	nw := bw/scNode + 2
	var line [scNodesW][2]float32
	count := 0
	for j := range bh {
		nb, ty := j/scNode, float32(j%scNode)*inv
		for a := range nw {
			p, q := e.nodes[nb*scNodesW+a], e.nodes[(nb+1)*scNodesW+a]
			line[a] = [2]float32{p[0] + (q[0]-p[0])*ty, p[1] + (q[1]-p[1])*ty}
		}
		y := float32(j + 2)
		outRow := (j+2)*pw + 2
		for i := range bw {
			na, tx := i/scNode, float32(i%scNode)*inv
			p, q := line[na], line[na+1]
			u := p[0] + (q[0]-p[0])*tx
			w := p[1] + (q[1]-p[1])*tx
			px := mvClamp(float32(i+2)-u*h, 1, farX)
			py := mvClamp(y-w*h, 1, farY)
			sv := scCubic(e.smoke[:], pw, px, py)
			val := uint16(mvClamp(sv*decay-dim-max(float32(0), sv-warm)*cool, 0, scFull))
			e.spare[outRow+i] = val
			if val > lit {
				count++
			}
		}
	}
	e.filled = float32(count) / float32(bw*bh)
	share := mvClamp(2*scSpread*fd*v.unit*v.unit*h, 0, 1)
	for j := 2; j < bh+2; j++ {
		row := j * pw
		for i := row + 2; i < row+2+bw; i++ {
			c := float32(e.spare[i])
			around := uint32(e.spare[i-1]) + uint32(e.spare[i+1]) + uint32(e.spare[i-pw]) + uint32(e.spare[i+pw])
			e.smoke[i] = uint16(c + (float32(around)*0.25-c)*share)
		}
	}
}

func (e *smokeChasersEngine) dab(x, y, radius, level float32) {
	r := max(float32(0.5), radius)
	if !(x > -r && y > -r && x < float32(e.bw)+r && y < float32(e.bh)+r) {
		return
	}
	pw := e.bw + 4
	i0, i1 := int(max(float32(0), x-r)), min(e.bw, int(x+r)+1)
	j0, j1 := int(max(float32(0), y-r)), min(e.bh, int(y+r)+1)
	inv := 1 / (r * r)
	lvl := mvClamp(level, 0, 1) * scFull
	e.blank = false
	for j := j0; j < j1; j++ {
		dy := float32(j) - y
		rowOff := (j + 2) * pw
		for i := i0; i < i1; i++ {
			dx := float32(i) - x
			q := 1 - (dx*dx+dy*dy)*inv
			if q > 0 {
				k := rowOff + i + 2
				v := uint16(lvl * q)
				if v > e.smoke[k] {
					e.smoke[k] = v
				}
			}
		}
	}
}

func (e *smokeChasersEngine) stroke(a, b [2]float32, radius, from, to float32) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	ln := mvSqrt(dx*dx + dy*dy)
	n := min(400, int(ln/max(float32(0.3), radius*0.6))+1)
	for k := 1; k <= n; k++ {
		t := float32(k) / float32(n)
		e.dab(a[0]+dx*t, a[1]+dy*t, radius, mvMix(from, to, t))
	}
}

func (e *smokeChasersEngine) bend(t float32) float32 {
	var sum float32
	for k := range 4 {
		sum += scBendSize[k] * e.bands[k] * mvSin(scHarmonics[k]*t+e.wave[k])
	}
	return sum
}

func (e *smokeChasersEngine) waveAt(t float32, ring bool, v *scView) [2]float32 {
	ox, oy := 0.22*v.hx*mvSin(e.roam[0]), 0.22*v.hy*mvSin(e.roam[1])
	if ring {
		a := mvTau * t
		r := scRing * v.unit * (1 + 0.5*e.swing) * (1 + e.bend(a))
		return [2]float32{v.cx + ox + r*mvCos(a), v.cy + oy + r*mvSin(a)}
	}
	u := 2*t - 1
	return [2]float32{v.cx + u*v.hx, v.cy + oy + v.hy*1.1*e.bend(u*mvTau*0.5)}
}

func (e *smokeChasersEngine) waveLight() float32 {
	return mvMix(scWaveRest, 0.3+0.7*e.mid, mvSmooth(0, scWaveLoud, e.loud))
}

func (e *smokeChasersEngine) feed(h float32, v *scView) {
	e.advect(h, v)
	pace := e.pace()
	glow := e.glow()
	radius := v.radius(0.02, 0.9)
	for j := range scChasers {
		lvl := e.pres[j] * glow
		e.phase[j][0] = scWrap(e.phase[j][0] + e.freq[j][0]*pace*h)
		e.phase[j][1] = scWrap(e.phase[j][1] + e.freq[j][1]*pace*h)
		at := e.chaserAt(j, v)
		if lvl > 0.02 {
			if e.placed[j] {
				e.stroke(e.last[j], at, radius, lvl, lvl)
			} else {
				e.dab(at[0], at[1], radius, lvl)
			}
		}
		e.last[j], e.placed[j] = at, true
	}
	wPace := 0.4 + 0.9*e.loud
	for k := range 4 {
		e.wave[k] = scWrap(e.wave[k] + scWaveSpeed[k]*wPace*h)
	}
	e.roam[0] = scWrap(e.roam[0] + 0.37*wPace*h)
	e.roam[1] = scWrap(e.roam[1] + 0.29*wPace*h)
	light := e.waveLight() * (scWaveFeed + scWaveKick*mvSmooth(0.2, 0.8, e.kick))
	ring := e.flowNow().ring
	wRad := v.radius(0.007, 0.75)
	for _, pair := range [2]struct {
		shown  float32
		isRing bool
	}{{ring, true}, {1 - ring, false}} {
		lvl := light * pair.shown
		if lvl < 0.02 {
			continue
		}
		ln := 2 * v.hx
		if pair.isRing {
			ln = mvTau * 1.6 * scRing * v.unit
		}
		n := max(16, min(900, int(ln/(wRad*0.7))))
		last := e.waveAt(0, pair.isRing, v)
		for k := 1; k <= n; k++ {
			at := e.waveAt(float32(k)/float32(n), pair.isRing, v)
			e.stroke(last, at, wRad, lvl, lvl)
			last = at
		}
	}
	// Grow flare
	age := e.flareAge
	if age <= scGrow+h {
		growFn := func(t float32) float32 {
			r := 1 - mvClamp(t/scGrow, 0, 1)
			return 1 - r*r
		}
		from, to := growFn(age), growFn(age+h)
		e.flareAge = age + h
		ox, oy := e.flareAt[0], e.flareAt[1]
		if age == 0 {
			e.dab(ox, oy, v.radius(0.06, 1.2), 1)
		}
		rRad := v.radius(0.014, 1.05)
		for k := range e.flareRays {
			hk := mvHash2(e.flares, k)
			a := e.flareTurn + mvTau*float32(k)/float32(e.flareRays) + 0.25*(mvUnit(hk)-0.5)
			reach := e.flareSize * (0.55 + 0.45*mvUnit(hk^9))
			c, s := mvCos(a), mvSin(a)
			r0, r1 := reach*from, reach*to
			e.stroke(
				[2]float32{ox + c*r0, oy + s*r0},
				[2]float32{ox + c*r1, oy + s*r1},
				rRad, e.flareLight*(1-0.45*from), e.flareLight*(1-0.45*to),
			)
		}
	}
}

func (e *smokeChasersEngine) inksOf(grad int) []uint8 {
	g := &scGradients[grad%len(scGradients)]
	if e.light {
		return g.light
	}
	return g.dark
}

func (e *smokeChasersEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.resize(cols, rows)
	e.light = in.light
	dt := mvClamp(in.dt, 0, 0.1)

	bass := mvClamp(in.bandRange(0, 0.12)*scBassGain, 0, 1)
	mid := mvClamp(in.bandRange(0.12, 0.5)*scMidGain, 0, 1)
	treble := mvClamp(in.bandRange(0.5, 1.0)*scTrebleGain, 0, 1)
	e.bass = scFollow(e.bass, bass, dt, scBassRise, scBassFall)
	hit := mvClamp((bass-e.bassMean)*scHitGain, 0, 1)
	e.bassMean = scFollow(e.bassMean, bass, dt, scMeanRate, scMeanRate)
	e.kick = scFollow(e.kick, hit, dt, scKickRise, scKickFall)
	e.mid = scFollow(e.mid, mid, dt, scRise, scFall)
	e.treble = scFollow(e.treble, treble, dt, scRise, scFall)
	e.loud = scFollow(e.loud, mvClamp(in.loudness*scLoudGain, 0, 1), dt, scLoudRise, scLoudFall)
	for k := range 4 {
		e.bands[k] = scFollow(e.bands[k], mvClamp(in.bandRange(scGroups[k], scGroups[k+1])*scBendGain, 0, 1), dt, scRise, scFall)
	}
	target := mvClamp(bass*scOpenGain, 0, 1)
	steps := min(12, int(mvFloor(dt*120))+1)
	part := dt / float32(steps)
	for range steps {
		e.swingSpeed += (scStiff*(target-e.swing) - scDamp*e.swingSpeed) * part
		e.swing += e.swingSpeed * part
	}
	for j := range scChasers {
		want := float32(0)
		if j == 0 || (j < e.count && e.loud > scCrowd+scCrowdStep*float32(j-1)) {
			want = 1
		}
		e.pres[j] = scFollow(e.pres[j], want, dt, scShowRate, scHideRate)
		for k := range 2 {
			e.freq[j][k] = scFollow(e.freq[j][k], e.freqTo[j][k], dt, scMorphRate, scMorphRate)
			e.reach[j][k] = scFollow(e.reach[j][k], e.reachTo[j][k], dt, scMorphRate, scMorphRate)
		}
	}
	e.clock += dt
	if e.clock >= scClockWrap {
		e.clock -= scClockWrap
	}
	for k := range 4 {
		e.drift[k] = scWrap(e.drift[k] + dt*scDriftSpeed[k])
	}
	stirPace := 0.35 + 0.9*e.loud
	for k := range scSwirls {
		e.swirl[k] = scWrap(e.swirl[k] + dt*scSwirlWaves[k][3]*stirPace)
	}
	e.flowAge += dt
	if e.flowAge >= scFlowTime {
		e.flowAge -= scFlowTime
		e.flowIndex++
		e.flowFrom = e.flowNow()
		e.flowTo = scFlowOf(e.seed, e.flowIndex)
		e.flowBlend = 0
	}
	e.flowBlend = min(float32(1), e.flowBlend+dt/scFlowBlend)
	e.gradAge += dt
	if e.gradAge >= scGradTime {
		e.gradAge -= scGradTime
		e.gradIndex++
	}
	wantGrad := scGradientOf(e.seed, e.gradIndex)
	if e.dissolve >= 1 && wantGrad != e.gradTo {
		e.gradFrom, e.gradTo, e.dissolve = e.gradTo, wantGrad, 0
	}
	e.dissolve = min(float32(1), e.dissolve+dt/scDissolve)
	e.sinceFlare = min(e.sinceFlare+dt, float32(60))
	view := e.view()
	if in.beat && e.sinceFlare >= scGap {
		e.fire(&view)
	}
	e.planFlow(&view, 0.35+0.65*e.loud)
	if dt > 0 {
		n := max(1, int(mvFloor(dt/scStep+0.8)))
		for range n {
			e.feed(dt/float32(n), &view)
		}
	}

	// Render smoke, sparkles, crisp wave, and chasers
	pw := e.bw + 4
	oldInks, newInks := e.inksOf(e.gradFrom), e.inksOf(e.gradTo)
	inksAt := func(col, row int) []uint8 {
		if scTakesNew(e.dissolve, col, row) {
			return newInks
		}
		return oldInks
	}
	s := e.scale
	sparkle := scSparkleRate * mvSmooth(0.12, 0.8, e.treble) * min(float32(1), scSparkleCells/float32(cols*rows))
	tick := uint32(e.clock*scTwinkle) ^ e.seed
	var sparks [scSparksMax][2]int
	spCount, spSeen := 0, 0
	farY := float32(e.bh) + 1.999
	cells := canvas.cells
	for row := range rows {
		py := mvClamp((float32(row)+0.5)/s+1.5, 1, farY)
		y0 := int(py)
		fy := py - float32(y0)
		up := e.smoke[y0*pw:]
		dn := e.smoke[(y0+1)*pw:]
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			x0, fx := e.colAt[col], e.colPart[col]
			a, b := float32(up[x0]), float32(up[x0+1])
			c, d := float32(dn[x0]), float32(dn[x0+1])
			topV := a + (b-a)*fx
			v := (topV + (c+(d-c)*fx-topV)*fy) * (1 / scFull)
			if v < 0.01 {
				line[col] = mvInkGround
				continue
			}
			inks := inksAt(col, row)
			steps := float32(len(inks) - 1)
			v = min(v, float32(1))
			p := v * (1 + scBend) / (v + scBend) * steps
			whole := int(p)
			at := whole
			if p-float32(whole) > mvBayer(col, row) {
				at++
			}
			line[col] = inks[min(at, len(inks)-1)]
			if sparkle > 0 && v > 0.15 && v < 0.9 && mvUnit(mvHash2(uint32(row*cols+col), tick)) < sparkle {
				if spCount < scSparksMax {
					sparks[spCount] = [2]int{col, row}
					spCount++
				} else {
					slot := int(mvHash2(uint32(spSeen), tick)) % (spSeen + 1)
					if slot < scSparksMax {
						sparks[slot] = [2]int{col, row}
					}
				}
				spSeen++
			}
		}
	}
	topAt := func(col, row int) uint8 {
		inks := inksAt(col, row)
		return inks[len(inks)-1]
	}
	arm := max(1, int(float32(rows)/scBaseRows))
	for i := range spCount {
		c, r := sparks[i][0], sparks[i][1]
		for d := 1; d <= arm; d++ {
			canvas.set(c-d, r, topAt(c-d, r))
			canvas.set(c+d, r, topAt(c+d, r))
			canvas.set(c, r-d, topAt(c, r-d))
			canvas.set(c, r+d, topAt(c, r+d))
		}
		canvas.set(c, r, topAt(c, r))
	}

	strong := mvSmooth(scFillMids, scSolid, e.mid)
	cover := mvSmooth(0, scWaveLoud, e.loud) * mvMix(scDotted, 1, strong)
	if cover > 0.02 {
		ring := e.flowNow().ring
		rise := mvSmooth(scSolid, scTopMids, e.mid)
		for _, pair := range [2]struct {
			shown  float32
			isRing bool
		}{{ring, true}, {1 - ring, false}} {
			lvl := cover * pair.shown
			if lvl < 0.02 {
				continue
			}
			ln := 2 * view.hx * s
			if pair.isRing {
				ln = mvTau * 1.6 * scRing * view.unit * s
			}
			n := max(16, min(4000, int(ln*1.6)))
			for k := 0; k <= n; k++ {
				p := e.waveAt(float32(k)/float32(n), pair.isRing, &view)
				col, row := int(mvFloor((p[0]+0.5)*s)), int(mvFloor((p[1]+0.5)*s))
				if lvl > mvBayer(col+(row>>3), row+(col>>3)) {
					inks := inksAt(col, row)
					at := float32(len(inks)-2) + 0.35*strong + 0.55*rise
					whole := int(at)
					step := whole
					if at-float32(whole) > mvBayer(col+3, row+5) {
						step++
					}
					canvas.set(col, row, inks[min(step, len(inks)-1)])
				}
			}
		}
	}

	hot := e.glow() > scHotGlow
	dot := (1.0 + 0.4*mvSmooth(0.02, 0.3, e.loud)) * max(float32(1), float32(rows)/scBaseRows)
	for j := range scChasers {
		if e.pres[j] < 0.3 {
			continue
		}
		at := e.chaserAt(j, &view)
		x, y := int(mvFloor((at[0]+0.5)*s)), int(mvFloor((at[1]+0.5)*s))
		rad := dot * e.pres[j]
		reach := int(rad) + 1
		r2 := rad * rad
		for dr := -reach; dr <= reach; dr++ {
			for dc := -reach; dc <= reach; dc++ {
				if float32(dc*dc+dr*dr) <= r2 {
					inks := inksAt(x+dc, y+dr)
					ink := inks[max(1, len(inks)-2)]
					if hot {
						ink = inks[len(inks)-1]
					}
					canvas.set(x+dc, y+dr, ink)
				}
			}
		}
	}
}

func newSmokeChasersDriver() visModeDriver {
	return newMusicVisDriver(newSmokeChasersEngine)()
}
