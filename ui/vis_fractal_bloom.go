package ui

// FractalBloom implements the Goom-style zooming IFS fractal visualizer ported
// from Music: a chaos-game point cloud burns into a feedback zoom buffer across
// 6 warp modes (wave, crystal ball, scrunch, amulet, water, hypercos) with a
// live sound contour, beat rings/waves, snare curl, and treble spark fringe.

const (
	fbBufW         = 192
	fbBufH         = 128
	fbBufSize      = fbBufW * fbBufH
	fbMaps         = 5
	fbPoints       = 6000
	fbWarmup       = 24
	fbFractalR     = float32(0.26)
	fbBloom        = float32(0.6)
	fbJitter       = float32(5.0)
	fbShakeNear    = float32(0.3)
	fbBigTurn      = float32(0.3)
	fbBigTurnRng   = float32(0.45)
	fbBigSwing     = float32(0.18)
	fbBigScale     = float32(0.6)
	fbBigScaleRng  = float32(0.14)
	fbBigMirror    = float32(0.05)
	fbBigReach     = float32(0.15)
	fbSmallScale   = float32(0.2)
	fbSmallScRng   = float32(0.14)
	fbMirror       = float32(0.3)
	fbMirrorRng    = float32(0.45)
	fbSmallReach   = float32(0.55)
	fbSmallRchRng  = float32(0.4)
	fbWobbleScale  = float32(0.03)
	fbWobbleMirror = float32(0.02)
	fbWobbleAngle  = float32(0.3)
	fbAngleSpread  = float32(0.8)
	fbWeightFloor  = float32(0.02)

	fbModeWave     = 0
	fbModeCrystal  = 1
	fbModeScrunch  = 2
	fbModeAmulet   = 3
	fbModeWater    = 4
	fbModeHypercos = 5
	fbModes        = 6

	fbBeatsPerMode = uint32(16)
	fbModeTime     = float32(20.0)
	fbBlendDur     = float32(2.0)
	fbGap          = float32(1.0 / 3.0)
	fbGapSlack     = float32(1e-4)
	fbSinceMost    = float32(60.0)
	fbBeatsPerTint = uint32(8)
	fbTintTime     = float32(1.5)

	fbRingOut    = float32(0.52)
	fbRingIn     = float32(0.95)
	fbBallRing   = float32(0.7)
	fbWaveOut    = float32(0.3)
	fbWaveIn     = float32(0.85)
	fbLineWidth  = 3
	fbFullView   = float32(24.0)
	fbGlowView   = float32(20.0)
	fbWaveSpan   = float32(4.5)
	fbWaveHeight = float32(0.4)
	fbLineRest   = float32(0.012)
	fbLineSwap   = uint32(8)
	fbLineSlot   = 2
	fbStream     = float32(100.0)
	fbStreamFull = float32(0.25)
	fbVoiceFrom  = float32(0.05)
	fbGlowFrom   = float32(60.0)
	fbStreamBase = float32(0.3)
	fbStreamRest = float32(1.5)
	fbStreamLoud = float32(3.0)
	fbShapeFall  = float32(6.0)

	fbZoomRest  = float32(0.4)
	fbZoomLoud  = float32(0.4)
	fbZoomBass  = float32(1.0)
	fbZoomBeat  = float32(1.0)
	fbSurgeFall = float32(3.5)
	fbFadeRest  = float32(2.0)
	fbFadeLoud  = float32(3.6)
	fbFadeGain  = float32(1.5)
	fbTick      = float32(1.0 / 120.0)
	fbTickSlack = float32(1e-6)
	fbSpring    = float32(160.0)
	fbDamp      = float32(12.0)
	fbKick      = float32(9.0)
	fbBloomGain = float32(0.8)
	fbCurl      = float32(1.0)
	fbCurlGain  = float32(2.5)
	fbCurlSpr   = float32(90.0)
	fbCurlDamp  = float32(9.0)
	fbMidsSlow  = float32(5.0)
	fbTwistRest = float32(0.08)
	fbTwistMids = float32(0.6)
	fbSpinRest  = float32(0.05)
	fbSpinLoud  = float32(0.25)
	fbRipRest   = float32(1.5)
	fbRipLoud   = float32(4.0)
	fbViewDrift = float32(0.06)

	fbBassPct    = 14
	fbGainBass   = float32(1.3)
	fbGainMids   = float32(1.5)
	fbGainTreble = float32(1.8)
	fbFallBass   = float32(4.0)
	fbFallMids   = float32(2.5)
	fbFallTreble = float32(4.0)
	fbLoudRate   = float32(3.0)

	fbPaceRest  = float32(0.35)
	fbPaceLoud  = float32(0.65)
	fbWaveDepth = float32(0.7)
	fbWaveFreq  = float32(11.0)
	fbBallMid   = float32(1.8)
	fbBallFall  = float32(1.7)
	fbSqueeze   = float32(0.6)
	fbSqueezeGr = float32(1.6)
	fbSqueezeCl = float32(0.3)
	fbLobe      = float32(0.8)
	fbLobeCurl  = float32(0.9)
	fbWaterZoom = float32(0.6)
	fbGridZoom  = float32(0.45)
	fbCoreMin   = float32(0.1)
	fbCoreFrom  = float32(0.2)
	fbCoreTo    = float32(0.85)
	fbFlowStep  = float32(1.0 / 60.0)
	fbFlowSteps = 3
	fbSwirl     = float32(0.7)
	fbSwirlMids = float32(0.6)
	fbGridFreq  = float32(6.0)
	fbGridRange = float32(2.0)

	fbBaseRest   = float32(70.0)
	fbBaseLoud   = float32(40.0)
	fbBaseTreble = float32(20.0)
	fbCapRest    = float32(100.0)
	fbTrailCap   = float32(180.0)
	fbCapLoud    = float32(1.2)
	fbCapTreble  = float32(0.4)
	fbAddRest    = float32(2.0)
	fbAddLoud    = float32(3.0)
	fbAddTreble  = float32(5.0)
	fbGlowRest   = float32(0.2)
	fbGlowLoud   = float32(0.9)
	fbGlowTreble = float32(0.4)
	fbSpark      = float32(70.0)
	fbBurnFrom   = float32(0.55)
	fbBurnGain   = float32(1.2)
	fbBurnMost   = float32(0.5)
	fbEase       = float32(5.0)
	fbFaint      = float32(40.0)
	fbDust       = float32(48.0)
	fbHaze       = float32(80.0)
	fbHazeEdge   = float32(14.0)
)

