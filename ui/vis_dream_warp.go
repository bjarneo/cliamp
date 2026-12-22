package ui

import "math"

// DreamWarp implements the MilkDrop-style morphing feedback warp visualizer
// ported from Music: 10 presets (tunnel, spiral galaxy, 4-way kaleidoscope,
// rain on a pond, rising drips, 12-way mandala, wire ball, double vortex,
// drain, and twist), video echo, beat rings/bursts/ripples, and hue drift.

const (
	dwBufW      = 192
	dwBufH      = 128
	dwBufSize   = dwBufW * dwBufH
	dwMesh      = 4
	dwMeshW     = (dwBufW-1)/dwMesh + 2
	dwMeshH     = (dwBufH-1)/dwMesh + 2
	dwStep      = float32(1.0 / 60.0)
	dwStepsMax  = 6
	dwMorph     = float32(2.5)
	dwBeats     = uint32(16)
	dwNoBeat    = float32(20.0)
	dwGapSteps  = uint32(20)
	dwFlareFall = float32(0.09)
	dwPresets   = 10
	dwDropLife  = float32(1.8)
	dwRainLife  = float32(2.0)
	dwRainRate  = float32(11.5)
	dwDryRain   = float32(2.0)
	dwStrongMax = 3
	dwTimerMax  = float32(60.0)
	dwDripLoop  = uint32(64)
	dwDripSpeed = float32(0.31)
	dwGlowFloor = float32(0.05)
	dwFadeFloor = float32(0.03)
	dwHaze      = float32(0.35)
	dwClearRate = float32(2.0)
	dwKickFall  = float32(0.12)
	dwCalmGrowK = float32(0.5)
	dwCalmClear = float32(0.6)
	dwCalmEcho  = float32(0.15)
	dwCalmDim   = float32(0.15)
	dwCalmPen   = float32(1.0)
	dwCalmBeat  = float32(0.6)
	dwRim       = float32(1.1)
	dwEchoPump  = float32(0.1)
	dwDropSpeed = float32(0.55)
	dwRainSpeed = float32(0.5)
	dwDropStart = float32(0.12)
	dwRainStart = float32(0.03)
	dwCrest     = float32(0.08)
	dwPush      = float32(0.3)
	dwLenses    = 8
	dwRingGap   = float32(0.1)
	dwGapGrow   = float32(0.06)
	dwShade     = float32(0.5)
	dwRipSwell  = float32(0.3)
	dwDots      = 40
	dwSegments  = 96
	dwStrokes   = 24
	dwStrokePts = 48
	dwBurst     = 12
	dwRay       = 4
	dwFineUnit  = float32(40.0)
	dwS3        = float32(0.8660254)
	dwGlobeSwl  = float32(0.12)
	dwGlobeCalm = float32(0.25)
	dwGlobeMax  = float32(0.9)
	dwRestR     = float32(0.4)
	dwMeridians = 12
	dwJump      = float32(0.3)
	dwGuard     = float32(0.18)
	dwFixScale  = float32(1024.0)

	dwClkWobble  = 0
	dwClkWobbles = 4
	dwClkDrift   = 4
	dwClkSpin    = 6
	dwClkWave    = 7
	dwClkFigure  = 12
	dwClkBreath  = 13
	dwClkSway    = 14
	dwClocks     = 15
)

var (
	dwSpeeds = [dwClocks]float32{
		1.13, 0.71, 0.93, 1.37, 0.21, 0.17, 0.35,
		0.9, 1.7, 2.6, 3.9, 7.3, 0.55, 0.75, 0.455,
	}
	dwRings    = [4]float32{1.0, 0.85, 0.7, 0.55}
	dwLamp     = [2]float32{-0.6, -0.8}
	dwHexTurns = [6][2]float32{
		{1, 0}, {0.5, dwS3}, {-0.5, dwS3}, {-1, 0}, {-0.5, -dwS3}, {0.5, -dwS3},
	}
)

type dwWaveKind uint8

const (
	dwWaveCircle dwWaveKind = iota
	dwWaveLine
	dwWaveDots
	dwWaveArms
	dwWaveRain
	dwWaveFigure
	dwWaveTwin
	dwWaveGlobe
)

type dwMarkKind uint8

const (
	dwMarkRing dwMarkKind = iota
	dwMarkBurst
	dwMarkRipple
)

type dwFadeKind uint8

const (
	dwFadeLine dwFadeKind = iota
	dwFadeHold
	dwFadeFast
)

func dwWheel(hue uint8) uint8 {
	return uint8((uint32(hue)%7*256 + 3) / 7)
}

func dwTurn(from, to uint8) int32 {
	return int32(int8(to - from))
}

func dwLoopNoise(x float32, period uint32, seed uint32) float32 {
	cell := mvFloor(x)
	t := x - cell
	p := int32(period)
	i := int32(cell) % p
	if i < 0 {
		i += p
	}
	a := mvUnit(mvHash2(uint32(i), seed))
	b := mvUnit(mvHash2(uint32((i+1)%p), seed))
	return mvMix(a, b, t*t*(3-2*t))
}

func dwWrap(phase float32) float32 {
	return phase - mvTau*mvFloor(phase/mvTau)
}

func dwHexFold(x, y float32) (float32, float32) {
	x, y = mvAbs(x), mvAbs(y)
	d := dwS3*x - 0.5*y
	if d < 0 {
		x, y = x-2*dwS3*d, y+d
	}
	d = 0.5*x - dwS3*y
	if d < 0 {
		x, y = x-d, y+2*dwS3*d
	}
	return x, y
}

func dwMean(in *musicVisInput, from, to float32) float32 {
	var sum float32
	for k := range 6 {
		sum += in.levelAt(from + (to-from)*(float32(k)+0.5)/6.0)
	}
	return sum / 6.0
}

func dwFollow(val *float32, target, dt, fall float32) {
	if target > *val {
		*val += (target - *val) * (1 - mvExp(-30*dt))
	} else {
		*val = max(*val-fall*dt, target)
	}
}

func dwApproach(val *float32, target, rate float32) {
	if *val < target {
		*val = min(*val+rate, target)
	} else {
		*val = max(*val-rate, target)
	}
}

func dwFlareAt(age float32) float32 {
	if age < 0 {
		return 0
	}
	f := mvExp(-age / dwFlareFall)
	if f < 0.01 {
		return 0
	}
	return f
}

func dwPunchAt(age float32) float32 {
	if age < 0 {
		return 0
	}
	p := mvExp(-age / dwKickFall)
	if p < 0.01 {
		return 0
	}
	return p
}

func dwFadePace(loud float32) float32 {
	return 0.3 + 1.35*mvClamp(loud, 0, 1)
}

func dwCalm(loud float32) float32 {
	return 1 - mvSmooth(0.2, 0.45, loud)
}

func dwCalmGrow(loud float32) float32 {
	return 1 + dwCalmGrowK*dwCalm(loud)
}

func dwBeatGain(loud float32) float32 {
	return 1 - dwCalmBeat*dwCalm(loud)
}

func dwOrder(seed uint32) [dwPresets]uint8 {
	var list [dwPresets]uint8
	for i := range dwPresets {
		list[i] = uint8(i)
	}
	for i := dwPresets - 1; i >= 1; i-- {
		j := int(mvHash2(seed, uint32(i)+0x51) % uint32(i+1))
		list[i], list[j] = list[j], list[i]
	}
	return list
}

type dwStroke struct {
	kind   dwMarkKind
	pts    [dwStrokePts][2]float32
	n      int
	mid    [2]float32
	spread float32
	hue    uint8
	light  float32
	fade   dwFadeKind
	strong bool
	pen    float32
	swell  float32
	age    float32
	life   float32
}

func (s *dwStroke) live() bool { return s.age < s.life }

func (s *dwStroke) reach() float32 {
	if s.n == 0 {
		return 0
	}
	var sum float32
	for k := range 4 {
		p := s.pts[k*s.n/4]
		dx, dy := p[0]-s.mid[0], p[1]-s.mid[1]
		sum += mvSqrt(dx*dx + dy*dy)
	}
	return 0.25 * sum
}

type dwLook struct {
	kind     int
	wave     dwWaveKind
	mark     dwMarkKind
	tints    [3]uint8
	spread   float32
	ratioA   float32
	ratioB   float32
	lobes    float32
	twist    float32
	cycle    float32
	markR    float32
	onWave   bool
	fly      bool
	flip     uint8
	flare    float32
	markLife float32
}

type dwParams struct {
	zoom, zoomRad, zoomBass       float32
	rot, rotMid, swirl            float32
	warp, warpScale, warpSpeed    float32
	globe, globeR                 float32
	vortex, vortexD               float32
	dy, drip, drift               float32
	decay                         float32
	mirror, quad, hex             float32
	border, hole, drops           float32
	pulse, pulseRate, gate        float32
	size, amp, wx, wy             float32
	echo, echoZoom                float32
	calmEcho, calmDecay, calmWx   float32
	wrap, hueDrift                float32
	kickZoom, kickRot             float32
	pen, swell, clear, glare, flr float32
}

func (p dwParams) blend(to dwParams, t float32) dwParams {
	u := 1 - t
	return dwParams{
		zoom:      p.zoom*u + to.zoom*t,
		zoomRad:   p.zoomRad*u + to.zoomRad*t,
		zoomBass:  p.zoomBass*u + to.zoomBass*t,
		rot:       p.rot*u + to.rot*t,
		rotMid:    p.rotMid*u + to.rotMid*t,
		swirl:     p.swirl*u + to.swirl*t,
		warp:      p.warp*u + to.warp*t,
		warpScale: p.warpScale*u + to.warpScale*t,
		warpSpeed: p.warpSpeed*u + to.warpSpeed*t,
		globe:     p.globe*u + to.globe*t,
		globeR:    p.globeR*u + to.globeR*t,
		vortex:    p.vortex*u + to.vortex*t,
		vortexD:   p.vortexD*u + to.vortexD*t,
		dy:        p.dy*u + to.dy*t,
		drip:      p.drip*u + to.drip*t,
		drift:     p.drift*u + to.drift*t,
		decay:     p.decay*u + to.decay*t,
		mirror:    p.mirror*u + to.mirror*t,
		quad:      p.quad*u + to.quad*t,
		hex:       p.hex*u + to.hex*t,
		border:    p.border*u + to.border*t,
		hole:      p.hole*u + to.hole*t,
		drops:     p.drops*u + to.drops*t,
		pulse:     p.pulse*u + to.pulse*t,
		pulseRate: p.pulseRate*u + to.pulseRate*t,
		gate:      p.gate*u + to.gate*t,
		size:      p.size*u + to.size*t,
		amp:       p.amp*u + to.amp*t,
		wx:        p.wx*u + to.wx*t,
		wy:        p.wy*u + to.wy*t,
		echo:      p.echo*u + to.echo*t,
		echoZoom:  p.echoZoom*u + to.echoZoom*t,
		calmEcho:  p.calmEcho*u + to.calmEcho*t,
		calmDecay: p.calmDecay*u + to.calmDecay*t,
		calmWx:    p.calmWx*u + to.calmWx*t,
		wrap:      p.wrap*u + to.wrap*t,
		hueDrift:  p.hueDrift*u + to.hueDrift*t,
		kickZoom:  p.kickZoom*u + to.kickZoom*t,
		kickRot:   p.kickRot*u + to.kickRot*t,
		pen:       p.pen*u + to.pen*t,
		swell:     p.swell*u + to.swell*t,
		clear:     p.clear*u + to.clear*t,
		glare:     p.glare*u + to.glare*t,
		flr:       p.flr*u + to.flr*t,
	}
}