var (
	fbTurns     = [4]float32{-2, -1, 1, 2}
	fbSpecParts = [5]float32{0, 0.12, 0.35, 0.6, 1.0}
	fbLineBend  = [4]float32{0.14, 0.09, 0.06, 0.04}
	fbLineFreq  = [4]float32{3, 7, 12, 19}
	fbSurgeGain = [fbModes]float32{0.5, 0.8, 1.0, 0.4, 0.75, 1.0}
	fbDriftSpd  = [4]float32{0.21, 0.13, 0.17, 0.11}

	fbPalettes = [8][4]uint8{
		{2, 7, 5, 3},
		{5, 6, 7, 0},
		{3, 1, 2, 6},
		{4, 5, 3, 7},
		{7, 1, 6, 5},
		{0, 2, 5, 7},
		{6, 5, 4, 2},
		{1, 3, 7, 4},
	}
)

func fbFade(x float32) float32 {
	return mvExp(-mvClamp(x, 0, 20))
}

func fbWrap(x float32) float32 {
	if x >= mvTau {
		return x - mvTau
	}
	if x < 0 {
		return x + mvTau
	}
	return x
}

func fbPartLevel(in *musicVisInput, k int) float32 {
	from, to := fbSpecParts[k], fbSpecParts[k+1]
	var sum float32
	for j := range 6 {
		sum += in.levelAt(from + (to-from)*(float32(j)+0.5)/6.0)
	}
	return sum / 6.0
}

func fbOrder(seed uint32) [fbModes]int {
	ord := [fbModes]int{0, 1, 2, 3, 4, 5}
	for i := fbModes - 1; i >= 1; i-- {
		j := int(mvHash2(seed^0x0de5, uint32(i))) % (i + 1)
		ord[i], ord[j] = ord[j], ord[i]
	}
	return ord
}

func fbWayOf(seed uint32, turn int) float32 {
	if mvUnit(mvHash2(seed^0x0a1d, uint32(turn))) < 0.2 {
		return -1
	}
	return 1
}

func fbPalette(seed uint32) [4]uint8 {
	return fbPalettes[int(seed>>12)%len(fbPalettes)]
}

func fbRings(m int) bool {
	return m == fbModeWave || m == fbModeCrystal || m == fbModeAmulet || m == fbModeHypercos
}

func fbReachOf(ring bool, m int, way float32) float32 {
	if ring {
		if way > 0 {
			return fbRingOut
		}
		if m == fbModeCrystal {
			return fbBallRing
		}
		return fbRingIn
	}
	if way > 0 {
		return fbWaveOut
	}
	return fbWaveIn
}

func fbGridOf(seed uint32) [2]float32 {
	return [2]float32{
		fbGridFreq + fbGridRange*mvUnit(seed^0x78),
		fbGridFreq + fbGridRange*mvUnit(seed^0x77),
	}
}

func fbGrain(col, row int) float32 {
	return mvUnit(uint32(col)*0x9e3779b9 ^ uint32(row))
}

func fbShake(bits uint32) float32 {
	r := float32(bits&0xffff)/65536.0 - 0.5
	return 4 * r * mvAbs(r)
}

func fbPickTap(lights [4]float32, d float32) int {
	goal := d * (lights[0] + lights[1] + lights[2] + lights[3])
	k := 0
	sum := lights[0]
	for k < 3 && sum <= goal {
		k++
		sum += lights[k]
	}
	return k
}

func fbStep(t, d float32) int {
	whole := mvFloor(t)
	s := int(whole)
	if mvSmooth(0.25, 0.75, t-whole) > d {
		s++
	}
	return s
}

func fbShade(hue uint8, v float32, col, row int) uint8 {
	d := mvBayer(col, row)
	if hue == 0 {
		ramp := [6]uint8{mvInkGround, mvInkDim, mvInkMid, mvInkLit, mvInkHover, mvInkCrest}
		return ramp[min(5, fbStep(v*(5.0/255.0), d))]
	}
	full := mvInkRed + hue - 1
	switch fbStep(v*(3.0/255.0), d) {
	case 0:
		return mvInkGround
	case 1:
		if mvSmooth(fbHaze-fbHazeEdge, fbHaze+fbHazeEdge, v) <= mvBayer(col+3, row+5) {
			return mvInkDim
		}
		return mvInkDimOf(full)
	case 2:
		return full
	default:
		return mvInkFG
	}
}

func fbRank(cell uint8) uint8 {
	switch cell {
	case mvInkGround:
		return 0
	case mvInkDim:
		return 1
	case mvInkMid, mvInkFGDim:
		return 2
	case mvInkLit:
		return 3
	case mvInkHover:
		return 4
	case mvInkCrest, mvInkFG:
		return 5
	default:
		if cell >= mvInkRedDim {
			return 2
		}
		return 3
	}
}

func fbInks(hue uint8) [3]uint8 {
	if hue == 0 {
		return [3]uint8{mvInkMid, mvInkLit, mvInkCrest}
	}
	full := mvInkRed + hue - 1
	return [3]uint8{mvInkDimOf(full), full, mvInkFG}
}

func fbPointInk(old, hue uint8, glow float32, burn, hot bool) uint8 {
	ramp := fbInks(hue)
	var nw uint8
	switch {
	case hot:
		nw = ramp[2]
	case old == ramp[0] && glow >= 0.3:
		nw = ramp[1]
	case old == ramp[1] && burn:
		nw = ramp[2]
	case glow >= 0.4:
		nw = ramp[1]
	default:
		nw = ramp[0]
	}
	if fbRank(nw) >= fbRank(old) {
		return nw
	}
	return old
}

func fbCore(r2 float32) float32 {
	return fbCoreMin + (1-fbCoreMin)*mvSmooth(fbCoreFrom*fbCoreFrom, fbCoreTo*fbCoreTo, r2)
}

func fbVelocity(mode int, u, w, zoom, rowV, colV, ripple float32) (float32, float32) {
	r2 := u*u + w*w
	if zoom > 0 {
		zoom *= fbCore(r2)
	}
	switch mode {
	case fbModeWave:
		k := zoom * (1 + fbWaveDepth*mvSin(fbWaveFreq*mvSqrt(r2)-ripple))
		return k * u, k * w
	case fbModeCrystal:
		k := zoom * (fbBallMid - fbBallFall*r2)
		return k * u, k * w
	case fbModeScrunch:
		return zoom * (fbSqueeze + fbSqueezeGr*u*u) * u, -mvAbs(zoom) * fbSqueezeCl * w
	case fbModeAmulet:
		uu, ww := u*u, w*w
		rr := r2 + 1e-4
		lobe := 1 - 8*uu*ww/(rr*rr)
		k, curl := zoom*(1+fbLobe*lobe), zoom*fbLobeCurl*lobe
		return k*u - curl*w, k*w + curl*u
	case fbModeWater:
		return zoom*fbWaterZoom*u + rowV, zoom*fbWaterZoom*w + colV
	default:
		return zoom*fbGridZoom*u + rowV, zoom*fbGridZoom*w + colV
	}
}

func fbSample(lum, tint []uint8, bw, bh int, x, y, d float32) (float32, uint8) {
	fx, fy := mvFloor(x), mvFloor(y)
	x0, y0 := int(fx), int(fy)
	tx, ty := x-fx, y-fy
	weights := [4]float32{(1 - tx) * (1 - ty), tx * (1 - ty), (1 - tx) * ty, tx * ty}
	var taps [4]int
	var lights [4]float32
	if x0 >= 0 && y0 >= 0 && x0+1 < bw && y0+1 < bh {
		i := y0*bw + x0
		taps = [4]int{i, i + 1, i + bw, i + bw + 1}
		for k := range 4 {
			lights[k] = float32(lum[taps[k]]) * weights[k]
		}
	} else {
		offs := [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}}
		for k, o := range offs {
			cx, cy := x0+o[0], y0+o[1]
			if cx >= 0 && cy >= 0 && cx < bw && cy < bh {
				taps[k] = cy*bw + cx
				lights[k] = float32(lum[taps[k]]) * weights[k]
			}
		}
	}
	return lights[0] + lights[1] + lights[2] + lights[3], tint[taps[fbPickTap(lights, d)]]
}

type fbMap struct {
	cx, cy float32
	m      [4]float32
	weight float32
}

func (m *fbMap) apply(x, y float32) (float32, float32) {
	dx, dy := x-m.cx, y-m.cy
	return m.cx + m.m[0]*dx + m.m[1]*dy, m.cy + m.m[2]*dx + m.m[3]*dy
}