func dwRestParams() dwParams {
	return dwParams{
		zoom:      0.33,
		rot:       0.2,
		swirl:     3.0,
		warp:      0.04,
		warpScale: 2.0,
		warpSpeed: 0.6,
		decay:     0.12,
		size:      0.28,
		echoZoom:  1.0,
		hueDrift:  0.03,
		pen:       1.0,
		swell:     0.6,
		clear:     0.0,
		glare:     0.8,
		flr:       2.0,
	}
}

func dwPreset(kind int, seed uint32) (dwParams, dwLook) {
	r := func(k uint32) float32 { return mvUnit(mvHash2(mvHash2(seed, uint32(kind)+1), k)) }
	sign := func(k uint32) float32 {
		if r(k) < 0.5 {
			return -1
		}
		return 1
	}
	shift := uint8(mvHash2(seed, uint32(kind)+0x5eed) % 7)
	tint := func(t uint8) uint8 { return dwWheel((t + shift) % 7) }
	tints := func(a, b, c uint8) [3]uint8 { return [3]uint8{tint(a), tint(b), tint(c)} }

	p := dwParams{
		warpScale: 2.2,
		warpSpeed: 1.0,
		decay:     0.8,
		size:      0.2,
		amp:       0.1,
		drift:     0.08,
		echoZoom:  1.0,
		pen:       1.0,
		swell:     0.6,
		clear:     dwClearRate,
		flr:       1.0,
	}
	look := dwLook{
		kind:   kind,
		wave:   dwWaveCircle,
		mark:   dwMarkRing,
		tints:  tints(4, 6, 2),
		ratioA: 1,
		ratioB: 2,
		cycle:  0.5,
		markR:  0.14,
		flare:  1.0,
	}

	switch kind % dwPresets {
	case 0: // Tunnel
		s := sign(1)
		p.zoom, p.zoomRad, p.zoomBass = 1.05, 0.3, 0.6
		p.rot, p.rotMid, p.warp = 0.2*s, 0.6*s, 0.05
		p.decay, p.hole, p.size, p.amp = 6.0, 0.14, 0.3, 0.06
		p.pulse, p.pulseRate, p.gate = 0.7, 2.6, 0.5
		p.echo, p.echoZoom, p.hueDrift = 0.2, 1.4, 0.15*s
		p.kickZoom, p.pen, p.swell = 0.8, 0.6, 0.3
		look.tints, look.cycle, look.markR, look.fly, look.flare = tints(4, 6, 2), 2.2, 0.34, true, 0.5
	case 1: // Spiral galaxy
		s := sign(2)
		p.zoom, p.zoomBass = -0.25, -0.5
		p.rot, p.rotMid, p.swirl = 0.8*s, 0.4*s, 0.6*s
		p.warp, p.decay, p.clear = 0.02, 0.9, 1.5
		p.size, p.amp = 1.25, 0.05
		p.echo, p.echoZoom, p.hueDrift, p.kickRot = 0.25, 1.7, 0.06*s, 0.8*s
		look.wave, look.mark = dwWaveArms, dwMarkBurst
		look.tints, look.spread = tints(5, 6, 0), 0.4
		look.lobes, look.twist = 2+mvFloor(r(12)*1.999), 4.5*s
		look.markR, look.markLife = 0.55, 0.7
	case 2: // 4-way kaleidoscope
		s := sign(3)
		ratios := [4][2]float32{{1, 2}, {2, 3}, {3, 2}, {3, 4}}
		rt := ratios[min(int(r(0x2a)*4), 3)]
		p.zoom, p.zoomBass = 0.5, 0.8
		p.rot, p.rotMid, p.warp, p.warpScale = 0.35*s, 0.7*s, 0.12, 2.4
		p.decay, p.quad, p.hole = 5.0, 1.0, 0.06
		p.size, p.amp, p.wx, p.wy, p.drift = 0.36, 0.3, 0.32, 0.2, 0
		p.echoZoom, p.calmEcho, p.calmDecay = 1.6, 0.2, 0.1
		p.hueDrift, p.kickRot = 0.12*s, 0.5*s
		look.wave, look.mark = dwWaveFigure, dwMarkRing
		look.tints, look.spread = tints(0, 2, 4), 0.5
		look.ratioA, look.ratioB = rt[0], rt[1]
		look.cycle, look.markR, look.onWave = 1.2, 0.12, true
	case 3: // Rain on a pond
		s := sign(4)
		p.zoom, p.zoomBass = 0, 0.3
		p.rot, p.rotMid = 0.06*s, 0.15*s
		p.warp, p.warpScale, p.warpSpeed = 0.06, 1.4, 0.7
		p.decay, p.clear, p.drops, p.drift = 6.0, 2.0, 1.0, 0
		p.calmEcho, p.calmDecay = -dwCalmEcho, -0.1
		p.hueDrift, p.kickZoom, p.kickRot = 0.05*s, 0.6, 0.15*s
		look.wave, look.tints, look.cycle, look.markR = dwWaveRain, tints(4, 5, 3), 0.8, 0
	case 4: // Rising drips
		p.dy, p.drip, p.zoomBass, p.rotMid = -0.5, 0.75, 0.8, 0.15
		p.warp, p.warpScale, p.decay = 0.08, 3.0, 1.4
		p.size, p.amp, p.wy, p.drift = 0.95, 0.22, 0.62, 0
		p.echo, p.wrap, p.hueDrift, p.kickZoom = 0.35, 1.0, -0.1, 0.5
		look.wave, look.mark = dwWaveLine, dwMarkRing
		look.tints, look.spread, look.cycle = tints(1, 0, 2), 0.5, 0.7
		look.markR, look.onWave, look.flip = 0.16, true, 1
	case 5: // 12-way mandala
		s := sign(5)
		ratios := [4][2]float32{{1, 2}, {2, 3}, {3, 2}, {1, 3}}
		rt := ratios[min(int(r(0x2b)*4), 3)]
		p.zoom, p.zoomBass = 0.3, 0.4
		p.rot, p.rotMid, p.warp, p.warpScale = 0.3*s, 0.6*s, 0.05, 2.0
		p.decay, p.clear, p.flr, p.hex, p.hole = 3.2, 1.6, 3.2, 1.0, 0.05
		p.pen, p.swell, p.size, p.amp = 0.6, 0.3, 0.26, 0.2
		p.wx, p.wy, p.drift = 0.42, 0.1, 0
		p.pulse, p.pulseRate = 0.35, 2.0
		p.echo, p.echoZoom = 0.3, 1.5
		p.calmEcho, p.calmDecay, p.calmWx = -0.1, -0.3, 0.3
		p.hueDrift, p.kickRot, p.kickZoom = 0.12*s, 0.25*s, 0.15
		look.wave, look.mark = dwWaveFigure, dwMarkBurst
		look.tints, look.spread = tints(1, 4, 6), 0.4
		look.ratioA, look.ratioB = rt[0], rt[1]
		look.cycle, look.markR, look.flare = 1.0, 0.3, 0.15
	case 6: // Wire ball
		s := sign(6)
		p.globe, p.globeR = 1.4*s, 0.8
		p.zoom, p.zoomBass = 0.45, 0.9
		p.rot, p.rotMid, p.warp = 0.15*s, 0.3*s, 0.03
		p.decay, p.flr, p.size, p.amp = 1.8, 2.0, 1.0, 0.06
		p.pulse, p.pulseRate, p.gate, p.drift = 0.8, 2.4, 0.5, 0
		p.echo, p.echoZoom, p.hueDrift, p.kickZoom = 0.2, 1.3, 0.08*s, 0.5
		look.wave, look.mark = dwWaveGlobe, dwMarkRing
		look.tints, look.spread, look.cycle = tints(5, 2, 0), 0.3, 1.2
		look.markR, look.onWave, look.flare, look.markLife = 0.17, true, 0.5, 0.9
	case 7: // Double vortex
		s := sign(8)
		p.vortex, p.vortexD = 1.8*s, 0.6
		p.zoom, p.zoomBass, p.rotMid = 0.08, 0.5, 0.4
		p.mirror, p.decay, p.size, p.amp, p.wy = 1.0, 1.0, 0.7, 0.12, 0.3
		p.pulse, p.pulseRate, p.drift = 0.6, 2.5, 0
		p.echo, p.hueDrift, p.kickRot = 0.3, -0.12*s, 0.8*s
		look.wave, look.mark = dwWaveTwin, dwMarkRing
		look.tints, look.spread, look.cycle = tints(0, 5, 2), 0.5, 1.2
		look.markR, look.onWave, look.flare, look.markLife, look.flip = 0.1, true, 0.45, 0.6, 2
	case 8: // Drain
		s := sign(9)
		p.zoom, p.zoomBass = -0.9, -0.5
		p.rot, p.rotMid, p.swirl = 0.6*s, 0.45*s, 2.2*s
		p.border, p.decay, p.clear, p.hole = 0.6, 0.9, 1.0, 0.04
		p.size, p.amp, p.pulse, p.pulseRate = 0.85, 0.1, 0.8, 2.5
		p.echo, p.echoZoom, p.hueDrift, p.kickRot = 0.7, 0.55, 0.1*s, 0.8*s
		look.tints, look.lobes, look.cycle, look.markR, look.flare = tints(5, 6, 1), 3.0, 2.0, 1.05, 0.55
	default: // Twist
		s := sign(10)
		p.zoom, p.zoomBass = 0.55, 1.3
		p.rot, p.rotMid, p.swirl = -1.4*s, -0.8*s, 3.4*s
		p.decay, p.hole, p.size, p.amp = 1.3, 0.08, 0.38, 0.1
		p.pulse, p.pulseRate, p.echo = 0.9, 3.0, 0.3
		p.hueDrift, p.kickZoom = 0.12*s, 0.6
		look.wave, look.mark = dwWaveDots, dwMarkRing
		look.tints, look.spread = tints(2, 3, 6), 0.5
		look.lobes, look.cycle, look.markR = 4+mvFloor(r(11)*3.999), 1.5, 0.14
		look.markLife, look.onWave, look.flip = 0.35, true, 3
	}

	grow := 0.88 + 0.24*r(31)
	swing := 0.85 + 0.3*r(32)
	p.size *= grow
	p.amp *= swing
	return p, look
}