func fbMapsOf(seed uint32, twist float32, drift [4]float32) [fbMaps]fbMap {
	count := 3 + int(seed%3)
	var maps [fbMaps]fbMap
	for k := range count {
		h := mvHash2(seed, uint32(k)+1)
		v := func(i uint32) float32 { return mvUnit(mvHash2(h, i)) }
		wobble := func(i uint32, j int) float32 { return mvSin(drift[j%4] + mvTau*v(i)) }
		turn := fbTurns[int(h>>28)%4]
		var a, b, theta, phi, center float32
		if k == 0 {
			way := float32(1)
			if v(10) < 0.5 {
				way = -1
			}
			theta = way * (fbBigTurn + fbBigTurnRng*v(5) + fbBigSwing*mvSin(turn*twist+mvTau*v(11)))
			a = fbBigScale + fbBigScaleRng*v(1) + fbWobbleScale*wobble(2, k)
			b = fbBigMirror * v(3)
			phi = mvTau*v(6) + turn*twist
			center = fbBigReach * v(9)
		} else {
			a = fbSmallScale + fbSmallScRng*v(1) + fbWobbleScale*wobble(2, k)
			b = a*(fbMirror+fbMirrorRng*v(3)) + fbWobbleMirror*wobble(4, k+1)
			theta = mvTau*v(5) + turn*twist
			phi = mvTau*v(6) - turn*twist
			center = fbSmallReach + fbSmallRchRng*v(9)
		}
		angle := mvTau*(float32(k)/float32(count)) + fbAngleSpread*(v(7)-0.5) + fbWobbleAngle*wobble(8, k+2)
		ca, sa, cb, sb := mvCos(theta), mvSin(theta), mvCos(phi), mvSin(phi)
		maps[k] = fbMap{
			cx:     center * mvCos(angle),
			cy:     center * mvSin(angle),
			m:      [4]float32{a*ca + b*cb, -a*sa + b*sb, a*sa + b*sb, a*ca - b*cb},
			weight: a*a - b*b + fbWeightFloor,
		}
	}
	return maps
}

type fbLine struct {
	ring  bool
	hue   uint8
	reach float32
	amp   [4]float32
	phase float32
}

func (l *fbLine) wave(x float32) float32 {
	var sum float32
	for k := range 4 {
		sum += l.amp[k] * mvSin(fbLineFreq[k]*x+l.phase*float32(k+1))
	}
	return sum
}

func fbBends(levels [4]float32) [4]float32 {
	var amp [4]float32
	for k := range 4 {
		amp[k] = fbLineRest + fbLineBend[k]*mvClamp(levels[k], 0, 1)
	}
	return amp
}

type fbView struct {
	cx, cy, h float32
}

func fbLineWidthFor(view fbView) int {
	return max(1, min(fbLineWidth, int(float32(fbLineWidth)*view.h/fbFullView)))
}

func fbFlight(view fbView) float32 {
	return min(float32(1), view.h/fbFullView)
}

func fbTrace(line *fbLine, view fbView, bw, width int, emit func(x, y float32, side int)) {
	width = max(1, width)
	if line.ring {
		radius := view.h * line.reach
		steps := int(mvClamp(mvTau*radius*2.5, 24, 4000))
		for j := range steps {
			a := mvTau * float32(j) / float32(steps)
			r := radius * (1 + line.wave(a))
			c, s := mvCos(a), mvSin(a)
			for k := range width {
				rk := r + 0.9*(float32(k)-0.5*float32(width-1))
				emit(view.cx+rk*c, view.cy+rk*s, 0)
			}
		}
		return
	}
	gap := view.h * line.reach
	below := (width - 1) / 2
	for side, sign := range [2]float32{-1, 1} {
		hasLast := false
		last := 0
		for bx := range bw {
			u := (float32(bx) + 0.5 - view.cx) / view.h
			if mvAbs(u) > fbWaveSpan {
				continue
			}
			y := view.cy + sign*gap + view.h*fbWaveHeight*line.wave(2*u+sign)
			row := int(mvFloor(y))
			from, to := row, row
			if hasLast {
				from = max(row-6, min(row, last))
				to = min(row+6, max(row, last))
			}
			for r := from - below; r <= to-below+width-1; r++ {
				emit(float32(bx)+0.5, float32(r)+0.5, side)
			}
			last = row
			hasLast = true
		}
	}
}

func fbNextRNG(rng *uint32) uint32 {
	*rng ^= *rng << 13
	*rng ^= *rng >> 17
	*rng ^= *rng << 5
	return *rng
}

func fbSums(maps *[fbMaps]fbMap) ([fbMaps]float32, bool) {
	var total float32
	for i := range fbMaps {
		total += maps[i].weight
	}
	if total <= 0 {
		return [fbMaps]float32{}, false
	}
	cum := [fbMaps]float32{2, 2, 2, 2, 2}
	var sum float32
	last := 0
	for k := range fbMaps {
		sum += maps[k].weight / total
		if maps[k].weight > 0 {
			cum[k] = sum
			last = k
		}
	}
	cum[last] = 2
	return cum, true
}

func fbPickMap(cum *[fbMaps]float32, r uint32) int {
	rf := float32(r>>8) / 16777216.0
	k := 0
	for k+1 < fbMaps && rf >= cum[k] {
		k++
	}
	return k
}

func fbSpread(sx, sy, sq, n float32) (float32, float32, float32) {
	mx, my := sx/n, sy/n
	return mx, my, mvSqrt(max(float32(1e-4), sq/n-mx*mx-my*my))
}

func fbMeasure(maps *[fbMaps]fbMap, cum *[fbMaps]float32, rng *uint32, x, y float32) (float32, float32, float32) {
	var sx, sy, sq float32
	for range 512 {
		x, y = maps[fbPickMap(cum, fbNextRNG(rng))].apply(x, y)
		sx += x
		sy += y
		sq += x*x + y*y
	}
	return fbSpread(sx, sy, sq, 512)
}

type fractalBloomEngine struct {
	lum   [2][fbBufSize]uint8
	tint  [2][fbBufSize]uint8
	front int

	bw, bh     int
	scale      float32
	cols, rows int

	bass, mids, treble, loud float32
	midsSlow                 float32
	shape                    [4]float32
	bloom, rate              float32
	curl, curlRate           float32
	acc, surge               float32
	twist, spin              float32
	drift                    [4]float32
	ripple, wave             float32

	mode, lastMode int
	blend          float32
	way, lastWay   float32
	modeBeats      uint32
	modeTime       float32
	turns          int
	since          float32
	hasPending     bool
	pending        fbLine
	beats          uint32

	shift, lastShift uint32
	tintBlend        float32
	seed             uint32
	pal              [4]uint8
	grid             [2]float32

	midX, midY, size float32
	measured         bool
	rng, dither      uint32

	tapFirst []int
	tapShare []float32
}

func newFractalBloomEngine() musicVisEngine {
	const seed uint32 = 0x46524143
	first := fbOrder(seed)[0]
	return &fractalBloomEngine{
		bw: 1, bh: 1, scale: 1,
		mode: first, lastMode: first, blend: 1, way: 1, lastWay: 1,
		turns: 1, since: 1, tintBlend: 1,
		seed: seed, pal: fbPalette(seed), grid: fbGridOf(seed),
		twist: mvTau * mvUnit(seed^0x51),
		spin:  mvTau * mvUnit(seed^0x52),
		size:  1,
		rng:   mvHash(seed) | 1, dither: 0x9e3779b9,
	}
}

func (e *fractalBloomEngine) resize(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	scale := max(float32(1), max(float32(cols)/float32(fbBufW), float32(rows)/float32(fbBufH)))
	ceil := func(n int) int {
		q := float32(n) / scale
		w := int(q)
		if float32(w) < q-1e-3 {
			w++
		}
		return w
	}
	e.cols, e.rows = cols, rows
	e.bw = max(1, min(fbBufW, ceil(cols)))
	e.bh = max(1, min(fbBufH, ceil(rows)))
	e.scale = scale
	clear(e.lum[0][:])
	clear(e.lum[1][:])
	clear(e.tint[0][:])
	clear(e.tint[1][:])
	e.measured = false
}

func (e *fractalBloomEngine) view(cols, rows int) fbView {
	w, h := float32(cols), float32(rows)
	half := max(float32(1), 0.5*min(w, h)/e.scale)
	drift := fbViewDrift * half
	return fbView{
		cx: 0.5*w/e.scale + drift*mvSin(e.drift[2]),
		cy: 0.5*h/e.scale + 0.7*drift*mvSin(e.drift[3]),
		h:  half,
	}
}

func (e *fractalBloomEngine) zoom(m int) float32 {
	return fbZoomRest + fbZoomLoud*e.loud + fbZoomBass*e.bass + fbZoomBeat*fbSurgeGain[m]*e.surge
}

func (e *fractalBloomEngine) nextMode() {
	ord := fbOrder(e.seed)
	m := ord[e.turns%fbModes]
	if m == e.mode {
		e.turns++
		m = ord[e.turns%fbModes]
	}
	e.lastMode, e.lastWay = e.mode, e.way
	e.mode, e.way = m, fbWayOf(e.seed, e.turns)
	e.turns++
	e.blend, e.modeBeats, e.modeTime = 0, 0, 0
}

func (e *fractalBloomEngine) fading() float32 {
	return fbFadeRest + (fbFadeLoud-fbFadeRest)*mvClamp(e.loud*fbFadeGain, 0, 1)
}

func (e *fractalBloomEngine) capLight() float32 {
	return fbCapRest + (fbTrailCap-fbCapRest)*mvClamp(fbCapLoud*e.loud+fbCapTreble*e.treble, 0, 1)
}

func (e *fractalBloomEngine) table(m int, row bool, x float32) float32 {
	pace := fbPaceRest + fbPaceLoud*e.loud
	swirl := (fbSwirl + fbSwirlMids*e.mids) * pace
	switch {
	case m == fbModeWater && row:
		return 0.55 * pace * mvSin(13*x-e.ripple)
	case m == fbModeWater:
		return 0.12 * pace * mvSin(6*x+e.ripple)
	case m == fbModeHypercos && row:
		return swirl * mvSin(e.grid[0]*x+e.drift[0])
	case m == fbModeHypercos:
		return swirl * mvSin(e.grid[1]*x+e.drift[1])
	default:
		return 0
	}
}