type dwGeo struct {
	cx, cy, u, hw float32
}

type dwSym struct {
	cx, cy            float32
	mirror, quad, hex float32
	fold              int
}

func dwFoldKind(p *dwParams) ([4]uint32, int) {
	mirror := mvClamp(p.mirror, 0, 1)
	quad := mvClamp(p.quad, 0, 1)
	hex := mvClamp(p.hex, 0, 1)
	plain := max(float32(0), 1-mirror-quad-hex)
	w := [4]uint32{uint32(plain * 256), uint32(mirror * 256), uint32(quad * 256), uint32(hex * 256)}
	for i, v := range w {
		if v >= 256 {
			return w, i
		}
	}
	return w, 4
}

type dwCtx struct {
	g      dwGeo
	cx, cy float32
	sym    dwSym
	fine   float32
}

type dwFlow struct {
	cx, cy, u, inv, h     float32
	zoom, bump, zoomRad   float32
	rot, swirl            float32
	kickZoom, kickRot     float32
	warp, warpK           float32
	wobble                [4]float32
	globe, globeC, globeS float32
	globeR, globeK        float32
	vortex, vx, vy        float32
	dy, drip, dripAt      float32
	seed                  uint32
	lenses                [dwLenses][7]float32
	decay                 float32
}

func (f *dwFlow) source(x, y float32) (float32, float32) {
	qx, qy := (x-f.cx)*f.inv, (y-f.cy)*f.inv
	r2 := qx*qx + qy*qy
	near := 1.0 / (1.0 + 2.0*r2)
	ball := float32(2.0)
	if f.globe != 0 {
		ball = r2 * f.globeK
	}
	out := mvSmooth(0.9, 1.2, ball)
	z := f.zoom
	if f.zoomRad != 0 {
		z += f.zoomRad * mvSqrt(r2)
	}
	scale := mvExp(-(z*out + f.bump + f.kickZoom*near) * f.h)
	swirl := f.swirl * out
	a := -((f.rot*out + swirl/(1+4*r2)) + f.kickRot*near) * f.h
	c, s := mvCos(a), mvSin(a)
	px := scale * (c*qx - s*qy)
	py := scale * (s*qx + c*qy)
	if ball < 1 {
		depth := mvSqrt(1-ball) * f.globeR
		if px*f.globeS+depth*f.globeC >= 0 {
			px = px*f.globeC - depth*f.globeS
		} else {
			rim := mvSqrt(max(float32(0), f.globeR*f.globeR-py*py))
			if f.globe > 0 {
				px = -rim
			} else {
				px = rim
			}
		}
	}
	if f.warp != 0 {
		w := f.warp * f.h
		k := f.warpK
		px -= w * (mvSin(k*1.3*qy+f.wobble[0]) + 0.6*mvSin(k*0.9*(qx+qy)+f.wobble[1]))
		py -= w * (mvSin(k*1.1*qx+f.wobble[2]) + 0.6*mvSin(k*0.8*(qx-qy)+f.wobble[3]))
	}
	if f.vortex != 0 {
		for _, pair := range [2][2]float32{{f.vx, 1}, {-f.vx, -1}} {
			ex, ey := px-pair[0], py-f.vy
			va := -pair[1] * f.vortex * f.h / (1 + 6*(ex*ex+ey*ey))
			vc, vs := mvCos(va), mvSin(va)
			px, py = pair[0]+vc*ex-vs*ey, f.vy+vs*ex+vc*ey
		}
	}
	for i := range dwLenses {
		d := &f.lenses[i]
		if d[2] > 0 {
			ex, ey := px-d[0], py-d[1]
			lr2 := ex*ex + ey*ey
			if lr2 > d[5] && lr2 < d[6] {
				r := mvSqrt(lr2)
				t := (r - d[3]) * d[4]
				u := 1 - t*t
				k := d[2] * u * u / r
				px -= ex * k
				py -= ey * k
			}
		}
	}
	dy := f.dy
	if f.drip != 0 {
		n := dwLoopNoise(qx*3.4+f.dripAt, dwDripLoop, f.seed)
		dy -= f.drip * n * n
	}
	py -= dy * f.h
	return f.cx + px*f.u, f.cy + py*f.u
}

func (f *dwFlow) ahead(x, y float32) (float32, float32) {
	sx, sy := f.source(x, y)
	return 2*x - sx, 2*y - sy
}

func (f *dwFlow) twice(x, y float32) (float32, float32) {
	ax, ay := f.ahead(x, y)
	return f.ahead(ax, ay)
}

func dwFix(v float32) int32 {
	return int32(mvClamp(v, -30000, 30000) * dwFixScale)
}

func dwSample(lum []uint16, tint []uint8, bw, bh int, x, y int32, wrap uint32) (uint32, uint8) {
	ix, iy := int(x>>10), int(y>>10)
	if ix >= 0 && iy >= 0 && ix < bw-1 && iy < bh-1 {
		i := iy*bw + ix
		a, b := uint32(lum[i]), uint32(lum[i+1])
		c, d := uint32(lum[i+bw]), uint32(lum[i+bw+1])
		if a|b|c|d == 0 {
			return 0, tint[i]
		}
		fx, fy := uint32((x>>2)&255), uint32((y>>2)&255)
		gx, gy := 256-fx, 256-fy
		pa, pb, pc, pd := a*(gx*gy), b*(fx*gy), c*(gx*fy), d*(fx*fy)
		sum := pa + pb + pc + pd
		ha := tint[i]
		hb, hc, hd := tint[i+1], tint[i+bw], tint[i+bw+1]
		if hb == ha && hc == ha && hd == ha {
			return sum >> 16, ha
		}
		q := int32(sum >> 16)
		if q == 0 {
			return 0, ha
		}
		shift := int32(pb>>16)*dwTurn(ha, hb) + int32(pc>>16)*dwTurn(ha, hc) + int32(pd>>16)*dwTurn(ha, hd)
		return sum >> 16, uint8(int32(ha) + shift/q)
	}
	return dwEdge(lum, tint, bw, bh, float32(x)/dwFixScale, float32(y)/dwFixScale, wrap)
}

func dwEdge(lum []uint16, tint []uint8, bw, bh int, x, y float32, wrap uint32) (uint32, uint8) {
	if wrap == 0 && !(x > -1 && y > -1 && x < float32(bw) && y < float32(bh)) {
		return 0, 0
	}
	fx, fy := mvFloor(x), mvFloor(y)
	ix, iy := int(fx), int(fy)
	tx, ty := x-fx, y-fy
	weight := float32(wrap) / 256.0
	rem := func(v, m int) int {
		r := v % m
		if r < 0 {
			r += m
		}
		return r
	}
	get := func(c, r int) float32 {
		if c >= 0 && r >= 0 && c < bw && r < bh {
			return float32(lum[r*bw+c])
		}
		if wrap > 0 {
			return float32(lum[rem(r, bh)*bw+rem(c, bw)]) * weight
		}
		return 0
	}
	v := mvMix(mvMix(get(ix, iy), get(ix+1, iy), tx), mvMix(get(ix, iy+1), get(ix+1, iy+1), tx), ty)
	nc, nr := ix, iy
	if tx >= 0.5 {
		nc++
	}
	if ty >= 0.5 {
		nr++
	}
	if wrap > 0 {
		nc, nr = rem(nc, bw), rem(nr, bh)
	} else {
		nc = max(0, min(bw-1, nc))
		nr = max(0, min(bh-1, nr))
	}
	return uint32(v), tint[nr*bw+nc]
}

type dwSound struct {
	kick, hit, mid, treble, loud, rest float32
	amps                               [5]float32
}

func (s dwSound) blend(to dwSound, t float32) dwSound {
	out := dwSound{
		kick:   mvMix(s.kick, to.kick, t),
		hit:    mvMix(s.hit, to.hit, t),
		mid:    mvMix(s.mid, to.mid, t),
		treble: mvMix(s.treble, to.treble, t),
		loud:   mvMix(s.loud, to.loud, t),
		rest:   mvMix(s.rest, to.rest, t),
	}
	for i := range 5 {
		out.amps[i] = mvMix(s.amps[i], to.amps[i], t)
	}
	return out
}

func (s *dwSound) follow(to dwSound, h float32) {
	dwFollow(&s.kick, to.kick, h, 3.5)
	dwFollow(&s.hit, to.hit, h, 6.0)
	dwFollow(&s.mid, to.mid, h, 1.2)
	dwFollow(&s.treble, to.treble, h, 2.5)
	s.loud += (to.loud - s.loud) * (1 - mvExp(-3*h))
	dwApproach(&s.rest, to.rest, h/1.5)
	for i := range 5 {
		dwFollow(&s.amps[i], to.amps[i], h, 2.0)
	}
}

type dwTap struct {
	i0, i1 int
	f      uint32
}

type dwEchoTap struct {
	ok bool
	i  int
	f  uint32
}

type dreamWarpEngine struct {
	lum   [2][dwBufSize]uint16
	tint  [2][dwBufSize]uint8
	front int

	cols, rows int
	bw, bh     int
	scale      float32

	sound, heard, was dwSound
	lag, blend        float32
	flare, punch      float32
	flareSteps        uint32
	flares            uint32
	hueAt             float32
	beatAt            float32

	strokes  [dwStrokes]dwStroke
	clock    [dwClocks]float32
	dripAt   float32
	color    float32
	beam     float32
	globeAt  float32
	order    [dwPresets]uint8
	at       int
	beats    uint32
	sinceBt  float32
	sinceChg float32

	from, to         dwParams
	fromLook, toLook dwLook
	morph            float32
	due              float32
	sparks           uint32
	rainDue          float32
	pulses           uint32
	seed             uint32
	steps            uint32

	// Reusable scratch buffers to keep steady-state frames allocation-free.
	mesh   [dwMeshW * dwMeshH][2]int32
	mixed  [dwBufSize]uint16
	hues   [dwBufSize]uint8
	table  []dwTap
	etable []dwEchoTap
	curve  [256]uint16
	dither [64]uint16
	cross  [64]uint32
	inks   [16]uint8
	place  [256]uint8
	rises  [256]uint8
}

func newDreamWarpEngine() musicVisEngine {
	const seed uint32 = 0x44524541
	ord := dwOrder(seed)
	p, look := dwPreset(int(ord[0]), seed)
	calm := dwSound{rest: 1}
	e := &dreamWarpEngine{
		bw: 1, bh: 1, scale: 1,
		sound: calm, heard: calm, was: calm,
		blend: 1, flareSteps: math.MaxUint32, beatAt: -1,
		order: ord, from: p, to: p, fromLook: look, toLook: look,
		morph: 1, seed: seed,
	}
	for v := range 256 {
		t := max(float32(0), (float32(v)/255.0-dwGlowFloor)/(1.0-dwGlowFloor))
		e.curve[v] = uint16(3 * mvSqrt(t) * mvSqrt(mvSqrt(t)) * 64)
	}
	for k := range 64 {
		x, y := k%8, k/8
		e.dither[k] = uint16(mvBayer(x, y) * 64)
		e.cross[k] = uint32(mvBayer(y+3, x+5) * 256)
	}
	for k, hue := range mvHues {
		dim := mvInkDimOf(hue)
		e.inks[1+k] = dim
		e.inks[8+k] = hue
		e.place[dim] = uint8(1 + k)
		e.place[hue] = uint8(8 + k)
	}
	e.inks[15] = mvInkFG
	e.place[mvInkFG] = 15
	stepOf := func(pl int) int {
		switch {
		case pl == 0:
			return 0
		case pl <= 7:
			return 1
		case pl <= 14:
			return 2
		default:
			return 3
		}
	}
	for code := range 256 {
		nw, old := code>>4, code&15
		sn, so := stepOf(nw), stepOf(old)
		if sn > so {
			e.rises[code] = 1
		} else if nw != old && sn == so && sn > 0 {
			e.rises[code] = 2
		}
	}
	return e
}

func (e *dreamWarpEngine) resize(cols, rows int) {
	if cols == e.cols && rows == e.rows {
		return
	}
	hadPrev := e.cols > 0 && e.rows > 0
	oldGeo := e.geo()
	oldBW, oldBH := e.bw, e.bh

	s := max(float32(1), max(float32(cols)/float32(dwBufW), float32(rows)/float32(dwBufH)))
	side := func(n, most int) int {
		x := float32(n) / s
		w := mvFloor(x)
		r := int(w)
		if w < x {
			r++
		}
		return max(1, min(most, r))
	}
	e.cols, e.rows = cols, rows
	e.bw, e.bh = side(cols, dwBufW), side(rows, dwBufH)
	e.scale = s

	if !hadPrev {
		clear(e.lum[0][:])
		clear(e.lum[1][:])
		clear(e.tint[0][:])
		clear(e.tint[1][:])
		return
	}
	newGeo := e.geo()
	k := oldGeo.u / newGeo.u
	front, back := e.front, 1-e.front
	src, dst := e.lum[front][:], e.lum[back][:]
	tsrc, tdst := e.tint[front][:], e.tint[back][:]
	for row := range e.bh {
		y := oldGeo.cy + (float32(row)-newGeo.cy)*k
		for col := range e.bw {
			x := oldGeo.cx + (float32(col)-newGeo.cx)*k
			v, t := dwEdge(src, tsrc, oldBW, oldBH, x, y, 0)
			dst[row*e.bw+col] = uint16(min(v, 65535))
			tdst[row*e.bw+col] = t
		}
	}
	e.front = back
	copy(e.lum[front][:], e.lum[back][:])
	copy(e.tint[front][:], e.tint[back][:])
	place := func(p [2]float32) [2]float32 {
		return [2]float32{newGeo.cx + (p[0]-oldGeo.cx)/k, newGeo.cy + (p[1]-oldGeo.cy)/k}
	}
	for i := range e.strokes {
		e.strokes[i].mid = place(e.strokes[i].mid)
		for j := range e.strokes[i].n {
			e.strokes[i].pts[j] = place(e.strokes[i].pts[j])
		}
	}
}

func (e *dreamWarpEngine) geo() dwGeo {
	w, h := float32(e.cols), float32(e.rows)
	unit := max(float32(0.5), min(h*0.44, w*0.44))
	s := max(e.scale, float32(1))
	u := max(float32(0.5), unit/s)
	return dwGeo{
		cx: w*0.5/s - 0.5,
		cy: h*0.5/s - 0.5,
		u:  u,
		hw: float32(e.bw) * 0.5 / u,
	}
}

func (e *dreamWarpEngine) eased() float32 { return mvSmooth(0, 1, e.morph) }

func (e *dreamWarpEngine) current() dwParams {
	p := e.from.blend(e.to, e.eased())
	c := dwCalm(e.sound.loud)
	p.clear *= 1 - dwCalmClear*c
	p.flr *= 1 - 0.5*c
	p.decay *= 1 - p.calmDecay*c
	p.echo += (dwCalmEcho + p.calmEcho) * c
	p.echoZoom *= 1 + 0.25*c
	p.pulse *= 1 - 0.4*c
	p.wx += p.calmWx * mvSmooth(0.4, 1.0, c)
	return p.blend(dwRestParams(), e.sound.rest)
}

func (e *dreamWarpEngine) look() dwLook {
	if e.eased() >= 0.5 {
		return e.toLook
	}
	return e.fromLook
}

func (e *dreamWarpEngine) pace() float32 { return 0.4 + e.sound.loud }

func (e *dreamWarpEngine) morphTo(kind int) {
	e.from = e.from.blend(e.to, e.eased())
	e.fromLook = e.look()
	e.to, e.toLook = dwPreset(kind, e.seed)
	e.morph, e.beats, e.sinceChg = 0, 0, 0
}

func (e *dreamWarpEngine) nextPreset() {
	e.at = (e.at + 1) % dwPresets
	e.morphTo(int(e.order[e.at]))
}

func (e *dreamWarpEngine) tintFrom(look *dwLook, offset int, s float32) uint8 {
	whole := int(e.color) + offset
	step := mvSmooth(0.3, 0.7, mvFract(e.color))
	from, to := look.tints[whole%3], look.tints[(whole+1)%3]
	base := float32(from) + step*float32(dwTurn(from, to))
	along := 1 - mvAbs(2*s-1)
	return uint8(int32(base + along*look.spread*256))
}

func (e *dreamWarpEngine) tintAt(look *dwLook, s float32) uint8 {
	return e.tintFrom(look, 0, s)
}

func (e *dreamWarpEngine) grain() float32 { return e.sound.treble + 0.3*e.sound.mid }

func (e *dreamWarpEngine) ring(th float32) float32 {
	a, ph := e.sound.amps, e.clock[dwClkWave:dwClkWave+5]
	jitter := e.sound.treble * (mvUnit(e.steps) - 0.5) * 2
	grain := e.grain() * (dwLoopNoise(th*(24.0/mvTau), 24, e.steps) - 0.5)
	return a[0]*mvSin(2*th+ph[0]) + 0.8*a[1]*mvSin(3*th-ph[1]) + 0.6*a[2]*mvSin(5*th+ph[2]) -
		0.45*a[3]*mvSin(8*th-ph[3]) + 0.35*a[4]*mvSin(13*th+ph[4]+jitter) + grain
}

func (e *dreamWarpEngine) line(s float32) float32 {
	a, ph := e.sound.amps, e.clock[dwClkWave:dwClkWave+5]
	jitter := e.sound.treble * (mvUnit(e.steps^0x9e37) - 0.5) * 2
	grain := e.grain() * (mvNoise(s*30, e.steps) - 0.5)
	t := mvTau * s
	return a[0]*mvSin(t+ph[0]) + 0.8*a[1]*mvSin(1.7*t-ph[1]) + 0.6*a[2]*mvSin(3.1*t+ph[2]) -
		0.45*a[3]*mvSin(5.3*t-ph[3]) + 0.4*a[4]*mvSin(9.7*t+ph[4]+jitter) + grain
}

func (e *dreamWarpEngine) globeRadius(p *dwParams) float32 {
	c := 1 + dwGlobeCalm*dwCalm(e.sound.loud)
	return min(p.globeR*c, dwGlobeMax) * (1 + dwGlobeSwl*e.sound.kick)
}

func (e *dreamWarpEngine) onBall(p *dwParams, x *dwCtx, lat, lon float32) (float32, float32) {
	radius := e.globeRadius(p) * x.g.u
	return x.cx + p.wx*x.g.u + radius*mvCos(lat)*mvSin(lon), x.cy + p.wy*x.g.u + radius*mvSin(lat)
}

func (e *dreamWarpEngine) rain(x *dwCtx, a, b float32) (float32, float32) {
	top := x.cy / x.g.u
	bottom := (float32(e.bh) - x.cy) / x.g.u
	return 0.85 * x.g.hw * (2*a - 1), 0.85 * mvMix(-top, bottom, b)
}

func (e *dreamWarpEngine) point(look *dwLook, p *dwParams, x *dwCtx, s float32, twin bool) (float32, float32) {
	u := x.g.u
	ox, oy := x.cx+p.wx*u, x.cy+p.wy*u
	th := s * mvTau
	swell := (1 + p.swell*e.sound.kick) * dwCalmGrow(e.sound.loud)
	switch look.wave {
	case dwWaveCircle, dwWaveDots:
		r := p.size*swell + p.amp*e.ring(th)
		if look.lobes > 0 {
			r += p.size * 0.35 * mvSin(look.lobes*th+e.clock[dwClkFigure])
		}
		return ox + r*u*mvCos(th), oy + r*u*mvSin(th)
	case dwWaveArms:
		arms := max(float32(1), look.lobes)
		at := s * arms
		arm := mvFloor(at)
		out := at - arm
		r := p.size * swell * 0.1 * mvExp(2.3*out) * (1 + p.amp*e.ring(mvTau*out))
		a := mvTau*arm/arms + look.twist*out + e.clock[dwClkFigure]
		return ox + r*u*mvCos(a), oy + r*u*mvSin(a)
	case dwWaveRain:
		bits := math.Float32bits(s)
		dx, dy := e.rain(x, mvUnit(bits), mvUnit(bits^0x5bd1e995))
		return x.cx + dx*u, x.cy + dy*u
	case dwWaveFigure:
		k := p.size * swell * (1 + 0.5*p.amp*e.ring(th))
		return ox + k*u*mvSin(look.ratioA*th+e.clock[dwClkFigure]), oy + 0.75*k*u*mvSin(look.ratioB*th)
	case dwWaveGlobe:
		r := e.globeRadius(p) + p.amp*e.ring(th)
		return ox + r*u*mvCos(th), oy + r*u*mvSin(th)
	default: // Line, Twin
		along := 2*s - 1
		ends := mvSmooth(0, 0.1, s) * mvSmooth(0, 0.1, 1-s)
		side := float32(1)
		if twin {
			side = -1
		}
		swing := side * p.amp * swell * ends * e.line(s)
		return x.cx + along*p.size*x.g.hw*u, x.cy + side*p.wy*u + swing*u
	}
}