func (e *fractalBloomEngine) flowStep(dt float32, view fbView) {
	bw, bh := e.bw, e.bh
	keep := fbFade(e.fading() * dt)
	offset := mvUnit(fbNextRNG(&e.dither))
	t := mvSmooth(0, 1, e.blend)
	type pairSpec struct {
		mode  int
		zoom  float32
		share float32
	}
	pair := [2]pairSpec{
		{e.lastMode, e.lastWay * e.zoom(e.lastMode), 1 - t},
		{e.mode, e.way * e.zoom(e.mode), t},
	}
	first := 0
	if t >= 1 {
		first = 1
	}
	var rowV [fbBufH][2]float32
	var colV [fbBufW][2]float32
	inv := 1 / view.h
	for k := first; k < 2; k++ {
		m := pair[k].mode
		if m != fbModeWater && m != fbModeHypercos {
			continue
		}
		for by := range bh {
			rowV[by][k] = e.table(m, true, (float32(by)+0.5-view.cy)*inv)
		}
		for bx := range bw {
			colV[bx][k] = e.table(m, false, (float32(bx)+0.5-view.cx)*inv)
		}
	}
	src, dst := e.front, 1-e.front
	fromLum, toLum := e.lum[src][:], e.lum[dst][:]
	fromTint, toTint := e.tint[src][:], e.tint[dst][:]
	for by := range bh {
		w := (float32(by) + 0.5 - view.cy) * inv
		rowOff := by * bw
		for bx := range bw {
			u := (float32(bx) + 0.5 - view.cx) * inv
			var vu, vw float32
			for k := first; k < 2; k++ {
				a, b := fbVelocity(pair[k].mode, u, w, pair[k].zoom, rowV[by][k], colV[bx][k], e.ripple)
				vu += a * pair[k].share
				vw += b * pair[k].share
			}
			x := view.cx + (u-vu*dt)*view.h - 0.5
			y := view.cy + (w-vw*dt)*view.h - 0.5
			d := fbGrain(bx, by)
			v, hue := fbSample(fromLum, fromTint, bw, bh, x, y, d)
			toLum[rowOff+bx] = uint8(min(float32(255), v*keep+mvFract(d+offset)))
			toTint[rowOff+bx] = hue
		}
	}
	e.front = dst
}

func (e *fractalBloomEngine) lift(x, y float32, v, hue uint8) {
	col, row := int(mvFloor(x)), int(mvFloor(y))
	if col >= 0 && row >= 0 && col < e.bw && row < e.bh {
		i := row*e.bw + col
		if v > e.lum[e.front][i] {
			e.lum[e.front][i] = v
			e.tint[e.front][i] = hue
		}
	}
}

func (e *fractalBloomEngine) soundLines() [2]struct {
	line  fbLine
	share float32
} {
	t := mvSmooth(0, 1, e.blend)
	isR := func(m int) float32 {
		if fbRings(m) {
			return 1
		}
		return 0
	}
	ring := mvMix(isR(e.lastMode), isR(e.mode), t)
	reach := func(r bool) float32 {
		return mvMix(fbReachOf(r, e.lastMode, e.lastWay), fbReachOf(r, e.mode, e.way), t)
	}
	bends := fbBends(e.shape)
	return [2]struct {
		line  fbLine
		share float32
	}{
		{fbLine{ring: true, reach: reach(true), amp: bends, phase: e.wave}, ring},
		{fbLine{ring: false, reach: reach(false), amp: bends, phase: e.wave}, 1 - ring},
	}
}

func (e *fractalBloomEngine) streamLight() float32 {
	return fbStream * mvClamp(e.loud/fbStreamFull, 0, 1) * (fbStreamBase + (1-fbStreamBase)*e.bass)
}

func (e *fractalBloomEngine) soundHue(side int, bits uint32) uint8 {
	turn := e.lastShift
	if float32(bits&0xf) < e.tintBlend*16 {
		turn = e.shift
	}
	return e.pal[(int(turn)+1+2*side)%4]
}