func (e *dreamWarpEngine) dab(x, y, a float32, tint uint8, r float32) {
	reach := r + 0.5
	c0, c1 := int(mvFloor(x-reach)), int(mvFloor(x+reach))+1
	r0, r1 := int(mvFloor(y-reach)), int(mvFloor(y+reach))+1
	if c1 < 0 || r1 < 0 || c0 >= e.bw || r0 >= e.bh || a <= 0 {
		return
	}
	soft := 1.0 / max(float32(0.25), 2*reach-1)
	lum, tints := e.lum[e.front][:], e.tint[e.front][:]
	full := a * 65535
	r2 := reach * reach
	for row := max(0, r0); row <= min(e.bh-1, r1); row++ {
		dy := float32(row) - y
		for col := max(0, c0); col <= min(e.bw-1, c1); col++ {
			dx := float32(col) - x
			w := mvClamp((r2-dx*dx-dy*dy)*soft, 0, 1)
			if w <= 0 {
				continue
			}
			v := uint32(full * w)
			i := row*e.bw + col
			if v > uint32(lum[i]) {
				lum[i] = uint16(min(v, 65535))
				tints[i] = tint
			}
		}
	}
}

func (e *dreamWarpEngine) pen(x, y, a float32, tint uint8, r float32, sym *dwSym) {
	switch sym.fold {
	case 1:
		e.dab(sym.cx+mvAbs(x-sym.cx), y, a, tint, r)
		return
	case 2:
		e.dab(sym.cx+mvAbs(x-sym.cx), sym.cy+mvAbs(y-sym.cy), a, tint, r)
		return
	case 3:
		fx, fy := dwHexFold(x-sym.cx, y-sym.cy)
		e.dab(sym.cx+fx, sym.cy+fy, a, tint, r)
		return
	}
	e.dab(x, y, a, tint, r)
	mx, my := 2*sym.cx-x, 2*sym.cy-y
	side := min(float32(1), sym.mirror+sym.quad)
	if side > 0.02 {
		e.dab(mx, y, a*side, tint, r)
	}
	if sym.quad > 0.02 {
		e.dab(x, my, a*sym.quad, tint, r)
		e.dab(mx, my, a*sym.quad, tint, r)
	}
	if sym.hex > 0.02 {
		dx, dy := x-sym.cx, y-sym.cy
		for k, cs := range dwHexTurns {
			for m, ey := range [2]float32{dy, -dy} {
				if k+m > 0 {
					e.dab(sym.cx+cs[0]*dx-cs[1]*ey, sym.cy+cs[1]*dx+cs[0]*ey, a*sym.hex, tint, r)
				}
			}
		}
	}
}

func (e *dreamWarpEngine) segment(fx, fy, tx, ty, a float32, tint uint8, r float32, sym *dwSym) {
	dx, dy := tx-fx, ty-fy
	gap := max(float32(1), 0.8*r)
	n := min(64, int(mvSqrt(dx*dx+dy*dy)/gap)+1)
	for j := range n {
		t := float32(j) / float32(n)
		e.pen(fx+dx*t, fy+dy*t, a, tint, r, sym)
	}
}

func (e *dreamWarpEngine) strokeWave(look *dwLook, p *dwParams, x *dwCtx, a, r float32) {
	if a <= 0.004 || look.wave == dwWaveRain {
		return
	}
	if look.wave == dwWaveArms {
		e.arms(look, p, x, a, r)
		return
	}
	if look.wave == dwWaveDots {
		pr := (r + 0.25) * (1 + dwCalmPen*dwCalm(e.sound.loud))
		for k := range dwDots {
			s := float32(k) / float32(dwDots)
			px, py := e.point(look, p, x, s, false)
			e.pen(px, py, a, e.tintAt(look, s), pr, &x.sym)
		}
		return
	}
	type lineSpec struct{ twin, closed bool }
	var lines [2]lineSpec
	nLines := 1
	switch look.wave {
	case dwWaveTwin:
		lines = [2]lineSpec{{false, false}, {true, false}}
		nLines = 2
	case dwWaveLine:
		lines[0] = lineSpec{false, false}
	default:
		lines[0] = lineSpec{false, true}
	}
	for li := range nLines {
		ls := lines[li]
		lx, ly := e.point(look, p, x, 0, ls.twin)
		for k := 1; k <= dwSegments; k++ {
			s := float32(k) / float32(dwSegments)
			qs := s
			if ls.closed && k == dwSegments {
				qs = 0
			}
			nx, ny := e.point(look, p, x, qs, ls.twin)
			e.segment(lx, ly, nx, ny, a, e.tintAt(look, s), r, &x.sym)
			lx, ly = nx, ny
		}
		if !ls.closed {
			e.pen(lx, ly, a, e.tintAt(look, 1), r, &x.sym)
		}
	}
	if look.wave == dwWaveGlobe {
		e.meridians(look, p, x, a, r)
	}
}

func (e *dreamWarpEngine) arms(look *dwLook, p *dwParams, x *dwCtx, a, r float32) {
	arms := max(1, int(look.lobes))
	per := dwSegments / arms
	for arm := range arms {
		at := func(j int) float32 {
			return (float32(arm) + 0.999*float32(j)/float32(per)) / float32(arms)
		}
		lx, ly := e.point(look, p, x, at(0), false)
		for j := 1; j <= per; j++ {
			s := at(j)
			out := float32(j) / float32(per)
			nx, ny := e.point(look, p, x, s, false)
			e.segment(lx, ly, nx, ny, a*(1-0.45*out), e.tintAt(look, s), r*(1.2-0.5*out), &x.sym)
			lx, ly = nx, ny
		}
	}
	ox, oy := x.cx+p.wx*x.g.u, x.cy+p.wy*x.g.u
	core := (0.05 + 0.08*e.sound.kick) * x.g.u
	e.pen(ox, oy, a*(1-0.85*e.flare), e.tintAt(look, 0), core, &x.sym)
}

func (e *dreamWarpEngine) meridians(look *dwLook, p *dwParams, x *dwCtx, a, r float32) {
	const lineN = dwSegments / 2
	var pts [lineN + 1][2]float32
	for k := range dwMeridians {
		lon := dwWrap(e.globeAt+mvTau*float32(k)/float32(dwMeridians)+mvTau*0.25) - mvTau*0.25
		near := mvCos(lon)
		if lon > mvTau*0.25 || near < 0.05 {
			continue
		}
		light := a * (0.25 + 0.75*near)
		tint := e.tintFrom(look, k%3, float32(k)/float32(dwMeridians))
		for j := range lineN + 1 {
			s := float32(j) / float32(lineN)
			swing := p.amp * mvSmooth(0, 0.15, s) * mvSmooth(0, 0.15, 1-s) * e.line(s) * x.g.u
			px, py := e.onBall(p, x, (s-0.5)*2.9, lon)
			pts[j] = [2]float32{px + near*swing, py}
		}
		for j := 1; j <= lineN; j++ {
			e.segment(pts[j-1][0], pts[j-1][1], pts[j][0], pts[j][1], light, tint, r*(0.6+0.4*near), &x.sym)
		}
	}
}

func (e *dreamWarpEngine) launch(st dwStroke, sym *dwSym) {
	strongCount := 0
	for i := range e.strokes {
		if e.strokes[i].live() && e.strokes[i].strong {
			strongCount++
		}
	}
	full := st.strong && strongCount >= dwStrongMax
	slot := 0
	most := float32(-1)
	for i := range e.strokes {
		s := &e.strokes[i]
		if full {
			if s.live() && s.strong && s.age > most {
				slot, most = i, s.age
			}
			continue
		}
		if !s.live() {
			slot = i
			break
		}
		worn := s.age / s.life
		if worn > most {
			slot, most = i, worn
		}
	}
	e.strokes[slot] = st
	e.drawStroke(&st, sym)
}

func (e *dreamWarpEngine) mark(x *dwCtx, p *dwParams) {
	look := e.look()
	n := e.flares
	r := func(k uint32) float32 { return mvUnit(mvHash2(n, k)) }
	if p.drops > 0.05 && n%2 == 1 {
		hue := look.tints[(n/2)%3] + 24
		strength := (0.3 + 0.7*min(e.sound.loud, float32(1))) * mvClamp(p.drops, 0, 1)
		ax, ay := e.rain(x, r(1), r(2))
		e.dropAt(x, ax, ay, hue, strength, true, 0)
	}
	if look.markR <= 0 {
		return
	}
	s := 0.12 + 0.76*r(3)
	var cx, cy float32
	if look.onWave && look.wave == dwWaveGlobe {
		cx, cy = e.onBall(p, x, (r(4)-0.5)*2.2, (r(7)-0.5)*2.0)
	} else if look.onWave {
		cx, cy = e.point(&look, p, x, s, look.wave == dwWaveTwin && r(4) < 0.5)
	} else {
		cx, cy = x.cx, x.cy
	}
	size := look.markR * x.g.u * (1 + 0.5*e.sound.kick)
	hue := e.tintFrom(&look, 1, s)
	light := 0.95 * dwBeatGain(e.sound.loud)
	st := dwStroke{kind: look.mark, mid: [2]float32{cx, cy}, hue: hue, light: light, pen: 0.8 * x.fine}
	switch look.mark {
	case dwMarkRing, dwMarkRipple:
		for k := range dwStrokePts {
			th := mvTau * float32(k) / float32(dwStrokePts)
			st.pts[k] = [2]float32{cx + size*mvCos(th), cy + size*mvSin(th)}
		}
		st.kind, st.n, st.spread, st.swell, st.life = dwMarkRing, dwStrokePts, 0.3, 0.5, 1.2
	case dwMarkBurst:
		hex := p.hex > 0.5
		turn, root := mvTau*r(6), float32(0.6)
		if hex {
			turn, root = 0, 0.35
		}
		for k := range dwBurst {
			th := turn + mvTau*float32(k)/float32(dwBurst)
			c, sn := mvCos(th), mvSin(th)
			for j := range dwRay {
				d := size * mvMix(root, 1, float32(j)/float32(dwRay-1))
				st.pts[dwRay*k+j] = [2]float32{cx + d*c, cy + d*sn}
			}
		}
		st.n, st.spread, st.swell, st.life, st.pen = dwRay*dwBurst, 0.8, 0.4, 0.9, 0.6*x.fine
		if hex {
			st.spread, st.life, st.pen, st.fade, st.light = 1.2, 0.5, 0.4*x.fine, dwFadeFast, 1.3*light
		}
	}
	if look.markLife > 0 {
		st.life = look.markLife
	}
	e.launch(st, &x.sym)
}