func (e *fractalBloomEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.resize(cols, rows)

	dt := mvClamp(in.dt, 0, 0.1)
	n := in.bands
	meanIdx := func(from, to int) float32 {
		if from >= to {
			return 0
		}
		var sum float32
		for i := from; i < to; i++ {
			sum += in.levels[i]
		}
		return sum / float32(to-from)
	}
	split := min(n, max(1, n*fbBassPct/100))
	bass, mids, treble := meanIdx(0, split), meanIdx(split, n/2), meanIdx(n/2, n)
	follow := func(old, nw, fall float32) float32 {
		if nw > old {
			return nw
		}
		return nw + (old-nw)*fbFade(dt*fall)
	}
	e.bass = follow(e.bass, mvClamp(bass*fbGainBass, 0, 1), fbFallBass)
	e.mids = follow(e.mids, mvClamp(mids*fbGainMids, 0, 1), fbFallMids)
	e.treble = follow(e.treble, mvClamp(treble*fbGainTreble, 0, 1), fbFallTreble)
	e.loud += (in.loudness - e.loud) * (1 - fbFade(dt*fbLoudRate))
	for k := range 4 {
		e.shape[k] = follow(e.shape[k], fbPartLevel(in, k), fbShapeFall)
	}
	lift := mvClamp(fbCurlGain*(mids-e.midsSlow), 0, 1)
	e.midsSlow += (mids - e.midsSlow) * (1 - fbFade(dt*fbMidsSlow))
	target := mvClamp(e.bass*fbBloomGain, 0, 1)
	e.acc += dt
	for e.acc >= fbTick-fbTickSlack {
		e.acc -= fbTick
		e.rate += (fbSpring*(target-e.bloom) - fbDamp*e.rate) * fbTick
		e.bloom += e.rate * fbTick
		e.curlRate += (fbCurlSpr*(lift-e.curl) - fbCurlDamp*e.curlRate) * fbTick
		e.curl += e.curlRate * fbTick
	}
	e.surge *= fbFade(dt * fbSurgeFall)
	e.since = min(e.since+dt, fbSinceMost)
	if in.beat && e.since >= fbGap-fbGapSlack {
		e.since = 0
		e.surge = 1
		e.rate += fbKick
		e.beats++
		e.modeBeats++
		lv := [4]float32{fbPartLevel(in, 0), fbPartLevel(in, 1), fbPartLevel(in, 2), fbPartLevel(in, 3)}
		ring := fbRings(e.mode) != (e.beats%fbLineSwap == fbLineSwap-1)
		e.pending = fbLine{
			ring:  ring,
			hue:   e.pal[(int(e.beats)+fbLineSlot)%4],
			reach: fbReachOf(ring, e.mode, e.way),
			amp:   fbBends(lv),
			phase: mvTau * mvUnit(mvHash2(e.seed, e.beats)),
		}
		e.hasPending = true
		if e.beats%fbBeatsPerTint == 0 {
			e.lastShift = e.shift
			e.shift++
			e.tintBlend = 0
		}
	}
	e.tintBlend = min(float32(1), e.tintBlend+dt/fbTintTime)
	e.modeTime += dt
	if e.blend >= 1 && (e.modeBeats >= fbBeatsPerMode || e.modeTime >= fbModeTime) {
		e.nextMode()
	}
	e.blend = min(float32(1), e.blend+dt/fbBlendDur)
	e.twist = fbWrap(e.twist + dt*(fbTwistRest+fbTwistMids*e.mids))
	e.spin = fbWrap(e.spin + dt*(fbSpinRest+fbSpinLoud*e.loud))
	for i := range 4 {
		e.drift[i] = fbWrap(e.drift[i] + dt*fbDriftSpd[i]*(1+e.loud))
	}
	e.ripple = fbWrap(e.ripple + dt*(fbRipRest+fbRipLoud*e.loud))
	e.wave = fbWrap(e.wave + dt*(fbStreamRest+fbStreamLoud*e.loud))

	view := e.view(cols, rows)
	if dt > 0 {
		steps := int(mvClamp(mvFloor(dt/fbFlowStep+0.999), 1, float32(fbFlowSteps)))
		for range steps {
			e.flowStep(dt/float32(steps), view)
		}
	}
	if e.hasPending {
		line := e.pending
		e.hasPending = false
		fbTrace(&line, view, e.bw, fbLineWidthFor(view), func(x, y float32, _ int) {
			e.lift(x, y, 255, line.hue)
		})
	}
	if light := e.streamLight(); light >= fbFaint {
		var cnt uint32
		for _, ls := range e.soundLines() {
			v := uint8(light * ls.share)
			if float32(v) >= fbFaint {
				fbTrace(&ls.line, view, e.bw, 1, func(x, y float32, side int) {
					cnt++
					e.lift(x, y, v, e.soundHue(side, mvHash2(cnt, e.rng)))
				})
			}
		}
	}

	e.paint(canvas, in.light)
	e.sing(canvas, view)
	e.plotFractal(view, dt, canvas)
}

func (e *fractalBloomEngine) paint(canvas *musicVisCanvas, light bool) {
	floorLight := fbFaint
	if light {
		floorLight = fbDust
	}
	cols, rows := canvas.cols, canvas.rows
	bw, bh := e.bw, e.bh
	inv := 1 / e.scale
	lum := e.lum[e.front][:]
	tint := e.tint[e.front][:]

	if cap(e.tapFirst) < cols {
		e.tapFirst = make([]int, cols)
		e.tapShare = make([]float32, cols)
	} else {
		e.tapFirst = e.tapFirst[:cols]
		e.tapShare = e.tapShare[:cols]
	}
	for col := range cols {
		x := mvClamp((float32(col)+0.5)*inv-0.5, 0, float32(bw-1))
		w := mvFloor(x)
		e.tapFirst[col] = int(w)
		e.tapShare[col] = x - w
	}
	cells := canvas.cells
	for row := range rows {
		y := mvClamp((float32(row)+0.5)*inv-0.5, 0, float32(bh-1))
		y0 := int(mvFloor(y))
		y1 := min(y0+1, bh-1)
		ty := y - float32(y0)
		top, low := y0*bw, y1*bw
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			x0, tx := e.tapFirst[col], e.tapShare[col]
			x1 := min(x0+1, bw-1)
			t0, t1, t2, t3 := top+x0, top+x1, low+x0, low+x1
			a, b, c, d := lum[t0], lum[t1], lum[t2], lum[t3]
			if a|b|c|d == 0 {
				line[col] = mvInkGround
				continue
			}
			lights := [4]float32{
				float32(a) * (1 - tx) * (1 - ty),
				float32(b) * tx * (1 - ty),
				float32(c) * (1 - tx) * ty,
				float32(d) * tx * ty,
			}
			v := lights[0] + lights[1] + lights[2] + lights[3]
			if v < floorLight {
				line[col] = mvInkGround
				continue
			}
			h0, h1, h2, h3 := tint[t0], tint[t1], tint[t2], tint[t3]
			hue := h0
			if h1 != h0 || h2 != h0 || h3 != h0 {
				hues := [4]uint8{h0, h1, h2, h3}
				hue = hues[fbPickTap(lights, fbGrain(col, row))]
			}
			line[col] = fbShade(hue, v, col, row)
		}
	}
}