func (e *dreamWarpEngine) sendRing(look *dwLook, p *dwParams, x *dwCtx, light float32) {
	hue := e.tintAt(look, 0)
	pen := (0.35 + 0.4*e.sound.loud) * x.fine
	st := dwStroke{
		kind: dwMarkRing, mid: [2]float32{x.cx, x.cy},
		hue: hue, light: light, fade: dwFadeHold, pen: pen,
		n: dwStrokePts, swell: 0.9, life: 4.0,
	}
	for k := range dwStrokePts {
		px, py := e.point(look, p, x, float32(k)/float32(dwStrokePts), false)
		st.pts[k] = [2]float32{px, py}
	}
	e.launch(st, &x.sym)
}

func (e *dreamWarpEngine) fly(half *dwFlow, x *dwCtx, h float32) {
	bw, bh := float32(e.bw), float32(e.bh)
	for k := range dwStrokes {
		st := e.strokes[k]
		if !st.live() {
			continue
		}
		st.age += h
		push := st.spread * half.u * h
		mid := st.mid
		mx, my := half.twice(mid[0], mid[1])
		st.mid = [2]float32{mx, my}
		inside := false
		jump := float32(0)
		for i := range st.n {
			pt := st.pts[i]
			px, py := half.twice(pt[0], pt[1])
			jump = max(jump, mvAbs(px-pt[0])+mvAbs(py-pt[1]))
			dx, dy := pt[0]-mid[0], pt[1]-mid[1]
			d := mvSqrt(dx*dx + dy*dy)
			if push > 0 && d > 0.01 {
				px += push * dx / d
				py += push * dy / d
			}
			st.pts[i] = [2]float32{px, py}
			if px > -8 && py > -8 && px < bw+8 && py < bh+8 {
				inside = true
			}
		}
		if !inside || jump > dwJump*half.u {
			st.life = 0
		}
		e.strokes[k] = st
		if st.live() {
			e.drawStroke(&st, &x.sym)
		}
	}
}

func (e *dreamWarpEngine) drawStroke(st *dwStroke, sym *dwSym) {
	left := 1 - st.age/st.life
	var fade float32
	switch st.fade {
	case dwFadeLine:
		fade = left
	case dwFadeHold:
		fade = left * (2 - left)
	case dwFadeFast:
		fade = left * left
	}
	a, pen := st.light*fade, st.pen*(1+st.swell*st.age)
	switch st.kind {
	case dwMarkRing:
		for i := range st.n {
			p, q := st.pts[i], st.pts[(i+1)%st.n]
			e.segment(p[0], p[1], q[0], q[1], a, st.hue, pen, sym)
		}
	case dwMarkBurst:
		for base := 0; base+dwRay <= st.n; base += dwRay {
			for j := 1; j < dwRay; j++ {
				fall := 1 - 0.25*float32(j-1)
				p, q := st.pts[base+j-1], st.pts[base+j]
				e.segment(p[0], p[1], q[0], q[1], a*fall, st.hue, pen*(0.7+0.3*fall), sym)
			}
		}
	case dwMarkRipple:
		e.ripple(st, a, pen, sym)
	}
}

func (e *dreamWarpEngine) ripple(st *dwStroke, a, pen float32, sym *dwSym) {
	mx, my := st.mid[0], st.mid[1]
	n := st.n
	reach := st.reach()
	if reach <= 0 {
		return
	}
	gap := (dwRingGap + dwGapGrow*st.age) * e.geo().u
	pen *= 1 + dwRipSwell*e.sound.kick
	for k, light := range dwRings {
		radius := reach - float32(k)*gap
		if radius < 0.5*max(gap, float32(1)) {
			break
		}
		if k > 0 {
			light *= mvSmooth(0.4*gap, 1.2*gap, radius)
		}
		scale := radius / reach
		for i := range n {
			p, q := st.pts[i], st.pts[(i+1)%n]
			nx, ny := 0.5*(p[0]+q[0])-mx, 0.5*(p[1]+q[1])-my
			face := max(float32(0), (nx*dwLamp[0]+ny*dwLamp[1])/max(float32(1e-3), mvSqrt(nx*nx+ny*ny)))
			lit := dwShade + (1-dwShade)*face
			e.segment(
				mx+(p[0]-mx)*scale, my+(p[1]-my)*scale,
				mx+(q[0]-mx)*scale, my+(q[1]-my)*scale,
				a*light*lit, st.hue, pen*(0.6+0.6*face), sym,
			)
		}
	}
}

func (e *dreamWarpEngine) dropAt(x *dwCtx, ax, ay float32, hue uint8, strength float32, strong bool, age float32) {
	speed, life, start := dwRainSpeed, dwRainLife, dwRainStart
	if strong {
		speed, life, start = dwDropSpeed, dwDropLife, dwDropStart
	}
	cx, cy := x.cx+ax*x.g.u, x.cy+ay*x.g.u
	r0 := (start + speed*age) * x.g.u
	st := dwStroke{
		kind: dwMarkRipple, mid: [2]float32{cx, cy}, hue: hue, light: strength,
		fade: dwFadeFast, strong: strong, pen: 0.5 * x.fine,
		n: dwStrokePts, spread: speed, swell: 0.15, age: age, life: life,
	}
	for k := range dwStrokePts {
		th := mvTau * float32(k) / float32(dwStrokePts)
		st.pts[k] = [2]float32{cx + r0*mvCos(th), cy + r0*mvSin(th)}
	}
	e.launch(st, &x.sym)
}

func (e *dreamWarpEngine) lenses(p *dwParams, x *dwCtx, h float32) [dwLenses][7]float32 {
	var out [dwLenses][7]float32
	weight := mvClamp(p.drops, 0, 1)
	if weight <= 0 {
		return out
	}
	u := x.g.u
	idx := 0
	for i := range e.strokes {
		st := &e.strokes[i]
		if !st.live() || st.kind != dwMarkRipple {
			continue
		}
		left := 1 - st.age/st.life
		reach := st.reach() / u
		inner, outer := max(float32(0), reach-dwCrest), reach+dwCrest
		push := weight * dwPush * st.light * left * h
		out[idx] = [7]float32{(st.mid[0] - x.cx) / u, (st.mid[1] - x.cy) / u, push, reach, 1 / dwCrest, inner * inner, outer * outer}
		idx++
		if idx >= dwLenses {
			break
		}
	}
	return out
}

func (e *dreamWarpEngine) border(a float32, tint uint8) {
	bw, bh := e.bw, e.bh
	v := uint16(mvClamp(a, 0, 1) * 65535)
	lum, tints := e.lum[e.front][:], e.tint[e.front][:]
	light := func(col, row float32) {
		c, r := int(mvFloor(col+0.5)), int(mvFloor(row+0.5))
		if c >= 0 && r >= 0 && c < bw && r < bh {
			i := r*bw + c
			if v > lum[i] {
				lum[i], tints[i] = v, tint
			}
		}
	}
	mx, my := 0.5*float32(bw-1), 0.5*float32(bh-1)
	ax, ay := max(float32(0.5), dwRim*mx), max(float32(0.5), dwRim*my)
	for col := range bw {
		q := (float32(col) - mx) / ax
		dy := ay * mvSqrt(max(float32(0), 1-q*q))
		light(float32(col), my-dy)
		light(float32(col), my+dy)
	}
	for row := range bh {
		q := (float32(row) - my) / ay
		dx := ax * mvSqrt(max(float32(0), 1-q*q))
		light(mx-dx, float32(row))
		light(mx+dx, float32(row))
	}
}

func (e *dreamWarpEngine) ctx(p *dwParams) dwCtx {
	g := e.geo()
	cx := g.cx + p.drift*mvSin(e.clock[dwClkDrift])*g.u
	cy := g.cy + 0.6*p.drift*mvSin(e.clock[dwClkDrift+1])*g.u
	_, fk := dwFoldKind(p)
	fold := 0
	if fk >= 1 && fk <= 3 && e.flare < 0.3 {
		fold = fk
	}
	sym := dwSym{
		cx: cx, cy: cy,
		mirror: mvClamp(p.mirror, 0, 1),
		quad:   mvClamp(p.quad, 0, 1),
		hex:    mvClamp(p.hex, 0, 1),
		fold:   fold,
	}
	return dwCtx{g: g, cx: cx, cy: cy, sym: sym, fine: mvClamp(g.u/dwFineUnit, 0.4, 1)}
}

func (e *dreamWarpEngine) sparkle(h float32, p *dwParams, x *dwCtx) {
	e.due += 260 * e.sound.treble * e.sound.treble * (1 - e.sound.rest) * h
	look := e.look()
	thrown := 0
	for e.due >= 1 && thrown < 16 {
		e.due--
		thrown++
		n := e.sparks
		e.sparks++
		s := mvUnit(mvHash2(n, 0x5bd1))
		px, py := e.point(&look, p, x, s, false)
		ox := (mvUnit(mvHash2(n, 0x77)) - 0.5) * 5
		oy := (mvUnit(mvHash2(n, 0x78)) - 0.5) * 5
		hue := e.tintAt(&look, s) + 128
		e.pen(px+ox*x.fine, py+oy*x.fine, 0.95, hue, 0.4*x.fine, &x.sym)
	}
	e.due = min(e.due, float32(4))
}