func (e *fractalBloomEngine) sing(canvas *musicVisCanvas, view fbView) {
	if e.loud < fbVoiceFrom {
		return
	}
	glow := e.streamLight() >= fbGlowFrom && view.h*e.scale >= fbGlowView
	s := e.scale
	field := fbView{cx: view.cx * s, cy: view.cy * s, h: view.h * s}
	rng := e.rng ^ 0x51a6
	var cnt uint32
	for _, ls := range e.soundLines() {
		if ls.share <= 0 {
			continue
		}
		fbTrace(&ls.line, field, canvas.cols, 1, func(x, y float32, side int) {
			cnt++
			bits := mvHash2(cnt, rng)
			if ls.share < 1 && mvUnit(bits^0x0b1e) >= ls.share {
				return
			}
			inkSet := fbInks(e.soundHue(side, bits))
			col, row := int(mvFloor(x)), int(mvFloor(y))
			if fbRank(canvas.get(col, row)) < fbRank(mvInkHover) {
				canvas.set(col, row, inkSet[1])
			}
			if glow {
				for _, off := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					if canvas.get(col+off[0], row+off[1]) == mvInkGround {
						canvas.set(col+off[0], row+off[1], inkSet[0])
					}
				}
			}
		})
	}
}

func (e *fractalBloomEngine) plotFractal(view fbView, dt float32, canvas *musicVisCanvas) {
	maps := fbMapsOf(e.seed, e.twist+fbCurl*e.curl, e.drift)
	cum, ok := fbSums(&maps)
	if !ok {
		return
	}
	rng := e.rng
	var x, y float32
	tag := 1
	for range fbWarmup {
		k := fbPickMap(&cum, fbNextRNG(&rng))
		x, y = maps[k].apply(x, y)
		if k > 0 {
			tag = k
		}
	}
	if !e.measured {
		e.midX, e.midY, e.size = fbMeasure(&maps, &cum, &rng, x, y)
		e.measured = true
	}
	scale := view.h * fbFractalR * (1 + fbBloom*mvClamp(e.bloom, -0.4, 1.4)) / e.size
	c, s := mvCos(e.spin), mvSin(e.spin)
	base := uint32(fbBaseRest + fbBaseLoud*e.loud + fbBaseTreble*e.treble)
	capL := uint32(e.capLight())
	add := uint32((fbAddRest + fbAddLoud*e.loud + fbAddTreble*e.treble) * dt * 60)
	glow := mvClamp(fbGlowRest+fbGlowLoud*e.loud+fbGlowTreble*e.treble, 0, 1)
	spark := uint32(e.treble * e.treble * fbSpark)
	burn := uint32(mvClamp((glow-fbBurnFrom)*fbBurnGain, 0, fbBurnMost) * 256)
	jitter := fbJitter * e.treble * fbFlight(view)
	bw, bh := e.bw, e.bh
	fs := e.scale
	lum := e.lum[e.front][:]
	tint := e.tint[e.front][:]

	var sx, sy, sq float32
	for range fbPoints {
		k := fbPickMap(&cum, fbNextRNG(&rng))
		x, y = maps[k].apply(x, y)
		if k > 0 {
			tag = k
		}
		sx += x
		sy += y
		sq += x*x + y*y
		dx, dy := x-e.midX, y-e.midY
		px := view.cx + scale*(dx*c-dy*s)
		py := view.cy + scale*(dx*s+dy*c)
		jolt, bits := fbNextRNG(&rng), fbNextRNG(&rng)
		turn := e.lastShift
		if float32((bits>>20)&0xf) < e.tintBlend*16 {
			turn = e.shift
		}
		hue := e.pal[(tag+int(turn))%4]
		col, row := int(mvFloor(px)), int(mvFloor(py))
		if col >= 0 && row >= 0 && col < bw && row < bh {
			i := row*bw + col
			old := uint32(lum[i])
			nv := max(old, min(capL, max(old, base)+add))
			lum[i] = uint8(min(nv, 255))
			tint[i] = hue
		}
		isBurn := ((bits >> 4) & 0xff) < burn
		isHot := ((bits >> 12) & 0xff) < spark
		reach := jitter * fbShakeNear
		if isHot {
			reach = jitter
		}
		jx := px + reach*fbShake(jolt)
		jy := py + reach*fbShake(jolt>>16)
		fc, fr := int(mvFloor(jx*fs)), int(mvFloor(jy*fs))
		canvas.set(fc, fr, fbPointInk(canvas.get(fc, fr), hue, glow, isBurn, isHot))
	}
	e.rng = rng
	nx, ny, nsz := fbSpread(sx, sy, sq, float32(fbPoints))
	ease := 1 - fbFade(dt*fbEase)
	e.midX = mvMix(e.midX, nx, ease)
	e.midY = mvMix(e.midY, ny, ease)
	e.size = mvMix(e.size, nsz, ease)
}

func newFractalBloomDriver() visModeDriver {
	return newMusicVisDriver(newFractalBloomEngine)()
}