func (e *dreamWarpEngine) flow(p *dwParams, x *dwCtx, h float32) dwFlow {
	s := e.sound
	motion := 0.55 + 0.5*s.loud
	ph := e.clock
	radius := e.globeRadius(p)
	spin := float32(0)
	if radius > 0.05 {
		spin = p.globe * (0.6 + 0.8*s.mid) * motion * h
	}
	return dwFlow{
		cx: x.cx, cy: x.cy, u: x.g.u, inv: 1 / x.g.u, h: h,
		zoom: p.zoom * motion, bump: p.zoomBass * s.kick,
		zoomRad:  p.zoomRad * motion,
		rot:      p.rot*motion + p.rotMid*s.mid,
		swirl:    p.swirl * motion,
		kickZoom: p.kickZoom * e.punch, kickRot: p.kickRot * e.punch,
		warp: p.warp * (0.45 + 1.1*s.mid), warpK: p.warpScale,
		wobble: [4]float32{ph[0], ph[1], ph[2], ph[3]},
		globe:  spin, globeC: mvCos(spin), globeS: mvSin(spin),
		globeR: radius, globeK: 1 / max(float32(0.0025), radius*radius),
		vortex: p.vortex * motion,
		vx:     p.vortexD * (1 + 0.15*mvSin(ph[dwClkSway])),
		vy:     0.25 * mvSin(ph[dwClkSpin]),
		dy:     p.dy * motion, drip: p.drip * motion, dripAt: e.dripAt,
		seed: e.seed, lenses: e.lenses(p, x, h),
		decay: p.decay * dwFadePace(s.loud),
	}
}

func (e *dreamWarpEngine) warp(fl *dwFlow, p *dwParams) {
	bw, bh := e.bw, e.bh
	mw, mh := (bw-1)/dwMesh+2, (bh-1)/dwMesh+2
	for n := range mh {
		for m := range mw {
			x, y := fl.source(float32(m*dwMesh), float32(n*dwMesh))
			e.mesh[n*dwMeshW+m] = [2]int32{dwFix(x), dwFix(y)}
		}
	}
	var fades [64]uint32
	clr := mvClamp(p.clear, 0, dwClearRate)
	glare := mvClamp(p.glare, 0, dwClearRate)
	for i := range 64 {
		faint := max(float32(0), 1-float32(i)/(64*dwHaze))
		bright := float32(i) / 63.0
		fades[i] = uint32(mvExp(-(fl.decay+clr*faint*faint+glare*bright*bright)*fl.h) * 65536)
	}
	floorStep := uint32(dwFadeFloor*mvClamp(p.flr, 0, 4)*fl.h*65535) + 1
	carry := e.hueAt + p.hueDrift*256*fl.h
	whole := mvFloor(carry)
	e.hueAt = carry - whole
	drift := uint8(int32(whole))
	wrap := uint32(mvClamp(p.wrap, 0, 1) * 256)
	weights, kind := dwFoldKind(p)
	cx, cy := dwFix(fl.cx), dwFix(fl.cy)
	front, back := e.front, 1-e.front
	src, dst := e.lum[front][:], e.lum[back][:]
	tsrc, tdst := e.tint[front][:], e.tint[back][:]

	var line [dwMeshW][2]int32
	iabs := func(v int32) int32 {
		if v < 0 {
			return -v
		}
		return v
	}
	hexPt := func(x, y int32) (int32, int32) {
		hx, hy := dwHexFold(float32(x-cx), float32(y-cy))
		return cx + int32(hx), cy + int32(hy)
	}
	for j := range bh {
		n := j / dwMesh
		ty := int32(j % dwMesh)
		for m := range mw {
			a, b := e.mesh[n*dwMeshW+m], e.mesh[(n+1)*dwMeshW+m]
			line[m] = [2]int32{a[0] + (((b[0] - a[0]) * ty) >> 2), a[1] + (((b[1] - a[1]) * ty) >> 2)}
		}
		rowOff := j * bw
		for m := 0; m*dwMesh < bw; m++ {
			a, b := line[m], line[m+1]
			sx, sy := (b[0]-a[0])>>2, (b[1]-a[1])>>2
			x, y := a[0], a[1]
			end := min(bw, (m+1)*dwMesh)
			for col := m * dwMesh; col < end; col++ {
				var v uint32
				var t uint8
				switch kind {
				case 0:
					v, t = dwSample(src, tsrc, bw, bh, x, y, wrap)
				case 1:
					v, t = dwSample(src, tsrc, bw, bh, cx+iabs(x-cx), y, wrap)
				case 2:
					v, t = dwSample(src, tsrc, bw, bh, cx+iabs(x-cx), cy+iabs(y-cy), wrap)
				case 3:
					hx, hy := hexPt(x, y)
					v, t = dwSample(src, tsrc, bw, bh, hx, hy, wrap)
				default:
					fx, fy := cx+iabs(x-cx), cy+iabs(y-cy)
					hx, hy := x, y
					if weights[3] > 0 {
						hx, hy = hexPt(x, y)
					}
					pts := [4][2]int32{{x, y}, {fx, y}, {fx, fy}, {hx, hy}}
					var sum, bestV uint32
					var bestT uint8
					for k, pt := range pts {
						w := weights[k]
						if w == 0 {
							continue
						}
						sv, st := dwSample(src, tsrc, bw, bh, pt[0], pt[1], wrap)
						wv := sv * w
						sum += wv
						if wv >= bestV {
							bestV, bestT = wv, st
						}
					}
					v, t = sum>>8, bestT
				}
				faded := (v * fades[min(v>>10, 63)]) >> 16
				if faded > floorStep {
					dst[rowOff+col] = uint16(faded - floorStep)
				} else {
					dst[rowOff+col] = 0
				}
				tdst[rowOff+col] = t + drift
				x += sx
				y += sy
			}
		}
	}
	e.front = back
	if p.hole > 0.005 {
		e.darken(fl.cx, fl.cy, p.hole*fl.u, fl.h)
	}
}

func (e *dreamWarpEngine) darken(cx, cy, radius, h float32) {
	reach := int(radius) + 1
	col0, row0 := int(cx), int(cy)
	inv := 1 / max(float32(0.25), radius*radius)
	lum := e.lum[e.front][:]
	for row := max(0, row0-reach); row <= min(e.bh-1, row0+reach); row++ {
		for col := max(0, col0-reach); col <= min(e.bw-1, col0+reach); col++ {
			dx, dy := float32(col)-cx, float32(row)-cy
			near := 1 - (dx*dx+dy*dy)*inv
			if near > 0 {
				i := row*e.bw + col
				lum[i] = uint16(float32(lum[i]) * mvExp(-14*near*h))
			}
		}
	}
}

func (e *dreamWarpEngine) advance(h float32, mark bool) {
	pace := e.pace()
	wobble := pace * e.current().warpSpeed
	for i := range dwClocks {
		rate := pace
		if i == dwClkBreath {
			rate = 1
		} else if i < dwClkWobbles {
			rate = wobble
		}
		e.clock[i] = dwWrap(e.clock[i] + h*dwSpeeds[i]*rate)
	}
	for k := range 5 {
		at := dwClkWave + k
		e.clock[at] = dwWrap(e.clock[at] + h*dwSpeeds[at]*3*e.sound.amps[k])
	}
	e.dripAt += h * dwDripSpeed * pace
	if e.dripAt >= float32(dwDripLoop) {
		e.dripAt -= float32(dwDripLoop)
	}
	cycle := mvMix(e.fromLook.cycle, e.toLook.cycle, e.eased())
	e.color += h * cycle * (0.5 + 0.8*e.sound.loud)
	if e.color >= 3 {
		e.color -= 3
	}
	e.morph = min(float32(1), e.morph+h/dwMorph)
	e.steps++

	p := e.current()
	x := e.ctx(&p)
	fl := e.flow(&p, &x, h)
	e.warp(&fl, &p)
	e.globeAt = dwWrap(e.globeAt + fl.globe)
	look := e.look()
	before := e.beam
	e.beam = dwWrap(e.beam + h*mvTau*p.pulseRate*(0.6+0.4*e.sound.loud))
	peak := dwWrap(e.beam-mvTau*0.25) < dwWrap(before-mvTau*0.25)
	wave := 0.5 + 0.5*mvSin(e.beam)
	w2 := wave * wave
	w6 := w2 * w2 * w2
	narrow := 0.04 + 0.96*w6
	gated := 0.04 + 0.96*mvMix(w6, w6*w6*w2*w2, mvClamp(p.gate, 0, 1))
	beam := mvMix(1, gated, mvClamp(p.pulse, 0, 1))

	s := e.sound
	if p.border > 0.02 {
		e.border(p.border*narrow*(0.6+0.4*s.kick), look.tints[int(e.color)%3])
	}
	base := mvClamp(0.4+0.3*s.loud+0.15*s.treble+0.4*s.hit, 0, 0.92) * beam
	flare := e.flare * mvMix(e.fromLook.flare, e.toLook.flare, e.eased()) * dwBeatGain(s.loud)
	a := mvMix(base, 1, flare) * (1 - s.rest) * (1 - dwCalmDim*dwCalm(s.loud))
	pen := p.pen * (0.6 + 0.2*s.loud + 0.4*s.kick + 0.75*flare) * x.fine
	ea := e.eased()
	if e.fromLook == e.toLook || ea >= 0.999 {
		e.strokeWave(&e.toLook, &p, &x, a, pen)
	} else {
		e.strokeWave(&e.fromLook, &p, &x, a*(1-ea), pen)
		e.strokeWave(&e.toLook, &p, &x, a*ea, pen)
	}
	if s.rest > 0.01 {
		radius := (dwRestR + 0.06*mvSin(e.clock[dwClkBreath])) * x.g.u
		tint, spin := e.toLook.tints[0], e.clock[dwClkSpin]
		lx, ly := x.cx+radius, x.cy
		for k := 1; k <= 64; k++ {
			th := mvTau * float32(k) / 64.0
			nx, ny := x.cx+radius*mvCos(th), x.cy+radius*mvSin(th)
			arc := 0.5 + 0.5*mvSin(3*th+spin)
			e.segment(lx, ly, nx, ny, (0.1+0.42*arc*arc)*s.rest, tint, 4.5*x.fine, &x.sym)
			lx, ly = nx, ny
		}
	}
	half := e.flow(&p, &x, 0.5*h)
	half.lenses = [dwLenses][7]float32{}
	e.fly(&half, &x, h)
	if mark {
		e.mark(&x, &p)
	}
	if look.fly && peak && a > 0.05 {
		e.sendRing(&look, &p, &x, min(a, float32(0.9)))
	}
	if p.drops > 0.05 && a > 0.05 {
		dry := mvMix(1, dwDryRain, mvSmooth(1, 2, e.sinceBt))
		e.rainDue += h * dwRainRate * (0.8 + 0.2*min(e.sound.loud, float32(1))) * dry
	}
	if e.rainDue >= 1 {
		e.rainDue = min(e.rainDue-1, float32(1))
		e.pulses++
		r := func(k uint32) float32 { return mvUnit(mvHash2(e.pulses, k)) }
		quarter := [4]float32{0, 3, 1, 2}[e.pulses%4]
		ax, ay := e.rain(&x, 0.25*(quarter+r(1)), r(2))
		strength := (0.6 + 0.6*min(e.sound.loud, float32(1))) * (1 - e.sound.rest) * mvClamp(p.drops, 0, 1)
		e.dropAt(&x, ax, ay, e.tintAt(&look, 0), strength, false, 0)
	}
	e.sparkle(h, &p, &x)
}

func (e *dreamWarpEngine) echo() (uint32, float32, float32) {
	p := e.current()
	fade := float32(1)
	if e.fromLook.flip != e.toLook.flip {
		fade = mvAbs(2*e.eased() - 1)
	}
	alpha := uint32(mvClamp(p.echo, 0, 1) * fade * 256)
	k := 1 / max(float32(0.5), p.echoZoom+dwEchoPump*e.sound.kick)
	flip := e.look().flip
	kx, ky := k, k
	if flip&1 != 0 {
		kx = -k
	}
	if flip&2 != 0 {
		ky = -k
	}
	return alpha, kx, ky
}

func (e *dreamWarpEngine) draw(in *musicVisInput, canvas *musicVisCanvas) {
	cols, rows := canvas.cols, canvas.rows
	if cols == 0 || rows == 0 {
		return
	}
	e.resize(cols, rows)

	dt := mvClamp(in.dt, 0, 0.1)
	e.was = e.heard
	bass := dwMean(in, 0, 0.1)
	quiet := !in.playing || e.sound.loud < 0.03
	restVal := float32(0)
	if quiet {
		restVal = 1
	}
	heard := dwSound{
		kick:   bass,
		hit:    bass,
		mid:    dwMean(in, 0.15, 0.5),
		treble: dwMean(in, 0.55, 1.0),
		loud:   in.loudness,
		rest:   restVal,
		amps: [5]float32{
			dwMean(in, 0.0, 0.1),
			dwMean(in, 0.1, 0.25),
			dwMean(in, 0.25, 0.45),
			dwMean(in, 0.45, 0.7),
			dwMean(in, 0.7, 1.0),
		},
	}
	e.heard = heard
	e.sinceBt = min(e.sinceBt+dt, dwTimerMax)
	e.sinceChg = min(e.sinceChg+dt, dwTimerMax)
	if e.beatAt >= 0 {
		e.beatAt = min(e.beatAt+dt, dwTimerMax)
	}
	if in.beat {
		e.sinceBt, e.beatAt = 0, 0
	}
	if e.sinceBt >= dwNoBeat && e.sinceChg >= dwNoBeat {
		e.nextPreset()
	}

	ahead := e.lag + dt
	count := min(dwStepsMax, int(max(float32(0), -mvFloor(1e-3-ahead/dwStep))))
	for k := range count {
		before := ahead - float32(k+1)*dwStep
		at := float32(1)
		if dt > 0 {
			at = mvClamp(1-before/dt, 0, 1)
		}
		target := e.was.blend(e.heard, at)
		e.sound.follow(target, dwStep)
		if e.flareSteps < math.MaxUint32 {
			e.flareSteps++
		}
		mark := false
		if e.beatAt >= 0 && e.beatAt >= before {
			e.beatAt = -1
			if e.flareSteps >= dwGapSteps {
				mark = true
				e.flareSteps = 0
				e.flares++
				e.beats++
				if e.beats >= dwBeats {
					e.nextPreset()
				}
			}
		}
		age := float32(e.flareSteps) * dwStep
		e.flare, e.punch = dwFlareAt(age), dwPunchAt(age)
		e.advance(dwStep, mark)
	}
	e.lag = mvClamp(ahead-float32(count)*dwStep, -dwStep, 0)
	e.blend = mvClamp(1+e.lag/dwStep, 0, 1)

	e.paint(canvas)
}

func (e *dreamWarpEngine) paint(canvas *musicVisCanvas) {
	cols, rows, bw, bh := canvas.cols, canvas.rows, e.bw, e.bh
	front, back := e.front, 1-e.front
	weight := uint32(e.blend * 256)
	var lum []uint16
	var tints []uint8
	n := bw * bh
	if weight >= 256 {
		lum = e.lum[front][:n]
		tints = e.tint[front][:n]
	} else {
		nl, ol := e.lum[front][:n], e.lum[back][:n]
		nh, oh := e.tint[front][:n], e.tint[back][:n]
		for i := range n {
			a, b := uint32(nl[i])*weight, uint32(ol[i])*(256-weight)
			e.mixed[i] = uint16((a + b) >> 8)
			if a >= b {
				e.hues[i] = nh[i]
			} else {
				e.hues[i] = oh[i]
			}
		}
		lum = e.mixed[:n]
		tints = e.hues[:n]
	}

	if cap(e.table) < cols {
		e.table = make([]dwTap, cols)
		e.etable = make([]dwEchoTap, cols)
	} else {
		e.table = e.table[:cols]
		e.etable = e.etable[:cols]
	}
	inv := 1 / e.scale
	place := func(idx, most int) dwTap {
		b := mvClamp((float32(idx)+0.5)*inv-0.5, 0, float32(most-1))
		i := int(b)
		return dwTap{i0: i, i1: min(i+1, most-1), f: uint32((b - float32(i)) * 256)}
	}
	for col := range cols {
		e.table[col] = place(col, bw)
	}
	echo, kx, ky := e.echo()
	g := e.geo()
	mirror := func(idx int, mid, k float32, most int) dwEchoTap {
		pos := mid + ((float32(idx)+0.5)*inv-0.5-mid)*k
		if pos >= 0 && pos < float32(most-1) {
			f := int(pos * 256)
			return dwEchoTap{ok: true, i: f >> 8, f: uint32(f & 255)}
		}
		return dwEchoTap{}
	}
	if echo > 0 {
		for col := range cols {
			e.etable[col] = mirror(col, g.cx, kx, bw)
		}
	}

	const dark = uint32(3276) // floor(dwGlowFloor * 65535)
	var rising [3]int
	shown := 0
	cells := canvas.cells
	for row := range rows {
		yt := place(row, bh)
		r0, r1, fy := yt.i0*bw, yt.i1*bw, yt.f
		at := (row & 7) * 8
		drow, crow := e.dither[at:at+8], e.cross[at:at+8]
		var erow dwEchoTap
		if echo > 0 {
			erow = mirror(row, g.cy, ky, bh)
		}
		line := cells[row*cols : (row+1)*cols]
		for col := range cols {
			old := e.place[line[col]]
			if old > 0 {
				shown++
			}
			xt := e.table[col]
			ix, ix1, fx := xt.i0, xt.i1, xt.f
			a, b, c, d := lum[r0+ix], lum[r0+ix1], lum[r1+ix], lum[r1+ix1]
			top := uint32(a)*(256-fx) + uint32(b)*fx
			bot := uint32(c)*(256-fx) + uint32(d)*fx
			v := (top*(256-fy) + bot*fy) >> 16

			var glow uint32
			var spot int
			if erow.ok && e.etable[col].ok {
				ex, efx := e.etable[col].i, e.etable[col].f
				ey, efy := erow.i, erow.f
				i := ey*bw + ex
				et := uint32(lum[i])*(256-efx) + uint32(lum[i+1])*efx
				eb := uint32(lum[i+bw])*(256-efx) + uint32(lum[i+bw+1])*efx
				glow = (((et*(256-efy) + eb*efy) >> 16) * echo) >> 8
				spot = i
				if efx >= 128 {
					spot++
				}
				if efy >= 128 {
					spot += bw
				}
			}
			if max(v, glow) < dark {
				line[col] = old
				continue
			}
			var tint uint8
			if glow > v {
				v, tint = glow, tints[spot]
			} else {
				k, best := r0+ix, a
				if b > best {
					k, best = r0+ix1, b
				}
				if c > best {
					k, best = r1+ix, c
				}
				if d > best {
					k = r1 + ix1
				}
				tint = tints[k]
			}
			q := min((e.curve[min(v>>8, 255)]+drow[col&7])>>6, 3)
			sp := uint32(tint) * 7
			hueIdx := sp >> 8
			if sp&255 > crow[col&7] {
				hueIdx++
			}
			hue := uint8(hueIdx % 7)
			var nw uint8
			switch q {
			case 1:
				nw = 1 + hue
			case 2:
				nw = 8 + hue
			case 3:
				nw = 15
			}
			code := (nw << 4) | old
			rising[e.rises[code]]++
			line[col] = code
		}
	}

	limit := dwGuard * float32(cols*rows)
	climbs, swaps := float32(rising[1]), float32(rising[2])
	on := shown > 0 && climbs+swaps > limit
	climb := float32(1)
	if climbs > limit {
		climb = limit / climbs
	}
	swap := mvClamp((limit-climbs)/max(float32(1), swaps), 0, 1)
	picks := [3]uint32{math.MaxUint32, dwPick(climb), dwPick(swap)}
	left := [3]int{math.MaxInt, int(climb * climbs), int(swap * swaps)}

	for row := range rows {
		line := cells[row*cols : (row+1)*cols]
		if !on {
			for col := range cols {
				line[col] = e.inks[line[col]>>4]
			}
			continue
		}
		for col := range cols {
			code := line[col]
			kind := e.rises[code]
			wait := left[kind] == 0 || mvHash2(uint32(row*cols+col), e.steps) > picks[kind]
			if !wait && kind > 0 {
				left[kind]--
			}
			if wait {
				line[col] = e.inks[code&15]
			} else {
				line[col] = e.inks[code>>4]
			}
		}
	}
}

// dwPick returns the largest hash of the dots that may get brighter when share
// of them may. A full share needs its own case, because a float32 rounds
// math.MaxUint32 up to 1<<32, and amd64 converts that value to 0.
func dwPick(share float32) uint32 {
	if share >= 1 {
		return math.MaxUint32
	}
	return uint32(share * math.MaxUint32)
}

func newDreamWarpDriver() visModeDriver {
	return newMusicVisDriver(newDreamWarpEngine)()
}
